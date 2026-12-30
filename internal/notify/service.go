package notify

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/guttarr/guttarr/internal/redact"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/google/uuid"
)

// EventType enumerates supported notification triggers.
type EventType string

const (
	EventGrab     EventType = "grab"
	EventImport   EventType = "import"
	EventNewIssue EventType = "new_issue"
	EventError    EventType = "error"
	EventTest     EventType = "test"
)

// Cover display modes for Discord embeds.
const (
	CoverStyleThumbnail = "thumbnail"
	CoverStyleLarge     = "large"
	CoverStyleNone      = "none"
)

// DefaultDiscordAvatarURL points to Guttarr's official icon hosted in the public repository.
const DefaultDiscordAvatarURL = "https://raw.githubusercontent.com/guttarr/guttarr/main/web/public/icon-192.png"

const maxCoverDownloadBytes = 5 * 1024 * 1024 // 5 MiB

// ErrValidation indicates an invalid notification channel configuration.
var ErrValidation = errors.New("validation error")

// Channel represents a configured notification target.
type Channel struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Provider   string    `json:"provider"` // discord | gotify | webhook
	URL        string    `json:"url"`
	Token      string    `json:"token,omitempty"`
	HasToken   bool      `json:"has_token"`
	Username   string    `json:"username"`
	AvatarURL  string    `json:"avatar_url"`
	CoverStyle string    `json:"cover_style"` // thumbnail | large | none
	OnGrab     bool      `json:"on_grab"`
	OnImport   bool      `json:"on_import"`
	OnNewIssue bool      `json:"on_new_issue"`
	OnError    bool      `json:"on_error"`
	Enabled    bool      `json:"enabled"`
	CreatedAt  time.Time `json:"created_at"`
}

// AddedIssueSummary describes a newly discovered issue for EventNewIssue notifications.
type AddedIssueSummary struct {
	Number      string `json:"number"`
	IssueType   string `json:"issue_type,omitempty"`
	Title       string `json:"title,omitempty"`
	ReleaseDate string `json:"release_date,omitempty"`
	ExternalURL string `json:"external_url,omitempty"`
}

// Event carries rich metadata for a notification across Discord, Gotify, and Generic Webhooks.
// Callers may populate SeriesID/IssueID/IssueIDs and let Service.DispatchEvent enrich missing fields from SQLite.
type Event struct {
	Type    EventType `json:"event"`
	Title   string    `json:"title,omitempty"`
	Message string    `json:"message,omitempty"`

	// DB enrichment references
	SeriesID string   `json:"series_id,omitempty"`
	IssueID  string   `json:"issue_id,omitempty"`
	IssueIDs []string `json:"issue_ids,omitempty"`

	// Series & issue metadata
	SeriesTitle       string `json:"series_title,omitempty"`
	SeriesFolder      string `json:"series_folder,omitempty"`
	SeriesURL         string `json:"series_url,omitempty"`
	SeriesExternalURL string `json:"series_external_url,omitempty"`
	Publisher         string `json:"publisher,omitempty"`
	Provider          string `json:"provider,omitempty"`
	Library           string `json:"library,omitempty"`
	CoverURL          string `json:"cover_url,omitempty"`
	IssueNumber       string `json:"issue_number,omitempty"`
	IssueType         string `json:"issue_type,omitempty"`
	IssueLabel        string `json:"issue_label,omitempty"`
	IssueTitle        string `json:"issue_title,omitempty"`
	IssueExternalURL  string `json:"issue_external_url,omitempty"`
	ReleaseDate       string `json:"release_date,omitempty"`
	Authors           string `json:"authors,omitempty"`

	// Release / grab metadata
	ReleaseTitle   string `json:"release_title,omitempty"`
	DownloadClient string `json:"download_client,omitempty"`
	Indexer        string `json:"indexer,omitempty"`
	Protocol       string `json:"protocol,omitempty"`
	GrabSource     string `json:"grab_source,omitempty"`
	SizeBytes      int64  `json:"size_bytes,omitempty"`

	// Imported file metadata
	FilePath        string   `json:"file_path,omitempty"`
	Files           []string `json:"files,omitempty"`
	Format          string   `json:"format,omitempty"`
	SourceFormat    string   `json:"source_format,omitempty"`
	Hardlinked      *bool    `json:"hardlinked,omitempty"`
	ComicInfoSynced *bool    `json:"comicinfo_synced,omitempty"`

	// New issue discovery
	AddedIssues []AddedIssueSummary `json:"added_issues,omitempty"`

	// Task / error metadata
	TaskID   string `json:"task_id,omitempty"`
	TaskName string `json:"task_name,omitempty"`
	ErrorMsg string `json:"error_msg,omitempty"`

	// Internal test context (set by TestChannel)
	TestChannelName string `json:"-"`
	TestCoverStyle  string `json:"-"`
	TestTriggers    string `json:"-"`
}

type coverAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// Service manages notification channels and dispatches alerts.
type Service struct {
	db          *sql.DB
	client      *http.Client
	coverClient *http.Client
	publicURL   string
	secrets     *secretbox.Box
}

// SetSecretBox configures AES-256-GCM encryption at rest for notification webhook URLs and tokens.
func (s *Service) SetSecretBox(box *secretbox.Box) {
	s.secrets = box
}

// NewService constructs a notification service.
// When client is nil (production default), cover downloads use an SSRF-hardened HTTP client
// that rejects loopback, private, and link-local IP addresses on initial requests and redirects.
func NewService(db *sql.DB, client *http.Client) *Service {
	var coverClient *http.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
		coverClient = newSafeCoverHTTPClient()
	} else {
		coverClient = client
	}
	return &Service{db: db, client: client, coverClient: coverClient}
}

func newSafeCoverHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var safeIP string
			for _, ipAddr := range ips {
				if isPublicCoverIP(ipAddr.IP) {
					safeIP = ipAddr.IP.String()
					break
				}
			}
			if safeIP == "" {
				return nil, errors.New("cover host resolved to a non-public IP address")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(safeIP, port))
		},
	}
	return &http.Client{
		Timeout:   8 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many cover redirects")
			}
			return validateCoverURL(req.URL.String())
		},
	}
}

func validateCoverURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return errors.New("invalid cover url")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("cover url must use http or https")
	}
	if u.Hostname() == "" {
		return errors.New("cover url host is required")
	}
	return nil
}

func isPublicCoverIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	// Block carrier-grade NAT (100.64.0.0/10) and documentation/benchmark ranges.
	if addr.Is4() {
		b := addr.As4()
		if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
			return false
		}
		if b[0] == 0 {
			return false
		}
	}
	return true
}

// SetPublicURL configures the base public URL used to build clickable series links in embeds.
func (s *Service) SetPublicURL(raw string) {
	s.publicURL = strings.TrimRight(strings.TrimSpace(raw), "/")
}

// ListChannels returns all notification channels with tokens redacted.
func (s *Service) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, provider, url, token, username, avatar_url, cover_style,
		       on_grab, on_import, on_new_issue, on_error, enabled, created_at
		FROM notification_channels ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]Channel, 0)
	for rows.Next() {
		var ch Channel
		var token string
		var onGrab, onImport, onNew, onErr, enabled int
		if err := rows.Scan(
			&ch.ID, &ch.Name, &ch.Provider, &ch.URL, &token,
			&ch.Username, &ch.AvatarURL, &ch.CoverStyle,
			&onGrab, &onImport, &onNew, &onErr, &enabled, &ch.CreatedAt,
		); err != nil {
			return nil, err
		}
		ch.CoverStyle = normalizeCoverStyleOrDefault(ch.CoverStyle)
		if ch.URL != "" {
			decURL, decErr := s.secrets.Decrypt(ch.URL)
			if decErr != nil {
				return nil, fmt.Errorf("decrypt notification channel url: %w", decErr)
			}
			ch.URL = decURL
		}
		maskedURL, hasURLSecret := redact.MaskWebhookURL(ch.Provider, ch.URL)
		ch.URL = maskedURL
		ch.HasToken = token != "" || hasURLSecret
		ch.OnGrab = onGrab == 1
		ch.OnImport = onImport == 1
		ch.OnNewIssue = onNew == 1
		ch.OnError = onErr == 1
		ch.Enabled = enabled == 1
		out = append(out, ch)
	}
	return out, rows.Err()
}

