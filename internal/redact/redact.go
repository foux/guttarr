package redact

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const MaskedPlaceholder = "••••••••"

var (
	// Fallback for bare query strings without an http(s):// scheme prefix.
	reBareSecretQuery = regexp.MustCompile(`(?i)([?&](?:api_?key|token|access_token|client_secret|password|passkey|secret|key)=)([^&#\s"]+)`)
	// Discord webhook path tokens: /api/(vN/)?webhooks/<id>/<token>
	reDiscordWebhookPath = regexp.MustCompile(`(?i)(/api(?:/v\d+)?/webhooks/\d+/)([^/?#\s"]+)`)
	// Slack-compatible incoming webhook paths: /services/T.../B.../<token>
	reSlackWebhookPath = regexp.MustCompile(`(?i)(/services/[A-Za-z0-9]+/[A-Za-z0-9]+/)([^/?#\s"]+)`)
)

// String scrubs query-string API keys/tokens (including percent-encoded parameter names and nested URLs),
// URL userinfo passwords, and webhook path tokens from s.
func String(s string) string {
	if s == "" {
		return ""
	}
	out := replaceHTTPURLs(s, "REDACTED")
	out = reDiscordWebhookPath.ReplaceAllString(out, "${1}REDACTED")
	out = reSlackWebhookPath.ReplaceAllString(out, "${1}REDACTED")
	out = reBareSecretQuery.ReplaceAllString(out, "${1}REDACTED")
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
	return sanitizeSingleURL(trimmed, MaskedPlaceholder, false)
}

// IsUnchangedMaskedURL reports whether submittedURL matches the masked representation of storedRawURL.
func IsUnchangedMaskedURL(provider, storedRawURL, submittedURL string) bool {
	if strings.TrimSpace(storedRawURL) == "" {
		return false
	}
	masked, hasSecret := MaskWebhookURL(provider, storedRawURL)
	return hasSecret && strings.TrimSpace(submittedURL) == masked
}

func replaceHTTPURLs(s, replacement string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		idxHTTP := indexCaseInsensitiveHTTP(s[i:])
		if idxHTTP < 0 {
			b.WriteString(s[i:])
			break
		}
		start := i + idxHTTP
		b.WriteString(s[i:start])

		stopOnSingleQuote := start > 0 && s[start-1] == '\''
		end := start
		for end < len(s) {
			ch := s[end]
			if ch <= ' ' || ch == '"' || ch == '<' || ch == '>' || (stopOnSingleQuote && ch == '\'') {
				break
			}
			end++
		}
		// Trim trailing punctuation commonly attached to unquoted URLs in prose/logs (e.g. "url: ...").
		for end > start && (s[end-1] == ',' || s[end-1] == ';') {
			end--
		}

		sanitized, _ := sanitizeSingleURL(s[start:end], replacement, true)
		b.WriteString(sanitized)
		i = end
	}
	return b.String()
}

func indexCaseInsensitiveHTTP(s string) int {
	lower := strings.ToLower(s)
	i1 := strings.Index(lower, "http://")
	i2 := strings.Index(lower, "https://")
	switch {
	case i1 < 0:
		return i2
	case i2 < 0:
		return i1
	case i1 < i2:
		return i1
	default:
		return i2
	}
}

func sanitizeSingleURL(raw, replacement string, sanitizeNestedURLs bool) (string, bool) {
	lower := strings.ToLower(raw)
	var schemePrefix string
	switch {
	case strings.HasPrefix(lower, "https://"):
		schemePrefix = raw[:8]
	case strings.HasPrefix(lower, "http://"):
		schemePrefix = raw[:7]
	default:
		return raw, false
	}

	rest := raw[len(schemePrefix):]
	var fragment string
	if hashIdx := strings.IndexByte(rest, '#'); hashIdx >= 0 {
		fragment = rest[hashIdx:]
		rest = rest[:hashIdx]
	}

	var queryPart string
	hasQuery := false
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		hasQuery = true
		queryPart = rest[qIdx+1:]
		rest = rest[:qIdx]
	}

	authority := rest
	pathPart := ""
	if slashIdx := strings.IndexByte(rest, '/'); slashIdx >= 0 {
		authority = rest[:slashIdx]
		pathPart = rest[slashIdx:]
	}

	changed := false

	// 1. Userinfo password: split on the LAST '@' in authority so passwords containing '@' are masked completely.
	if atIdx := strings.LastIndexByte(authority, '@'); atIdx >= 0 {
		userinfo := authority[:atIdx]
		hostPort := authority[atIdx:]
		if colonIdx := strings.IndexByte(userinfo, ':'); colonIdx >= 0 {
			authority = userinfo[:colonIdx+1] + replacement + hostPort
			changed = true
		}
	}

	// 2. Discord & Slack webhook path tokens.
	if pathPart != "" {
		if reDiscordWebhookPath.MatchString(pathPart) {
			pathPart = reDiscordWebhookPath.ReplaceAllString(pathPart, "${1}"+replacement)
			changed = true
		}
		if reSlackWebhookPath.MatchString(pathPart) {
			pathPart = reSlackWebhookPath.ReplaceAllString(pathPart, "${1}"+replacement)
			changed = true
		}
	}

	// 3. Query parameters: decode parameter names before matching secrets, preserve full parameter boundaries
	// (including apostrophes), and optionally sanitize nested http(s):// URLs inside parameter values.
	if hasQuery && queryPart != "" {
		parts := strings.Split(queryPart, "&")
		for idx, part := range parts {
			if part == "" {
				continue
			}
			rawKey := part
			rawVal := ""
			hasEq := false
			if eqIdx := strings.IndexByte(part, '='); eqIdx >= 0 {
				rawKey = part[:eqIdx]
				rawVal = part[eqIdx+1:]
				hasEq = true
			}
			decodedKey := rawKey
			if unescaped, err := url.QueryUnescape(rawKey); err == nil {
				decodedKey = unescaped
			}
			if hasEq && isSecretParamName(decodedKey) {
				parts[idx] = rawKey + "=" + replacement
				changed = true
				continue
			}
			if hasEq && sanitizeNestedURLs && rawVal != "" {
				if decodedVal, err := url.QueryUnescape(rawVal); err == nil && indexCaseInsensitiveHTTP(decodedVal) >= 0 {
					sanitizedInner := String(decodedVal)
					if sanitizedInner != decodedVal {
						parts[idx] = rawKey + "=" + url.QueryEscape(sanitizedInner)
						changed = true
					}
				}
			}
		}
		queryPart = strings.Join(parts, "&")
	}

	var out strings.Builder
	out.WriteString(schemePrefix)
	out.WriteString(authority)
	out.WriteString(pathPart)
	if hasQuery {
		out.WriteByte('?')
		out.WriteString(queryPart)
	}
	out.WriteString(fragment)
	return out.String(), changed
}

func isSecretParamName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "apikey", "api_key", "token", "access_token", "client_secret", "password", "passkey", "secret", "key":
		return true
	default:
		return false
	}
}
