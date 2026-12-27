package notify

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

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

// Channel represents a configured notification target.
type Channel struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Provider   string    `json:"provider"` // discord | gotify | webhook
	URL        string    `json:"url"`
	Token      string    `json:"token,omitempty"`
	HasToken   bool      `json:"has_token"`
	OnGrab     bool      `json:"on_grab"`
	OnImport   bool      `json:"on_import"`
	OnNewIssue bool      `json:"on_new_issue"`
	OnError    bool      `json:"on_error"`
	Enabled    bool      `json:"enabled"`
	CreatedAt  time.Time `json:"created_at"`
}

// Service manages notification channels and dispatches alerts.
type Service struct {
	db     *sql.DB
	client *http.Client
}

// NewService constructs a notification service.
func NewService(db *sql.DB, client *http.Client) *Service {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &Service{db: db, client: client}
}

// ListChannels returns all notification channels with tokens redacted.
func (s *Service) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, provider, url, token, on_grab, on_import, on_new_issue, on_error, enabled, created_at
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
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.Provider, &ch.URL, &token, &onGrab, &onImport, &onNew, &onErr, &enabled, &ch.CreatedAt); err != nil {
			return nil, err
		}
		ch.HasToken = token != ""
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
	in.Name = strings.TrimSpace(in.Name)
	in.Provider = strings.ToLower(strings.TrimSpace(in.Provider))
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if in.Name == "" || in.URL == "" {
		return nil, errors.New("name and url are required")
	}
	switch in.Provider {
	case "discord", "gotify", "webhook":
	default:
		return nil, fmt.Errorf("unsupported notification provider: %s", in.Provider)
	}

	in.ID = uuid.NewString()
	in.CreatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notification_channels (id, name, provider, url, token, on_grab, on_import, on_new_issue, on_error, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.Name, in.Provider, in.URL, in.Token,
		boolToInt(in.OnGrab), boolToInt(in.OnImport), boolToInt(in.OnNewIssue), boolToInt(in.OnError), boolToInt(in.Enabled),
		in.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	in.HasToken = in.Token != ""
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

// TestChannel sends a test message to a single channel.
func (s *Service) TestChannel(ctx context.Context, id string) error {
	ch, err := s.getChannelWithSecret(ctx, id)
	if err != nil {
		return err
	}
	return s.send(ctx, *ch, EventTest, "Guttarr Test Notification", "Your Guttarr notification channel is configured and working.")
}

// Dispatch sends a notification to all enabled channels subscribed to the given event.
func (s *Service) Dispatch(ctx context.Context, event EventType, title, message string) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, provider, url, token, on_grab, on_import, on_new_issue, on_error, enabled, created_at
		FROM notification_channels WHERE enabled = 1`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var channels []Channel
	for rows.Next() {
		var ch Channel
		var onGrab, onImport, onNew, onErr, enabled int
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.Provider, &ch.URL, &ch.Token, &onGrab, &onImport, &onNew, &onErr, &enabled, &ch.CreatedAt); err != nil {
			continue
		}
		ch.OnGrab = onGrab == 1
		ch.OnImport = onImport == 1
		ch.OnNewIssue = onNew == 1
		ch.OnError = onErr == 1
		ch.Enabled = enabled == 1
		if matchesEvent(ch, event) {
			channels = append(channels, ch)
		}
	}

	var firstErr error
	for _, ch := range channels {
		if err := s.send(ctx, ch, event, title, message); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Service) getChannelWithSecret(ctx context.Context, id string) (*Channel, error) {
	var ch Channel
	var onGrab, onImport, onNew, onErr, enabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, provider, url, token, on_grab, on_import, on_new_issue, on_error, enabled, created_at
		FROM notification_channels WHERE id = ?`, id).
		Scan(&ch.ID, &ch.Name, &ch.Provider, &ch.URL, &ch.Token, &onGrab, &onImport, &onNew, &onErr, &enabled, &ch.CreatedAt)
	if err != nil {
		return nil, err
	}
	ch.OnGrab = onGrab == 1
	ch.OnImport = onImport == 1
	ch.OnNewIssue = onNew == 1
	ch.OnError = onErr == 1
	ch.Enabled = enabled == 1
	return &ch, nil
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

func (s *Service) send(ctx context.Context, ch Channel, event EventType, title, message string) error {
	var endpoint string
	var payload []byte
	var err error

	switch ch.Provider {
	case "discord":
		endpoint = ch.URL
		color := 16098851 // amber
		if event == EventImport {
			color = 1096065 // emerald
		} else if event == EventError {
			color = 15680580 // red
		}
		payload, err = json.Marshal(map[string]any{
			"username": "Guttarr",
			"embeds": []map[string]any{
				{
					"title":       title,
					"description": message,
					"color":       color,
					"timestamp":   time.Now().UTC().Format(time.RFC3339),
				},
			},
		})
	case "gotify":
		endpoint = ch.URL + "/message"
		if ch.Token != "" {
			endpoint += "?token=" + url.QueryEscape(ch.Token)
		}
		payload, err = json.Marshal(map[string]any{
			"title":    title,
			"message":  message,
			"priority": 5,
		})
	case "webhook":
		endpoint = ch.URL
		payload, err = json.Marshal(map[string]any{
			"event":     string(event),
			"title":     title,
			"message":   message,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
	default:
		return fmt.Errorf("unsupported provider: %s", ch.Provider)
	}
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if ch.Provider == "webhook" && ch.Token != "" {
		req.Header.Set("Authorization", "Bearer "+ch.Token)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("%s notification failed: HTTP %d", ch.Provider, resp.StatusCode)
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