// CreateChannel stores a new notification channel.
func (s *Service) CreateChannel(ctx context.Context, in Channel) (*Channel, error) {
	if strings.Contains(in.URL, redact.MaskedPlaceholder) {
		return nil, fmt.Errorf("%w: webhook url contains masked secret placeholder; enter the full url", ErrValidation)
	}
	if err := validateAndNormalizeChannel(&in); err != nil {
		return nil, err
	}

	encURL, encErr := s.secrets.Encrypt(in.URL)
	if encErr != nil {
		return nil, fmt.Errorf("encrypt notification channel url: %w", encErr)
	}
	encToken, encErr := s.secrets.Encrypt(in.Token)
	if encErr != nil {
		return nil, fmt.Errorf("encrypt notification channel token: %w", encErr)
	}

	in.ID = uuid.NewString()
	in.CreatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notification_channels (
			id, name, provider, url, token, username, avatar_url, cover_style,
			on_grab, on_import, on_new_issue, on_error, enabled, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.Name, in.Provider, encURL, encToken,
		in.Username, in.AvatarURL, in.CoverStyle,
		boolToInt(in.OnGrab), boolToInt(in.OnImport), boolToInt(in.OnNewIssue), boolToInt(in.OnError), boolToInt(in.Enabled),
		in.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	maskedURL, hasURLSecret := redact.MaskWebhookURL(in.Provider, in.URL)
	in.URL = maskedURL
	in.HasToken = in.Token != "" || hasURLSecret
	in.Token = ""
	return &in, nil
}

// UpdateChannel modifies an existing notification channel.
// When in.Token is empty (or in.URL matches the masked representation of the stored URL),
// the existing stored secret is preserved atomically.
func (s *Service) UpdateChannel(ctx context.Context, id string, in Channel) (*Channel, error) {
	var existingProvider, existingURL string
	if err := s.db.QueryRowContext(ctx,
		"SELECT provider, url FROM notification_channels WHERE id = ?", id,
	).Scan(&existingProvider, &existingURL); err != nil {
		return nil, err
	}
	if existingURL != "" {
		decExisting, decErr := s.secrets.Decrypt(existingURL)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt existing notification channel url: %w", decErr)
		}
		existingURL = decExisting
	}

	preserveURL := strings.TrimSpace(in.URL) == "" || redact.IsUnchangedMaskedURL(existingProvider, existingURL, in.URL)
	if preserveURL {
		in.URL = existingURL
	} else if strings.Contains(in.URL, redact.MaskedPlaceholder) {
		return nil, fmt.Errorf("%w: webhook url contains masked secret placeholder; enter the full url when modifying it", ErrValidation)
	}

	if err := validateAndNormalizeChannel(&in); err != nil {
		return nil, err
	}

	encURL, encErr := s.secrets.Encrypt(in.URL)
	if encErr != nil {
		return nil, fmt.Errorf("encrypt notification channel url: %w", encErr)
	}
	encToken, encErr := s.secrets.Encrypt(in.Token)
	if encErr != nil {
		return nil, fmt.Errorf("encrypt notification channel token: %w", encErr)
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE notification_channels
		SET name = ?, provider = ?,
		    url = CASE WHEN ? = 1 THEN url ELSE ? END,
		    token = CASE WHEN ? = '' THEN token ELSE ? END,
		    username = ?, avatar_url = ?, cover_style = ?,
		    on_grab = ?, on_import = ?, on_new_issue = ?, on_error = ?, enabled = ?
		WHERE id = ?`,
		in.Name, in.Provider,
		boolToInt(preserveURL), encURL,
		in.Token, encToken,
		in.Username, in.AvatarURL, in.CoverStyle,
		boolToInt(in.OnGrab), boolToInt(in.OnImport), boolToInt(in.OnNewIssue), boolToInt(in.OnError), boolToInt(in.Enabled),
		id,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}

	var storedProvider, storedURL, storedToken string
	var createdAt time.Time
	if err := s.db.QueryRowContext(ctx,
		"SELECT provider, url, token, created_at FROM notification_channels WHERE id = ?", id,
	).Scan(&storedProvider, &storedURL, &storedToken, &createdAt); err != nil {
		return nil, err
	}
	if storedURL != "" {
		decStored, decErr := s.secrets.Decrypt(storedURL)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt updated notification channel url: %w", decErr)
		}
		storedURL = decStored
	}

	maskedUpdatedURL, hasUpdatedURLSecret := redact.MaskWebhookURL(storedProvider, storedURL)
	in.ID = id
	in.Provider = storedProvider
	in.URL = maskedUpdatedURL
	in.CreatedAt = createdAt
	in.HasToken = storedToken != "" || hasUpdatedURLSecret
	in.Token = ""
	return &in, nil
}

// DeleteChannel removes a notification channel.
func (s *Service) DeleteChannel(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM notification_channels WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// TestChannel sends a rich test notification to a single channel.
func (s *Service) TestChannel(ctx context.Context, id string) error {
	ch, err := s.getChannelWithSecret(ctx, id)
	if err != nil {
		return err
	}
	ev := Event{
		Type:            EventTest,
		Title:           "Guttarr Webhook Connected",
		Message:         "Your Guttarr notification channel is configured and ready to deliver rich embeds with covers and release metadata.",
		SeriesURL:       s.publicURL,
		TestChannelName: ch.Name,
		TestCoverStyle:  coverStyleLabel(ch.CoverStyle),
		TestTriggers:    activeTriggersLabel(*ch),
	}
	return s.sendEvent(ctx, *ch, ev, nil)
}

// Dispatch sends a basic notification to all enabled channels subscribed to the given event.
// Prefer DispatchEvent for rich metadata embeds.
func (s *Service) Dispatch(ctx context.Context, event EventType, title, message string) error {
	return s.DispatchEvent(ctx, Event{
		Type:    event,
		Title:   title,
		Message: message,
	})
}

// DispatchEvent enriches the event from SQLite, fetches cover art once if needed, and sends it to all matching enabled channels.
func (s *Service) DispatchEvent(ctx context.Context, ev Event) error {
	if s.db == nil {
		return nil
	}

	// Enrich event metadata sequentially (never holding open rows across queries).
	s.enrichEvent(ctx, &ev)

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, provider, url, token, username, avatar_url, cover_style,
		       on_grab, on_import, on_new_issue, on_error, enabled, created_at
		FROM notification_channels WHERE enabled = 1 ORDER BY name ASC`)
	if err != nil {
		return err
	}

	var channels []Channel
	for rows.Next() {
		var ch Channel
		var onGrab, onImport, onNew, onErr, enabled int
		if err := rows.Scan(
			&ch.ID, &ch.Name, &ch.Provider, &ch.URL, &ch.Token,
			&ch.Username, &ch.AvatarURL, &ch.CoverStyle,
			&onGrab, &onImport, &onNew, &onErr, &enabled, &ch.CreatedAt,
		); err != nil {
			continue
		}
		ch.CoverStyle = normalizeCoverStyleOrDefault(ch.CoverStyle)
		if ch.URL != "" {
			decURL, decErr := s.secrets.Decrypt(ch.URL)
			if decErr != nil {
				_ = rows.Close()
				return fmt.Errorf("decrypt notification channel url: %w", decErr)
			}
			ch.URL = decURL
		}
		if ch.Token != "" {
			decTok, decErr := s.secrets.Decrypt(ch.Token)
			if decErr != nil {
				_ = rows.Close()
				return fmt.Errorf("decrypt notification channel token: %w", decErr)
			}
			ch.Token = decTok
		}
		ch.OnGrab = onGrab == 1
		ch.OnImport = onImport == 1
		ch.OnNewIssue = onNew == 1
		ch.OnError = onErr == 1
		ch.Enabled = enabled == 1
		if matchesEvent(ch, ev.Type) {
			channels = append(channels, ch)
		}
	}
	_ = rows.Close()

	if len(channels) == 0 {
		return nil
	}

	// Download cover art once if at least one Discord channel wants to display covers.
	var cover *coverAttachment
	if ev.CoverURL != "" {
		needsCover := false
		for _, ch := range channels {
			if ch.Provider == "discord" && ch.CoverStyle != CoverStyleNone {
				needsCover = true
				break
			}
		}
		if needsCover {
			cover = s.fetchCoverAttachment(ctx, ev.CoverURL)
		}
	}

	var firstErr error
	for _, ch := range channels {
		if err := s.sendEvent(ctx, ch, ev, cover); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Service) getChannelWithSecret(ctx context.Context, id string) (*Channel, error) {
	var ch Channel
	var onGrab, onImport, onNew, onErr, enabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, provider, url, token, username, avatar_url, cover_style,
		       on_grab, on_import, on_new_issue, on_error, enabled, created_at
		FROM notification_channels WHERE id = ?`, id).
		Scan(
			&ch.ID, &ch.Name, &ch.Provider, &ch.URL, &ch.Token,
			&ch.Username, &ch.AvatarURL, &ch.CoverStyle,
			&onGrab, &onImport, &onNew, &onErr, &enabled, &ch.CreatedAt,
		)
	if err != nil {
		return nil, err
	}
	ch.CoverStyle = normalizeCoverStyleOrDefault(ch.CoverStyle)
	if ch.URL != "" {
		decURL, decErr := s.secrets.Decrypt(ch.URL)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt notification channel url: %w", decErr)
		}
		ch.URL = decURL
	}
	if ch.Token != "" {
		decTok, decErr := s.secrets.Decrypt(ch.Token)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt notification channel token: %w", decErr)
		}
		ch.Token = decTok
	}
	ch.OnGrab = onGrab == 1
	ch.OnImport = onImport == 1
	ch.OnNewIssue = onNew == 1
	ch.OnError = onErr == 1
	ch.Enabled = enabled == 1
	return &ch, nil
}

func validateAndNormalizeChannel(in *Channel) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Provider = strings.ToLower(strings.TrimSpace(in.Provider))
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	in.Username = strings.TrimSpace(in.Username)
	in.AvatarURL = strings.TrimSpace(in.AvatarURL)
	in.CoverStyle = strings.ToLower(strings.TrimSpace(in.CoverStyle))
	if in.CoverStyle == "" {
		in.CoverStyle = CoverStyleThumbnail
	}
	if in.Name == "" || in.URL == "" {
		return errors.New("name and url are required")
	}
	validatedURL, err := netutil.ValidateHTTPURL(in.URL)
	if err != nil {
		return fmt.Errorf("notification url: %w", err)
	}
	in.URL = strings.TrimRight(validatedURL, "/")
	switch in.Provider {
	case "discord", "gotify", "webhook":
	default:
		return fmt.Errorf("unsupported notification provider: %s", in.Provider)
	}
	switch in.CoverStyle {
	case CoverStyleThumbnail, CoverStyleLarge, CoverStyleNone:
	default:
		return fmt.Errorf("unsupported cover_style: %s", in.CoverStyle)
	}
	if in.AvatarURL != "" {
		validatedAvatar, err := netutil.ValidateHTTPURL(in.AvatarURL)
		if err != nil {
			return fmt.Errorf("avatar_url: %w", err)
		}
		in.AvatarURL = validatedAvatar
	}
	return nil
}

func normalizeCoverStyleOrDefault(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case CoverStyleLarge:
		return CoverStyleLarge
	case CoverStyleNone:
		return CoverStyleNone
	default:
		return CoverStyleThumbnail
	}
}

func matchesEvent(ch Channel, ev EventType) bool {
	switch ev {
	case EventGrab:
		return ch.OnGrab
	case EventImport:
		return ch.OnImport
	case EventNewIssue:
		return ch.OnNewIssue
	case EventError:
		return ch.OnError
	case EventTest:
		return true
	default:
		return false
	}
}

// enrichEvent populates series, issue, book_file, and download_history metadata from SQLite.
// Every query finishes and closes its rows before the next query begins (MaxOpenConns(1) safe).
func (s *Service) enrichEvent(ctx context.Context, ev *Event) {
	// If single issue is passed via IssueIDs, promote it to IssueID for single-issue formatting.
	if ev.IssueID == "" && len(ev.IssueIDs) == 1 {
		ev.IssueID = ev.IssueIDs[0]
	}

	// If SeriesID is missing but IssueID is set, resolve SeriesID first.
	if ev.SeriesID == "" && ev.IssueID != "" {
		var sid string
		if err := s.db.QueryRowContext(ctx, "SELECT series_id FROM issues WHERE id = ?", ev.IssueID).Scan(&sid); err == nil {
			ev.SeriesID = sid
		}
	}

	// 1. Enrich Series + Root Folder.
	if ev.SeriesID != "" {
		var title, folderName, publisher, provider, coverURL, libName string
		err := s.db.QueryRowContext(ctx, `
			SELECT COALESCE(NULLIF(s.custom_title, ''), s.title), s.folder_name, s.publisher, s.primary_metadata_provider, s.cover_url, COALESCE(rf.name, '')
			FROM series s
			LEFT JOIN root_folders rf ON rf.id = s.root_folder_id
			WHERE s.id = ?`, ev.SeriesID).
			Scan(&title, &folderName, &publisher, &provider, &coverURL, &libName)
		if err == nil {
			if ev.SeriesTitle == "" {
				ev.SeriesTitle = title
			}
			if ev.SeriesFolder == "" {
				ev.SeriesFolder = folderName
			}
			if ev.Publisher == "" {
				ev.Publisher = publisher
			}
			if ev.Provider == "" {
				ev.Provider = provider
			}
			if ev.Library == "" {
				ev.Library = libName
			}
			if ev.CoverURL == "" {
				ev.CoverURL = coverURL
			}
		}
		if ev.SeriesURL == "" && s.publicURL != "" {
			ev.SeriesURL = s.publicURL + "/series/" + ev.SeriesID
		}
		if ev.SeriesExternalURL == "" {
			var extURL string
			var qErr error
			if ev.Provider != "" {
				qErr = s.db.QueryRowContext(ctx, `
					SELECT external_url
					FROM series_external_ids
					WHERE series_id = ? AND provider = ? AND external_url != ''
					LIMIT 1`, ev.SeriesID, ev.Provider).Scan(&extURL)
			} else {
				qErr = s.db.QueryRowContext(ctx, `
					SELECT external_url
					FROM series_external_ids
					WHERE series_id = ? AND external_url != ''
					ORDER BY provider ASC
					LIMIT 1`, ev.SeriesID).Scan(&extURL)
			}
			if qErr == nil {
				ev.SeriesExternalURL = strings.TrimSpace(extURL)
			}
		}
	}

	// 2. Enrich single Issue + its BookFile.
	if ev.IssueID != "" && len(ev.IssueIDs) <= 1 {
		var num, iType, title, relDate, writers, artists, coverURL string
		err := s.db.QueryRowContext(ctx, `
			SELECT number, issue_type, title, release_date, writers, artists, cover_url
			FROM issues WHERE id = ?`, ev.IssueID).
			Scan(&num, &iType, &title, &relDate, &writers, &artists, &coverURL)
		if err == nil {
			if ev.IssueNumber == "" {
				ev.IssueNumber = num
			}
			if ev.IssueType == "" {
				ev.IssueType = iType
			}
			if ev.IssueLabel == "" {
				ev.IssueLabel = FormatIssueLabel(ev.IssueType, ev.IssueNumber)
			}
			if ev.IssueTitle == "" {
				ev.IssueTitle = title
			}
			if ev.ReleaseDate == "" {
				ev.ReleaseDate = relDate
			}
			if ev.Authors == "" {
				ev.Authors = combineAuthors(writers, artists)
			}
			// Prefer the issue-specific cover over the series cover.
			if coverURL != "" {
				ev.CoverURL = coverURL
			}
		}

		if ev.IssueExternalURL == "" {
			var extURL string
			var qErr error
			if ev.Provider != "" {
				qErr = s.db.QueryRowContext(ctx, `
					SELECT external_url
					FROM issue_external_ids
					WHERE issue_id = ? AND provider = ? AND external_url != ''
					LIMIT 1`, ev.IssueID, ev.Provider).Scan(&extURL)
			} else {
				qErr = s.db.QueryRowContext(ctx, `
					SELECT external_url
					FROM issue_external_ids
					WHERE issue_id = ? AND external_url != ''
					ORDER BY provider ASC
					LIMIT 1`, ev.IssueID).Scan(&extURL)
			}
			if qErr == nil {
				ev.IssueExternalURL = strings.TrimSpace(extURL)
			}
		}

		// Enrich book file metadata when importing.
		if ev.Type == EventImport {
			var relPath, format string
			var sizeBytes int64
			var hardlinked int
			var syncedAt sql.NullTime
			err := s.db.QueryRowContext(ctx, `
				SELECT relative_path, format, size_bytes, is_hardlinked, comicinfo_synced_at
				FROM book_files WHERE issue_id = ?
				ORDER BY created_at DESC LIMIT 1`, ev.IssueID).
				Scan(&relPath, &format, &sizeBytes, &hardlinked, &syncedAt)
			if err == nil {
				if ev.FilePath == "" && relPath != "" {
					ev.FilePath = joinDisplayPath(ev.SeriesFolder, relPath)
				}
				if ev.Format == "" {
					ev.Format = format
				}
				if ev.SizeBytes == 0 {
					ev.SizeBytes = sizeBytes
				}
				if ev.Hardlinked == nil {
					b := hardlinked == 1
					ev.Hardlinked = &b
				}
				if ev.ComicInfoSynced == nil {
					b := syncedAt.Valid
					ev.ComicInfoSynced = &b
				}
			}
		}
	}

	// 3. Enrich multi-issue pack (when len(IssueIDs) > 1).
	if len(ev.IssueIDs) > 1 {
		s.enrichPackIssues(ctx, ev)
	}

	// 4. Enrich Indexer / Protocol from download_history if missing.
	if ev.Indexer == "" && (ev.IssueID != "" || ev.ReleaseTitle != "") {
		var idxName, proto string
		var err error
		if ev.IssueID != "" {
			err = s.db.QueryRowContext(ctx, `
				SELECT indexer_name, protocol FROM download_history
				WHERE issue_id = ? AND indexer_name != '' AND indexer_name != 'manual'
				ORDER BY created_at DESC LIMIT 1`, ev.IssueID).Scan(&idxName, &proto)
		}
		if (err != nil || idxName == "") && ev.ReleaseTitle != "" {
			err = s.db.QueryRowContext(ctx, `
				SELECT indexer_name, protocol FROM download_history
				WHERE release_title = ? AND indexer_name != '' AND indexer_name != 'manual'
				ORDER BY created_at DESC LIMIT 1`, ev.ReleaseTitle).Scan(&idxName, &proto)
		}
		if err == nil {
			if ev.Indexer == "" {
				ev.Indexer = idxName
			}
			if ev.Protocol == "" {
				ev.Protocol = proto
			}
		}
	}

	if ev.IssueLabel == "" && ev.IssueNumber != "" {
		ev.IssueLabel = FormatIssueLabel(ev.IssueType, ev.IssueNumber)
	}
}

type packIssueMeta struct {
	id        string
	number    string
	issueType string
	sortOrder float64
	coverURL  string
}

func (s *Service) enrichPackIssues(ctx context.Context, ev *Event) {
	placeholders := make([]string, len(ev.IssueIDs))
	args := make([]any, len(ev.IssueIDs))
	for i, id := range ev.IssueIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	inClause := strings.Join(placeholders, ",")

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, number, issue_type, sort_order, cover_url FROM issues WHERE id IN (`+inClause+`)`,
		args...,
	)
	var metas []packIssueMeta
	if err == nil {
		for rows.Next() {
			var m packIssueMeta
			if scanErr := rows.Scan(&m.id, &m.number, &m.issueType, &m.sortOrder, &m.coverURL); scanErr == nil {
				metas = append(metas, m)
			}
		}
		_ = rows.Close()
	}

	sort.Slice(metas, func(i, j int) bool {
		if metas[i].sortOrder != metas[j].sortOrder {
			return metas[i].sortOrder < metas[j].sortOrder
		}
		return metas[i].number < metas[j].number
	})

	if ev.IssueLabel == "" && len(metas) > 0 {
		first := FormatIssueLabel(metas[0].issueType, metas[0].number)
		last := FormatIssueLabel(metas[len(metas)-1].issueType, metas[len(metas)-1].number)
		if first == last {
			ev.IssueLabel = first
		} else {
			ev.IssueLabel = first + "–" + last
		}
	}
	if ev.CoverURL == "" {
		for _, m := range metas {
			if m.coverURL != "" {
				ev.CoverURL = m.coverURL
				break
			}
		}
	}

	if ev.Type != EventImport {
		return
	}

	fRows, err := s.db.QueryContext(ctx,
		`SELECT relative_path, format, size_bytes, is_hardlinked, comicinfo_synced_at
		 FROM book_files WHERE issue_id IN (`+inClause+`) ORDER BY relative_path ASC`,
		args...,
	)
	if err != nil {
		return
	}
	var totalBytes int64
	var files []string
	var format string
	mixedDestFormat := false
	allHardlinked := true
	anyHardlinked := false
	anySynced := false
	for fRows.Next() {
		var relPath, fmtStr string
		var sz int64
		var hl int
		var synced sql.NullTime
		if scanErr := fRows.Scan(&relPath, &fmtStr, &sz, &hl, &synced); scanErr != nil {
			continue
		}
		totalBytes += sz
		if relPath != "" {
			files = append(files, joinDisplayPath(ev.SeriesFolder, relPath))
		}
		normFmt := strings.ToLower(strings.TrimSpace(fmtStr))
		if normFmt != "" {
			if format == "" {
				format = normFmt
			} else if format != normFmt {
				mixedDestFormat = true
			}
		}
		if hl == 1 {
			anyHardlinked = true
		} else {
			allHardlinked = false
		}
		if synced.Valid {
			anySynced = true
		}
	}
	_ = fRows.Close()

	if len(ev.Files) == 0 && len(files) > 0 {
		ev.Files = files
	}
	if ev.SizeBytes == 0 && totalBytes > 0 {
		ev.SizeBytes = totalBytes
	}
	if ev.Format == "" && format != "" && !mixedDestFormat {
		ev.Format = format
	}
	if ev.Hardlinked == nil && len(files) > 0 {
		b := allHardlinked && anyHardlinked
		ev.Hardlinked = &b
	}
	if ev.ComicInfoSynced == nil && len(files) > 0 {
		ev.ComicInfoSynced = &anySynced
	}
}

