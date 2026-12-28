package redact

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

const MaskedPlaceholder = "••••••••"

var (
	// Query parameters carrying credentials/tokens (both plain and URL-encoded delimiters).
	reSecretQueryParam = regexp.MustCompile(`(?i)([?&](?:api_?key|token|access_token|client_secret|password|passkey|secret|key)=)([^&#\s"']+)`)
	// Userinfo credentials inside URLs: http(s)://user:password@host
	reURLUserinfo = regexp.MustCompile(`(?i)(https?://[^/:\s"'@]+:)([^@\s"']+)(@)`)
	// Discord webhook path tokens: /api/(vN/)?webhooks/<id>/<token>
	reDiscordWebhookPath = regexp.MustCompile(`(?i)(/api(?:/v\d+)?/webhooks/\d+/)([A-Za-z0-9_\-.]+)`)
	// Slack-compatible incoming webhook paths: /services/T.../B.../<token>
	reSlackWebhookPath = regexp.MustCompile(`(?i)(/services/[A-Za-z0-9]+/[A-Za-z0-9]+/)([A-Za-z0-9_\-.]+)`)
)

// String scrubs query-string API keys/tokens, URL userinfo passwords, and webhook path tokens from s.
func String(s string) string {
	if s == "" {
		return ""
	}
	out := reSecretQueryParam.ReplaceAllString(s, "${1}REDACTED")
	out = reURLUserinfo.ReplaceAllString(out, "${1}REDACTED${3}")
	out = reDiscordWebhookPath.ReplaceAllString(out, "${1}REDACTED")
	out = reSlackWebhookPath.ReplaceAllString(out, "${1}REDACTED")
	return out
}

type sanitizedError struct {
	msg   string
	cause error
}

func (e *sanitizedError) Error() string { return e.msg }
func (e *sanitizedError) Unwrap() error { return e.cause }

// Error returns an error whose Error() string has any URL credentials/tokens redacted.
// Context cancellation and deadline errors remain unwrappable via errors.Is.
func Error(err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	clean := String(raw)
	if clean == raw {
		return err
	}
	var safeCause error
	switch {
	case errors.Is(err, context.Canceled):
		safeCause = context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		safeCause = context.DeadlineExceeded
	}
	return &sanitizedError{msg: clean, cause: safeCause}
}

// MaskWebhookURL masks embedded secrets in a notification channel URL for safe display in API responses.
func MaskWebhookURL(_ string, rawURL string) (masked string, hasSecret bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	out := trimmed
	if reDiscordWebhookPath.MatchString(out) {
		out = reDiscordWebhookPath.ReplaceAllString(out, "${1}"+MaskedPlaceholder)
		hasSecret = true
	}
	if reSlackWebhookPath.MatchString(out) {
		out = reSlackWebhookPath.ReplaceAllString(out, "${1}"+MaskedPlaceholder)
		hasSecret = true
	}
	if reURLUserinfo.MatchString(out) {
		out = reURLUserinfo.ReplaceAllString(out, "${1}"+MaskedPlaceholder+"${3}")
		hasSecret = true
	}
	if reSecretQueryParam.MatchString(out) {
		out = reSecretQueryParam.ReplaceAllString(out, "${1}"+MaskedPlaceholder)
		hasSecret = true
	}
	return out, hasSecret
}

// IsUnchangedMaskedURL reports whether submittedURL matches the masked representation of storedRawURL.
func IsUnchangedMaskedURL(provider, storedRawURL, submittedURL string) bool {
	if strings.TrimSpace(storedRawURL) == "" {
		return false
	}
	masked, hasSecret := MaskWebhookURL(provider, storedRawURL)
	return hasSecret && strings.TrimSpace(submittedURL) == masked
}
