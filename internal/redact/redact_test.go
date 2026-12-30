package redact_test

import (
	"errors"
	"net/url"
	"testing"

	"github.com/guttarr/guttarr/internal/redact"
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
		{
			name:   "userinfo password containing @ symbol",
			in:     `Post "https://user:PREFIX@SECRET_AT_SUFFIX@hooks.example.com/notify": connection reset`,
			secret: "SECRET_AT_SUFFIX",
		},
		{
			name:   "percent-encoded query parameter name",
			in:     `Post "https://hooks.example.com/notify?%74oken=ENC_NAME_SECRET_123": EOF`,
			secret: "ENC_NAME_SECRET_123",
		},
		{
			name:   "query value containing apostrophe",
			in:     `Post "https://hooks.example.com/notify?token=prefix'APOS_SECRET_SUFFIX&c=1": EOF`,
			secret: "APOS_SECRET_SUFFIX",
		},
		{
			name:   "sabnzbd nested url-encoded downloadURL with inner apikey",
			in:     `Get "http://sabnzbd:8080/api?mode=addurl&output=json&apikey=OUTER_SAB_KEY&name=` + url.QueryEscape("https://indexer.example.com/getnzb?id=42&apikey=INNER_NZB_SECRET") + `&cat=comics": dial tcp: connection refused`,
			secret: "INNER_NZB_SECRET",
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

	// Percent-encoded secret param name, apostrophes in query value, and @ inside userinfo password.
	encNameHook := "https://hooks.example.com/notify?%74oken=EncodedNameSecret"
	maskedEnc, hasEnc := redact.MaskWebhookURL("webhook", encNameHook)
	assert.True(t, hasEnc)
	assert.NotContains(t, maskedEnc, "EncodedNameSecret")

	aposHook := "https://hooks.example.com/notify?token=prefix'AposSuffixSecret"
	maskedApos, hasApos := redact.MaskWebhookURL("webhook", aposHook)
	assert.True(t, hasApos)
	assert.NotContains(t, maskedApos, "AposSuffixSecret")

	atPassHook := "https://user:part1@AtPassSuffix@hooks.example.com/notify"
	maskedAtPass, hasAtPass := redact.MaskWebhookURL("webhook", atPassHook)
	assert.True(t, hasAtPass)
	assert.NotContains(t, maskedAtPass, "AtPassSuffix")
	assert.Contains(t, maskedAtPass, "@hooks.example.com/notify")
}
