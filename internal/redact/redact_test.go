package redact_test

import (
	"errors"
	"net/url"
	"testing"

	"github.com/foux/guttarr/internal/redact"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedactStringAndError(t *testing.T) {
	uErr := &url.Error{
		Op:  "Get",
		URL: "https://comicvine.gamespot.com/api/search/?api_key=SUPER_SECRET_CV_KEY&format=json&query=Blacksad",
		Err: errors.New("context deadline exceeded"),
	}
	sanitized := redact.Error(uErr)
	require.Error(t, sanitized)
	assert.NotContains(t, sanitized.Error(), "SUPER_SECRET_CV_KEY")
	assert.Contains(t, sanitized.Error(), "api_key=REDACTED")
	assert.Contains(t, sanitized.Error(), "context deadline exceeded")

	cases := []struct {
		name   string
		in     string
		secret string
	}{
		{
			name:   "torznab apikey",
			in:     `Get "http://indexer.local/api?t=search&apikey=TORZNAB_KEY_999&q=Alix": dial tcp: i/o timeout`,
			secret: "TORZNAB_KEY_999",
		},
		{
			name:   "sabnzbd apikey and passkey",
			in:     `Get "http://sabnzbd:8080/api?mode=queue&apikey=SAB_SECRET_123&passkey=TRACKER_PASS_456": connection refused`,
			secret: "SAB_SECRET_123",
		},
		{
			name:   "gotify token",
			in:     `Post "https://gotify.example.com/message?token=GOTIFY_APP_TOKEN": EOF`,
			secret: "GOTIFY_APP_TOKEN",
		},
		{
			name:   "discord webhook token in path",
			in:     `Post "https://discord.com/api/webhooks/123456789012345678/aBcDeFgHiJkLmNoPqRsTuVwXyZ_0123456789": unexpected EOF`,
			secret: "aBcDeFgHiJkLmNoPqRsTuVwXyZ_0123456789",
		},
		{
			name:   "basic auth userinfo in url",
			in:     `Post "http://nzbadmin:NZB_PASS_SECRET@nzbget:6789/jsonrpc": connection reset`,
			secret: "NZB_PASS_SECRET",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := redact.String(tc.in)
			assert.NotContains(t, out, tc.secret)
			assert.NotContains(t, out, "TRACKER_PASS_456")
		})
	}
}

func TestMaskWebhookURL(t *testing.T) {
	rawDiscord := "https://discord.com/api/webhooks/123456789/SuperSecretDiscordToken_XYZ"
	masked, hasSecret := redact.MaskWebhookURL("discord", rawDiscord)
	assert.True(t, hasSecret)
	assert.Equal(t, "https://discord.com/api/webhooks/123456789/••••••••", masked)
	assert.True(t, redact.IsUnchangedMaskedURL("discord", rawDiscord, masked))
	assert.False(t, redact.IsUnchangedMaskedURL("discord", rawDiscord, "https://discord.com/api/webhooks/123456789/NewToken"))

	// Plain URL without embedded secret path/query stays unchanged.
	plain := "https://hooks.example.com/guttarr"
	maskedPlain, hasPlainSecret := redact.MaskWebhookURL("webhook", plain)
	assert.False(t, hasPlainSecret)
	assert.Equal(t, plain, maskedPlain)

	// Webhook URL with query token masks the query token.
	queryHook := "https://hooks.example.com/notify?token=MyQuerySecret123&channel=comics"
	maskedQuery, hasQuerySecret := redact.MaskWebhookURL("webhook", queryHook)
	assert.True(t, hasQuerySecret)
	assert.NotContains(t, maskedQuery, "MyQuerySecret123")
	assert.Contains(t, maskedQuery, "channel=comics")
	assert.True(t, redact.IsUnchangedMaskedURL("webhook", queryHook, maskedQuery))
}
