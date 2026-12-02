package bot

import (
	"fmt"
	"strings"

	"github.com/Southclaws/cj/discord"
	"github.com/bwmarrin/discordgo"
	"github.com/pkg/errors"
	"go.uber.org/zap"
)

// ChannelDM is a direct message channel
type ChannelDM struct {
	ChannelID     string         `json:"id"`
	Private       bool           `json:"is_private"`
	Recipient     discordgo.User `json:"recipient"`
	LastMessageID string         `json:"last_message_id"`
}

const greeting = `Hi! Welcome to the San Andreas Multiplayer unofficial Discord server!

Please read the rules and be respectful.`

// ConnectDiscord sets up the Discord API and event listeners
func (app *App) ConnectDiscord() (err error) {
	s, err := discordgo.New("Bot " + app.config.DiscordToken)
	if err != nil {
		return
	}
	app.configureDiscord(s)

	err = app.discordClient.S.Open()
	if err != nil {
		return
	}

	err = <-app.ready
	if err != nil {
		return
	}

	zap.L().Info("finished initialising discord module")
	app.discordClient.S.UpdateGameStatus(0, fmt.Sprintf("Open Multiplayer | 🐧 R.I.P. - %s", app.config.Version))

	return
}

func (app *App) configureDiscord(s *discordgo.Session) {
	app.discordClient = discord.New(s, *app.config)

	s.Identify.Intents = discordgo.IntentsAllWithoutPrivileged
	if app.config.DiscordGuildMembersEnabled {
		s.Identify.Intents |= discordgo.IntentsGuildMembers
		s.AddHandler(app.onJoin)
	}
	if app.config.DiscordMessageContentEnabled {
		s.Identify.Intents |= discordgo.IntentsMessageContent
		s.AddHandler(app.onMessage)
	} else {
		zap.L().Info("Discord Message Content Intent disabled. Keyword replies, ad moderation, and chat logging are paused.")
	}

	s.AddHandler(app.onReady)
	s.AddHandler(app.onReactionAdd)
	s.AddHandler(app.onReactionRemove)
}

// nolint:gocyclo
func (app *App) onReady(s *discordgo.Session, event *discordgo.Ready) {
	zap.L().Debug("connected to Discord gateway")

	app.ready <- func() error {
		channels, err := app.discordClient.S.GuildChannels(app.config.GuildID)
		if err != nil {
			return errors.Wrap(err, "failed to get channels")
		}
		for _, ch := range channels {
			app.channels[ch.ID] = ch
		}

		return nil
	}()
}

// nolint:gocyclo
func (app *App) onMessage(s *discordgo.Session, event *discordgo.MessageCreate) {
	if len(app.ready) > 0 {
		<-app.ready
	}

	ch, err := app.discordClient.S.Channel(event.ChannelID)
	if err != nil {
		return
	}
	if ch.Type == discordgo.ChannelTypeGuildText {
		if ch.GuildID != app.config.GuildID {
			return
		}
	}

	if event.Message.Author.Bot {
		return
	}

	if app.config.DebugUser != "" {
		if event.Message.Author.ID != app.config.DebugUser {
			zap.L().Debug("ignoring command from non debug user")
			return
		}
		zap.L().Debug("accepting command from debug user")
	}

	for _, ex := range app.extensions {
		e := ex.OnMessage(*event.Message)
		if e != nil {
			zap.L().Error("unhandled error from OnMessage", zap.Error(e))
		}
	}

	err = app.storage.RecordChatLog(event.Message.Author.ID,
		event.Message.ChannelID,
		event.Message.Content,
		event.Message.ID)
	if err != nil {
		zap.L().Error("failed to record chat log", zap.Error(err))
	}

	zap.L().Debug("processed message",
		zap.String("author", event.Message.Author.Username),
		zap.String("message", event.Message.Content),
	)
}

func (app *App) onReactionAdd(s *discordgo.Session, event *discordgo.MessageReactionAdd) {
	authorID := app.reactionMessageAuthor(s, event.MessageReaction)
	if authorID == "" || authorID == event.UserID {
		return
	}

	emoji := event.Emoji.APIName()
	if strings.Contains(emoji, ":") {
		emoji = fmt.Sprintf("<:%s>", emoji)
	}
	err := app.storage.AddEmojiReactionToUser(authorID, emoji)
	if err != nil {
		zap.L().Debug("Error: ", zap.Error(err))
	}
}

func (app *App) onReactionRemove(s *discordgo.Session, event *discordgo.MessageReactionRemove) {
	authorID := app.reactionMessageAuthor(s, event.MessageReaction)
	if authorID == "" || authorID == event.UserID {
		return
	}

	emoji := event.Emoji.APIName()
	if strings.Contains(emoji, ":") {
		emoji = fmt.Sprintf("<:%s>", emoji)
	}
	err := app.storage.RemoveEmojiReactionFromUser(authorID, emoji)
	if err != nil {
		zap.L().Debug("Error: ", zap.Error(err))
	}
}

func (app *App) reactionMessageAuthor(s *discordgo.Session, event *discordgo.MessageReaction) string {
	log, err := app.storage.GetMessageByID(event.MessageID)
	if err == nil && log.DiscordUserID != "" {
		return log.DiscordUserID
	}

	if app.config.DiscordMessageContentEnabled || (event.GuildID != "" && event.GuildID != app.config.GuildID) {
		return ""
	}

	// Discord still provides the author when message content is unavailable.
	msg, err := s.ChannelMessage(event.ChannelID, event.MessageID)
	if err != nil || msg == nil || msg.Author == nil || msg.Author.Bot {
		return ""
	}
	if app.config.DebugUser != "" && msg.Author.ID != app.config.DebugUser {
		return ""
	}

	return msg.Author.ID
}

func (app *App) onJoin(s *discordgo.Session, event *discordgo.GuildMemberAdd) {
	ch, err := s.UserChannelCreate(event.Member.User.ID)
	if err != nil {
		zap.L().Error("failed to create user channel", zap.Error(err))
	} else {
		_, err = app.discordClient.S.ChannelMessageSend(ch.ID, greeting)
		if err != nil {
			zap.L().Error("failed to send message", zap.Error(err))
		}
	}
}
