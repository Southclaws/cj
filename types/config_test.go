package types

import (
	"errors"
	"os"
	"testing"

	"github.com/kelseyhightower/envconfig"
)

func TestDiscordMessageContentConfig(t *testing.T) {
	for key, value := range map[string]string{
		"CJ_DISCORD_TOKEN":    "token",
		"CJ_README_CHANNEL":   "readme",
		"CJ_DEFAULT_CHANNEL":  "general",
		"CJ_DEFAULT_ROLE":     "member",
		"CJ_DEFAULT_COOLDOWN": "180ms",
		"CJ_HEARTBEAT":        "60",
		"CJ_BOT_ID":           "bot",
		"CJ_GUILD_ID":         "guild",
	} {
		t.Setenv(key, value)
	}

	const key = "CJ_DISCORD_MESSAGE_CONTENT_ENABLED"
	for _, tc := range []struct {
		name  string
		value string
		want  bool
	}{
		{name: "unset defaults to enabled", want: true},
		{name: "true enables", value: "true", want: true},
		{name: "false disables", value: "false"},
		{name: "invalid value returns a parse error", value: "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(key, tc.value)
			if tc.value == "" {
				if err := os.Unsetenv(key); err != nil {
					t.Fatal(err)
				}
			}

			var config Config
			err := envconfig.Process("CJ", &config)
			if tc.value == "invalid" {
				var parseErr *envconfig.ParseError
				if !errors.As(err, &parseErr) || parseErr.KeyName != key || parseErr.Value != tc.value {
					t.Fatalf("expected a parse error for %s=%s, got %v", key, tc.value, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if config.DiscordMessageContentEnabled != tc.want {
				t.Errorf("DiscordMessageContentEnabled = %t, want %t", config.DiscordMessageContentEnabled, tc.want)
			}
		})
	}
}
