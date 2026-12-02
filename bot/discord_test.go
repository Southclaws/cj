package bot

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"

	"github.com/Southclaws/cj/storage"
	"github.com/Southclaws/cj/types"
)

type gatewayTestStorage struct {
	storage.Memory
	chatContents []string
	reactions    []string
}

func (s *gatewayTestStorage) RecordChatLog(_, _, content, _ string) error {
	s.chatContents = append(s.chatContents, content)
	return nil
}

func (s *gatewayTestStorage) GetMessageByID(id string) (storage.ChatLog, error) {
	switch {
	case id == "archived":
		return storage.ChatLog{DiscordUserID: "historic-author"}, nil
	case id == "fresh" && len(s.chatContents) > 0:
		return storage.ChatLog{DiscordUserID: "fresh-author"}, nil
	}
	return storage.ChatLog{}, nil
}

func (s *gatewayTestStorage) AddEmojiReactionToUser(author, emoji string) error {
	s.reactions = append(s.reactions, "add "+author+" "+emoji)
	return nil
}

func (s *gatewayTestStorage) RemoveEmojiReactionFromUser(author, emoji string) error {
	s.reactions = append(s.reactions, "remove "+author+" "+emoji)
	return nil
}

func TestDiscordMessageContentGateway(t *testing.T) {
	for _, tc := range []struct {
		name           string
		messageContent bool
		guildMembers   bool
	}{
		{name: "message content only", messageContent: true},
		{name: "no privileged intents"},
		{name: "guild members only", guildMembers: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testDiscordMessageContentGateway(t, tc.messageContent, tc.guildMembers)
		})
	}
}

func testDiscordMessageContentGateway(t *testing.T, messageContent, guildMembers bool) {
	t.Helper()

	identified := make(chan discordgo.Intent, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var response string
		switch r.URL.Path {
		case "/gateway":
			response = fmt.Sprintf(`{"url":"ws://%s/socket"}`, r.Host)
		case "/channels/channel":
			response = `{"id":"channel","guild_id":"guild","type":0}`
		case "/channels/channel/messages/fresh":
			response = `{"id":"fresh","author":{"id":"fresh-author"}}`
		case "/socket/":
			upgrader := websocket.Upgrader{}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() {
				if err := conn.Close(); err != nil {
					t.Error(err)
				}
			}()
			deadline := time.Now().Add(5 * time.Second)
			if err := conn.SetReadDeadline(deadline); err != nil {
				t.Error(err)
				return
			}
			if err := conn.SetWriteDeadline(deadline); err != nil {
				t.Error(err)
				return
			}

			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`)); err != nil {
				t.Error(err)
				return
			}
			var identify struct {
				Data struct {
					Intents discordgo.Intent `json:"intents"`
				} `json:"d"`
			}
			if err := conn.ReadJSON(&identify); err != nil {
				t.Error(err)
				return
			}
			identified <- identify.Data.Intents

			for _, event := range []string{
				`{"op":0,"s":1,"t":"RESUMED","d":{}}`,
				`{"op":0,"s":2,"t":"MESSAGE_CREATE","d":{"id":"fresh","channel_id":"channel","guild_id":"guild","author":{"id":"fresh-author"},"content":"hello"}}`,
				`{"op":0,"s":3,"t":"MESSAGE_REACTION_ADD","d":{"message_id":"archived","channel_id":"channel","guild_id":"guild","user_id":"reactor","emoji":{"name":"test"}}}`,
				`{"op":0,"s":4,"t":"MESSAGE_REACTION_REMOVE","d":{"message_id":"fresh","channel_id":"channel","guild_id":"guild","user_id":"reactor","emoji":{"name":"test"}}}`,
			} {
				if err := conn.WriteMessage(websocket.TextMessage, []byte(event)); err != nil {
					t.Error(err)
					return
				}
			}
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		default:
			t.Errorf("unexpected Discord request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if _, err := fmt.Fprint(w, response); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	gateway, channels := discordgo.EndpointGateway, discordgo.EndpointChannels
	discordgo.EndpointGateway = server.URL + "/gateway"
	discordgo.EndpointChannels = server.URL + "/channels/"
	t.Cleanup(func() {
		discordgo.EndpointGateway, discordgo.EndpointChannels = gateway, channels
	})

	session, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	session.SyncEvents = true
	session.ShouldReconnectOnError = false

	store := &gatewayTestStorage{}
	app := App{
		config: &types.Config{
			DiscordMessageContentEnabled: messageContent,
			DiscordGuildMembersEnabled:   guildMembers,
			GuildID:                      "guild",
		},
		storage: store,
	}
	app.configureDiscord(session)
	processed := make(chan struct{})
	session.AddHandlerOnce(func(_ *discordgo.Session, _ *discordgo.MessageReactionRemove) {
		close(processed)
	})
	if err := session.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})

	select {
	case <-processed:
	case <-time.After(5 * time.Second):
		t.Fatal("gateway events were not processed")
	}

	wantIntents := discordgo.IntentsAllWithoutPrivileged
	if guildMembers {
		wantIntents |= discordgo.IntentsGuildMembers
	}
	var wantContents []string
	wantReactions := []string{"add historic-author test", "remove fresh-author test"}
	if messageContent {
		wantIntents |= discordgo.IntentsMessageContent
		wantContents = []string{"hello"}
	}
	if got := <-identified; got != wantIntents {
		t.Errorf("gateway intents = %v, want %v", got, wantIntents)
	}
	if !slices.Equal(store.chatContents, wantContents) {
		t.Errorf("recorded chat content = %q, want %q", store.chatContents, wantContents)
	}
	if !slices.Equal(store.reactions, wantReactions) {
		t.Errorf("reactions = %v, want %v", store.reactions, wantReactions)
	}
}
