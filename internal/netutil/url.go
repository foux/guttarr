package netutil

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// ErrInvalidURL indicates a URL failed scheme, syntax, or safety validation.
var ErrInvalidURL = errors.New("invalid URL")

var (
	cgnatPrefix      = netip.MustParsePrefix("100.64.0.0/10")
	docV4Prefix1     = netip.MustParsePrefix("192.0.2.0/24")
	docV4Prefix2     = netip.MustParsePrefix("198.51.100.0/24")
	docV4Prefix3     = netip.MustParsePrefix("203.0.113.0/24")
	benchmarkPrefix  = netip.MustParsePrefix("198.18.0.0/15")
	docV6Prefix      = netip.MustParsePrefix("2001:db8::/32")
	uniqueLocalV6    = netip.MustParsePrefix("fc00::/7")
	linkLocalV4      = netip.MustParsePrefix("169.254.0.0/16")
	linkLocalV6      = netip.MustParsePrefix("fe80::/10")
)

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

func parseURLWithoutInput(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) && uerr.Err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidURL, uerr.Err)
		}
		return nil, fmt.Errorf("%w: malformed URL", ErrInvalidURL)
	}
	return u, nil
}

// ValidateHTTPURL parses and validates that raw is a well-formed http or https URL
// with a non-empty hostname and no ASCII control characters.
func ValidateHTTPURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: URL is required", ErrInvalidURL)
	}
	if hasControlChars(trimmed) {
		return "", fmt.Errorf("%w: URL must not contain control characters", ErrInvalidURL)
	}
	u, err := parseURLWithoutInput(trimmed)
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: scheme must be http or https", ErrInvalidURL)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return "", fmt.Errorf("%w: hostname is required", ErrInvalidURL)
	}
	u.Scheme = scheme
	return u.String(), nil
}

// ValidatePublicURL validates a configured public base URL (such as GUTTARR_PUBLIC_URL).
// It requires http/https with no userinfo, query string, or fragment, and trims trailing slashes.
func ValidatePublicURL(raw string) (string, error) {
	normalized, err := ValidateHTTPURL(raw)
	if err != nil {
		return "", err
	}
	u, err := parseURLWithoutInput(normalized)
	if err != nil {
		return "", err
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: public URL must not contain userinfo", ErrInvalidURL)
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", fmt.Errorf("%w: public URL must not contain a query string", ErrInvalidURL)
	}
	if u.Fragment != "" {
		return "", fmt.Errorf("%w: public URL must not contain a fragment", ErrInvalidURL)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ValidateDownloadURL permits either a valid magnet: URI or an http/https URL.
func ValidateDownloadURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("%w: download URL is required", ErrInvalidURL)
	}
	if hasControlChars(trimmed) {
		return fmt.Errorf("%w: download URL must not contain control characters", ErrInvalidURL)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "magnet:") {
		if len(trimmed) <= len("magnet:") {
			return fmt.Errorf("%w: magnet URI is empty", ErrInvalidURL)
		}
		return nil
	}
	_, err := ValidateHTTPURL(trimmed)
	return err
}

// ValidateED2KURL validates an ed2k://|file|<name>|<size>|<md4-hex>|.../ URI.
func ValidateED2KURL(raw string) error {
	if hasControlChars(raw) {
		return fmt.Errorf("%w: ed2k URL must not contain control characters", ErrInvalidURL)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("%w: ed2k URL is required", ErrInvalidURL)
	}
	if len(trimmed) < len("ed2k://") || !strings.EqualFold(trimmed[:len("ed2k://")], "ed2k://") {
		return fmt.Errorf("%w: scheme must be ed2k://", ErrInvalidURL)
	}
	rest := trimmed[len("ed2k://"):]
	if !strings.HasPrefix(rest, "|file|") || !strings.HasSuffix(rest, "|/") {
		return fmt.Errorf("%w: ed2k link must be a |file|...|/ link", ErrInvalidURL)
	}
	parts := strings.Split(rest, "|")
	// Expected: ["", "file", name, size, md4hash, (optional tags...), "/"]
	if len(parts) < 6 {
		return fmt.Errorf("%w: ed2k link is missing required fields", ErrInvalidURL)
	}
	name := strings.TrimSpace(parts[2])
	if name == "" {
		return fmt.Errorf("%w: ed2k filename is required", ErrInvalidURL)
	}
	size, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || size <= 0 {
		return fmt.Errorf("%w: ed2k file size must be a positive integer", ErrInvalidURL)
	}
	hash := parts[4]
	if len(hash) != 32 {
		return fmt.Errorf("%w: ed2k MD4 hash must be 32 hex characters", ErrInvalidURL)
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return fmt.Errorf("%w: ed2k MD4 hash must contain only hex characters", ErrInvalidURL)
		}
	}
	return nil
}

// IsLinkLocalIP reports whether ip (after unmapping IPv4-mapped IPv6) is link-local.
func IsLinkLocalIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || linkLocalV4.Contains(ip) || linkLocalV6.Contains(ip)
}

// IsNonPublicIP reports whether ip is invalid or belongs to a non-publicly routable range.
func IsNonPublicIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsMulticast() || ip.IsUnspecified() || IsLinkLocalIP(ip) {
		return true
	}
	return cgnatPrefix.Contains(ip) ||
		docV4Prefix1.Contains(ip) ||
		docV4Prefix2.Contains(ip) ||
		docV4Prefix3.Contains(ip) ||
		benchmarkPrefix.Contains(ip) ||
		docV6Prefix.Contains(ip) ||
		uniqueLocalV6.Contains(ip)
}