func (s *Service) fetchCoverAttachment(ctx context.Context, rawURL string) *coverAttachment {
	if err := validateCoverURL(rawURL); err != nil {
		return nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Guttarr/1.0; +https://github.com/guttarr/guttarr)")
	if u, parseErr := url.Parse(rawURL); parseErr == nil && strings.Contains(strings.ToLower(u.Host), "bedetheque") {
		req.Header.Set("Referer", "https://www.bedetheque.com/")
	}

	resp, err := s.coverClient.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil
	}
	ct := resp.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	if !strings.HasPrefix(strings.ToLower(mediaType), "image/") {
		return nil
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverDownloadBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxCoverDownloadBytes {
		return nil
	}

	ext := coverExtension(mediaType, rawURL)
	return &coverAttachment{
		Filename:    "cover" + ext,
		ContentType: mediaType,
		Data:        data,
	}
}

func coverExtension(mediaType, rawURL string) string {
	switch strings.ToLower(mediaType) {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	}
	if u, err := url.Parse(rawURL); err == nil {
		if ext := strings.ToLower(path.Ext(u.Path)); ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp" || ext == ".gif" {
			if ext == ".jpeg" {
				return ".jpg"
			}
			return ext
		}
	}
	return ".jpg"
}

func (s *Service) sendEvent(ctx context.Context, ch Channel, ev Event, cover *coverAttachment) error {
	switch ch.Provider {
	case "discord":
		return s.sendDiscord(ctx, ch, ev, cover)
	case "gotify":
		return s.sendGotify(ctx, ch, ev)
	case "webhook":
		return s.sendWebhook(ctx, ch, ev)
	default:
		return fmt.Errorf("unsupported provider: %s", ch.Provider)
	}
}

func (s *Service) sendDiscord(ctx context.Context, ch Channel, ev Event, cover *coverAttachment) error {
	useAttachment := ch.CoverStyle != CoverStyleNone && cover != nil && len(cover.Data) > 0
	var attachRef string
	if useAttachment {
		attachRef = "attachment://" + cover.Filename
	}
	payloadMap := buildDiscordPayload(ch, ev, attachRef)
	jsonBytes, err := json.Marshal(payloadMap)
	if err != nil {
		return err
	}

	var req *http.Request
	if useAttachment {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)

		// Part 1: payload_json
		ph := make(textproto.MIMEHeader)
		ph.Set("Content-Disposition", `form-data; name="payload_json"`)
		ph.Set("Content-Type", "application/json")
		pw, err := mw.CreatePart(ph)
		if err != nil {
			return err
		}
		if _, err := pw.Write(jsonBytes); err != nil {
			return err
		}

		// Part 2: files[0] (cover attachment)
		fh := make(textproto.MIMEHeader)
		fh.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files[0]"; filename="%s"`, cover.Filename))
		fh.Set("Content-Type", cover.ContentType)
		fw, err := mw.CreatePart(fh)
		if err != nil {
			return err
		}
		if _, err := fw.Write(cover.Data); err != nil {
			return err
		}
		if err := mw.Close(); err != nil {
			return err
		}

		req, err = http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, &body)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
	} else {
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, bytes.NewReader(jsonBytes))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
	}

	return s.doRequest(req, "discord")
}

func (s *Service) sendGotify(ctx context.Context, ch Channel, ev Event) error {
	endpoint := ch.URL + "/message"
	if ch.Token != "" {
		endpoint += "?token=" + url.QueryEscape(ch.Token)
	}
	payloadBytes, err := json.Marshal(buildGotifyPayload(ev))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return s.doRequest(req, "gotify")
}

func (s *Service) sendWebhook(ctx context.Context, ch Channel, ev Event) error {
	payloadBytes, err := json.Marshal(buildWebhookPayload(ev))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, bytes.NewReader(payloadBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if ch.Token != "" {
		req.Header.Set("Authorization", "Bearer "+ch.Token)
	}
	return s.doRequest(req, "webhook")
}

func (s *Service) doRequest(req *http.Request, provider string) error {
	resp, err := s.client.Do(req)
	if err != nil {
		return redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("%s notification failed: HTTP %d", provider, resp.StatusCode)
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
