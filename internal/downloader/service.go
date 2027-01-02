package downloader

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guttarr/guttarr/internal/amule"
	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/google/uuid"
)

var (
	ErrNotFound = errors.New("download client not found")
	ErrNoClient = errors.New("no enabled download client configured for this protocol")
)

// GrabInput defines parameters to send a release to a download client.
type GrabInput struct {
	SeriesID    string
	IssueID     string
	IssueIDs    []string // Optional additional covered issue IDs (e.g. for multi-volume packs)
	GUID        string
	Title       string
	Indexer     string
	Protocol    string // torrent | usenet
	DownloadURL string
}

type qbitSession struct {
	mu          sync.Mutex
	fingerprint string
	client      *http.Client
	loggedIn    bool
}

// Service manages download clients, grabbing releases, and querying the unified queue.
type Service struct {
	db                 *sql.DB
	client             *http.Client
	secrets            *secretbox.Box
	qbitMu             sync.Mutex
	qbitSessions       map[string]*qbitSession
	amuleSessions      *amule.SessionManager
	directMu           sync.Mutex
	dataDir            string
	allowPrivateDirect bool
	direct             *directManager
}

// SetSecretBox configures AES-256-GCM encryption at rest for download client credentials.
func (s *Service) SetSecretBox(box *secretbox.Box) {
	s.secrets = box
}

// NewService creates a downloader service.
func NewService(db *sql.DB, httpClient *http.Client) *Service {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &Service{
		db:            db,
		client:        httpClient,
		qbitSessions:  make(map[string]*qbitSession),
		amuleSessions: amule.NewSessionManager(httpClient),
		direct:        newDirectManager(),
	}
}

func (s *Service) newQBitSession(cfg ClientConfig, fp string) *qbitSession {
	jar, _ := cookiejar.New(nil)
	c := *s.client
	c.Jar = jar
	return &qbitSession{
		fingerprint: fp,
		client:      &c,
	}
}

func (s *Service) getQBitSession(cfg ClientConfig) *qbitSession {
	fp := cfg.URL + "|" + cfg.Username + "|" + cfg.Password
	s.qbitMu.Lock()
	defer s.qbitMu.Unlock()
	if sess, ok := s.qbitSessions[cfg.ID]; ok && sess.fingerprint == fp {
		return sess
	}
	sess := s.newQBitSession(cfg, fp)
	s.qbitSessions[cfg.ID] = sess
	return sess
}

func (s *Service) resetQBitSession(cfg ClientConfig, stale *qbitSession) *qbitSession {
	fp := cfg.URL + "|" + cfg.Username + "|" + cfg.Password
	s.qbitMu.Lock()
	defer s.qbitMu.Unlock()
	if cur, ok := s.qbitSessions[cfg.ID]; ok && cur != stale && cur.fingerprint == fp {
		return cur
	}
	sess := s.newQBitSession(cfg, fp)
	s.qbitSessions[cfg.ID] = sess
	return sess
}

// ListClients returns all configured download clients with secrets stripped.
func (s *Service) ListClients(ctx context.Context) ([]ClientConfig, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, client_type, url, username, password, api_key, category, post_import_category, remove_completed, post_import_action, priority, enabled, created_at
		FROM download_clients ORDER BY priority ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]ClientConfig, 0)
	for rows.Next() {
		var c ClientConfig
		var en, rem int
		if err := rows.Scan(&c.ID, &c.Name, &c.ClientType, &c.URL, &c.Username, &c.Password, &c.APIKey, &c.Category, &c.PostImportCategory, &rem, &c.PostImportAction, &c.Priority, &en, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.Enabled = en == 1
		c.RemoveCompleted = (c.ClientType == "sabnzbd" || c.ClientType == "nzbget") && rem == 1
		if c.ClientType != "qbittorrent" {
			c.PostImportCategory = ""
		}
		if c.ClientType == "amule" && c.PostImportAction == "" {
			c.PostImportAction = "clear_completed"
		} else if c.ClientType != "amule" {
			c.PostImportAction = ""
		}
		c.HasSecret = c.Password != "" || c.APIKey != ""
		c.Password = ""
		c.APIKey = ""
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetClient returns a single configured download client with secrets stripped.
func (s *Service) GetClient(ctx context.Context, id string) (*ClientConfig, error) {
	cfg, err := s.getClientWithSecrets(ctx, id)
	if err != nil {
		return nil, err
	}
	cfg.Password = ""
	cfg.APIKey = ""
	return cfg, nil
}

func (s *Service) getClientWithSecrets(ctx context.Context, id string) (*ClientConfig, error) {
	var c ClientConfig
	var en, rem int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, client_type, url, username, password, api_key, category, post_import_category, remove_completed, post_import_action, priority, enabled, created_at
		FROM download_clients WHERE id = ?`, id,
	).Scan(&c.ID, &c.Name, &c.ClientType, &c.URL, &c.Username, &c.Password, &c.APIKey, &c.Category, &c.PostImportCategory, &rem, &c.PostImportAction, &c.Priority, &en, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.Enabled = en == 1
	c.RemoveCompleted = (c.ClientType == "sabnzbd" || c.ClientType == "nzbget") && rem == 1
	if c.ClientType != "qbittorrent" {
		c.PostImportCategory = ""
	}
	if c.ClientType == "amule" && c.PostImportAction == "" {
		c.PostImportAction = "clear_completed"
	} else if c.ClientType != "amule" {
		c.PostImportAction = ""
	}
	if c.Password != "" {
		dec, decErr := s.secrets.Decrypt(c.Password)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt download client password: %w", decErr)
		}
		c.Password = dec
	}
	if c.APIKey != "" {
		dec, decErr := s.secrets.Decrypt(c.APIKey)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt download client api key: %w", decErr)
		}
		c.APIKey = dec
	}
	c.HasSecret = c.Password != "" || c.APIKey != ""
	return &c, nil
}

func validateClientPostImport(cfg *ClientConfig) error {
	cfg.Category = strings.TrimSpace(cfg.Category)
	if cfg.Category == "" {
		cfg.Category = "guttarr"
	}
	cfg.PostImportCategory = strings.TrimSpace(cfg.PostImportCategory)
	cfg.PostImportAction = strings.ToLower(strings.TrimSpace(cfg.PostImportAction))
	switch cfg.ClientType {
	case "qbittorrent":
		cfg.RemoveCompleted = false
		cfg.PostImportAction = ""
		if cfg.PostImportCategory != "" && strings.EqualFold(cfg.PostImportCategory, cfg.Category) {
			return errors.New("post_import_category must differ from category")
		}
	case "amule":
		cfg.PostImportCategory = ""
		cfg.RemoveCompleted = false
		if cfg.PostImportAction == "" {
			cfg.PostImportAction = "clear_completed"
		}
		switch cfg.PostImportAction {
		case "clear_completed", "delete", "keep":
		default:
			return errors.New("post_import_action must be clear_completed, delete, or keep")
		}
	default:
		cfg.PostImportCategory = ""
		cfg.PostImportAction = ""
	}
	return nil
}

// CreateClient adds a new download client.
func (s *Service) CreateClient(ctx context.Context, cfg ClientConfig) (*ClientConfig, error) {
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if cfg.Name == "" || cfg.URL == "" {
		return nil, errors.New("name and URL are required")
	}
	validatedURL, valErr := netutil.ValidateHTTPURL(cfg.URL)
	if valErr != nil {
		return nil, fmt.Errorf("download client URL: %w", valErr)
	}
	cfg.URL = strings.TrimRight(validatedURL, "/")
	switch cfg.ClientType {
	case "qbittorrent", "sabnzbd", "nzbget", "amule":
	default:
		return nil, errors.New("client_type must be qbittorrent, sabnzbd, nzbget, or amule")
	}
	if err := validateClientPostImport(&cfg); err != nil {
		return nil, err
	}
	if cfg.Priority <= 0 {
		cfg.Priority = 1
	}

	now := time.Now().UTC()
	cfg.ID = uuid.NewString()
	cfg.CreatedAt = now
	cfg.HasSecret = cfg.Password != "" || cfg.APIKey != ""

	enInt := 0
	if cfg.Enabled {
		enInt = 1
	}
	remInt := 0
	if cfg.RemoveCompleted {
		remInt = 1
	}

	encPassword, encErr := s.secrets.Encrypt(cfg.Password)
	if encErr != nil {
		return nil, fmt.Errorf("encrypt download client password: %w", encErr)
	}
	encAPIKey, encErr := s.secrets.Encrypt(strings.TrimSpace(cfg.APIKey))
	if encErr != nil {
		return nil, fmt.Errorf("encrypt download client api key: %w", encErr)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO download_clients (id, name, client_type, url, username, password, api_key, category, post_import_category, remove_completed, post_import_action, priority, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cfg.ID, cfg.Name, cfg.ClientType, cfg.URL, strings.TrimSpace(cfg.Username), encPassword,
		encAPIKey, cfg.Category, cfg.PostImportCategory, remInt, cfg.PostImportAction, cfg.Priority, enInt, now, now,
	)
	if err != nil {
		return nil, err
	}
	cfg.Password = ""
	cfg.APIKey = ""
	return &cfg, nil
}

// UpdateClient updates an existing download client in place, preserving its ID, type,
// remote path mappings, and existing credentials when secret fields are left blank.
func (s *Service) UpdateClient(ctx context.Context, id string, cfg ClientConfig) (*ClientConfig, error) {
	existing, err := s.getClientWithSecrets(ctx, id)
	if err != nil {
		return nil, err
	}

	cfg.ID = existing.ID
	cfg.ClientType = existing.ClientType
	cfg.CreatedAt = existing.CreatedAt
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if cfg.Name == "" || cfg.URL == "" {
		return nil, errors.New("name and URL are required")
	}
	validatedURL, valErr := netutil.ValidateHTTPURL(cfg.URL)
	if valErr != nil {
		return nil, fmt.Errorf("download client URL: %w", valErr)
	}
	cfg.URL = strings.TrimRight(validatedURL, "/")
	if err := validateClientPostImport(&cfg); err != nil {
		return nil, err
	}
	if cfg.Priority <= 0 {
		cfg.Priority = 1
	}

	password := cfg.Password
	if password == "" {
		password = existing.Password
	}
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		apiKey = existing.APIKey
	}

	encPassword, encErr := s.secrets.Encrypt(password)
	if encErr != nil {
		return nil, fmt.Errorf("encrypt download client password: %w", encErr)
	}
	encAPIKey, encErr := s.secrets.Encrypt(apiKey)
	if encErr != nil {
		return nil, fmt.Errorf("encrypt download client api key: %w", encErr)
	}

	enInt := 0
	if cfg.Enabled {
		enInt = 1
	}
	remInt := 0
	if cfg.RemoveCompleted {
		remInt = 1
	}

	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE download_clients
		SET name = ?, url = ?, username = ?, password = ?, api_key = ?,
		    category = ?, post_import_category = ?, remove_completed = ?, post_import_action = ?,
		    priority = ?, enabled = ?, updated_at = ?
		WHERE id = ?`,
		cfg.Name, cfg.URL, strings.TrimSpace(cfg.Username), encPassword, encAPIKey,
		cfg.Category, cfg.PostImportCategory, remInt, cfg.PostImportAction,
		cfg.Priority, enInt, now, id,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}

	s.qbitMu.Lock()
	delete(s.qbitSessions, id)
	s.qbitMu.Unlock()
	s.amuleSessions.Invalidate(id)

	cfg.Username = strings.TrimSpace(cfg.Username)
	cfg.HasSecret = password != "" || apiKey != ""
	cfg.Password = ""
	cfg.APIKey = ""
	return &cfg, nil
}

// PostImportActionResult summarizes the client-side post-import action taken for a download.
type PostImportActionResult struct {
	ClientType        string
	MovedCategory     string
	RemovedFromClient bool
	ShouldCleanLocal  bool
	Description       string
}

// PostImportAction executes the configured post-import client handling for a completed download:
//   - qBittorrent: moves the torrent to post_import_category (creating it if needed) so it keeps seeding outside Guttarr's queue.
//   - SABnzbd / NZBGet: removes the completed NZB entry from client history when remove_completed is enabled.
func (s *Service) PostImportAction(ctx context.Context, clientID, downloadID string) (*PostImportActionResult, error) {
	clientID = strings.TrimSpace(clientID)
	downloadID = strings.TrimSpace(downloadID)
	if clientID == "" || downloadID == "" {
		return &PostImportActionResult{}, nil
	}
	if clientID == DirectClientID {
		return s.postImportDirectAction(ctx, downloadID)
	}
	cfg, err := s.getClientWithSecrets(ctx, clientID)
	if err != nil {
		return nil, err
	}

	res := &PostImportActionResult{ClientType: cfg.ClientType}
	switch cfg.ClientType {
	case "qbittorrent":
		targetCat := strings.TrimSpace(cfg.PostImportCategory)
		if targetCat == "" {
			return res, nil
		}
		if err := s.setQBittorrentCategoryWithSession(ctx, *cfg, downloadID, targetCat); err != nil {
			return nil, err
		}
		res.MovedCategory = targetCat
		res.Description = fmt.Sprintf("moved torrent to category %q", targetCat)
		return res, nil

	case "sabnzbd":
		if !cfg.RemoveCompleted {
			return res, nil
		}
		if err := deleteSABnzbdHistory(ctx, s.client, *cfg, downloadID); err != nil {
			return nil, err
		}
		res.RemovedFromClient = true
		res.ShouldCleanLocal = true
		res.Description = "removed NZB from SABnzbd history"
		return res, nil

	case "nzbget":
		if !cfg.RemoveCompleted {
			return res, nil
		}
		nzbID, convErr := strconv.Atoi(downloadID)
		if convErr != nil {
			return nil, fmt.Errorf("invalid nzbget download id %q: %w", downloadID, convErr)
		}
		if err := deleteNZBGetHistory(ctx, s.client, *cfg, nzbID); err != nil {
			return nil, err
		}
		res.RemovedFromClient = true
		res.ShouldCleanLocal = true
		res.Description = "removed NZB from NZBGet history"
		return res, nil

	case "amule":
		sess := s.amuleSessions.Get(cfg.ID, cfg.URL, cfg.Password)
		switch cfg.PostImportAction {
		case "clear_completed", "":
			if err := sess.ClearCompleted(ctx, downloadID); err != nil {
				return nil, err
			}
			res.RemovedFromClient = true
			res.ShouldCleanLocal = false
			res.Description = "cleared completed transfer from aMule queue (kept shared in Incoming)"
			return res, nil
		case "delete":
			if err := sess.DeleteCompleted(ctx, downloadID); err != nil {
				return nil, err
			}
			res.RemovedFromClient = true
			res.ShouldCleanLocal = false
			res.Description = "removed completed file from aMule and deleted from Incoming"
			return res, nil
		default:
			return res, nil
		}

	default:
		return res, nil
	}
}

// DeleteClient deletes a download client by ID.
func (s *Service) DeleteClient(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM download_clients WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.qbitMu.Lock()
	delete(s.qbitSessions, id)
	s.qbitMu.Unlock()
	s.amuleSessions.Invalidate(id)
	return nil
}

// TestClient verifies connectivity against a configured download client.
func (s *Service) TestClient(ctx context.Context, id string) (string, error) {
	cfg, err := s.getClientWithSecrets(ctx, id)
	if err != nil {
		return "", err
	}
	switch cfg.ClientType {
	case "qbittorrent":
		return testQBittorrent(ctx, s.client, *cfg)
	case "sabnzbd":
		return testSABnzbd(ctx, s.client, *cfg)
	case "nzbget":
		return testNZBGet(ctx, s.client, *cfg)
	case "amule":
		return s.amuleSessions.Get(cfg.ID, cfg.URL, cfg.Password).Test(ctx)
	default:
		return "", fmt.Errorf("unsupported client type: %s", cfg.ClientType)
	}
}

// GrabRelease dispatches a release to the highest-priority enabled client matching its protocol.
func (s *Service) GrabRelease(ctx context.Context, in GrabInput) (clientName string, err error) {
	if strings.TrimSpace(in.DownloadURL) == "" {
		return "", errors.New("download_url is required")
	}
	if in.Protocol == "ddl" {
		if _, valErr := netutil.ValidateHTTPURL(in.DownloadURL); valErr != nil {
			return "", fmt.Errorf("download_url: %w", valErr)
		}
		return s.grabDirectRelease(ctx, in)
	}
	if in.Protocol == "ed2k" {
		if valErr := netutil.ValidateED2KURL(in.DownloadURL); valErr != nil {
			return "", fmt.Errorf("download_url: %w", valErr)
		}
	} else if in.Protocol == "usenet" {
		if _, valErr := netutil.ValidateHTTPURL(in.DownloadURL); valErr != nil {
			return "", fmt.Errorf("download_url: %w", valErr)
		}
	} else {
		if valErr := netutil.ValidateDownloadURL(in.DownloadURL); valErr != nil {
			return "", fmt.Errorf("download_url: %w", valErr)
		}
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id FROM download_clients WHERE enabled = 1 ORDER BY priority ASC, name ASC`)
	if err != nil {
		return "", err
	}
	var candidateIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			candidateIDs = append(candidateIDs, id)
		}
	}
	_ = rows.Close()

	var selected *ClientConfig
	for _, id := range candidateIDs {
		cfg, err := s.getClientWithSecrets(ctx, id)
		if err != nil {
			continue
		}
		if ProtocolForType(cfg.ClientType) == in.Protocol {
			selected = cfg
			break
		}
	}
	if selected == nil {
		return "", ErrNoClient
	}

	switch selected.ClientType {
	case "qbittorrent":
		err = s.addQBittorrentWithSession(ctx, *selected, in.DownloadURL)
	case "sabnzbd":
		err = addSABnzbd(ctx, s.client, *selected, in.DownloadURL, in.Title)
	case "nzbget":
		err = addNZBGet(ctx, s.client, *selected, in.DownloadURL, in.Title)
	case "amule":
		sess := s.amuleSessions.Get(selected.ID, selected.URL, selected.Password)
		var cat *amule.Category
		cat, err = sess.EnsureCategory(ctx, selected.Category)
		if err == nil {
			err = sess.AddLinks(ctx, []string{in.DownloadURL}, cat.Index)
		}
	}
	if err != nil {
		return "", err
	}

	var seriesArg, issueArg any
	if in.SeriesID != "" {
		seriesArg = in.SeriesID
	}
	if in.IssueID != "" {
		issueArg = in.IssueID
	}

	now := time.Now().UTC()
	_, _ = s.db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'grabbed', ?)`,
		uuid.NewString(), seriesArg, issueArg, strings.TrimSpace(in.GUID), in.Title, in.Indexer, in.Protocol, selected.ID, now,
	)

	seenIssues := make(map[string]bool)
	markDownloading := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seenIssues[id] {
			return
		}
		seenIssues[id] = true
		_, _ = s.db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', updated_at = ? WHERE id = ?", now, id)
	}
	markDownloading(in.IssueID)
	for _, id := range in.IssueIDs {
		markDownloading(id)
	}

	return selected.Name, nil
}

// QueueReport captures aggregated queue items alongside per-client health information
// so callers (such as stale-download reconciliation) only act when all enabled clients responded cleanly.
type QueueReport struct {
	Items         []QueueItem
	FailedClients map[string]error
	QueriedCount  int
}

// ListQueueWithStatus aggregates live queue items across all enabled download clients
// and records any enabled clients that failed to respond.
func (s *Service) ListQueueWithStatus(ctx context.Context) (*QueueReport, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id FROM download_clients WHERE enabled = 1 ORDER BY priority ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()

	report := &QueueReport{
		Items:         make([]QueueItem, 0),
		FailedClients: make(map[string]error),
		QueriedCount:  len(ids),
	}
	for _, id := range ids {
		cfg, err := s.getClientWithSecrets(ctx, id)
		if err != nil {
			report.FailedClients[id] = err
			continue
		}
		var items []QueueItem
		switch cfg.ClientType {
		case "qbittorrent":
			items, err = s.queueQBittorrentWithSession(ctx, *cfg)
		case "sabnzbd":
			items, err = queueSABnzbd(ctx, s.client, *cfg)
		case "nzbget":
			items, err = queueNZBGet(ctx, s.client, *cfg)
		case "amule":
			items, err = queueAMule(ctx, s.amuleSessions.Get(cfg.ID, cfg.URL, cfg.Password), *cfg)
		default:
			err = fmt.Errorf("unsupported client type: %s", cfg.ClientType)
		}
		if err != nil {
			report.FailedClients[id] = err
			continue
		}
		report.Items = append(report.Items, items...)
	}

	directItems, directQueried, directErr := s.listDirectQueueItems(ctx)
	if directErr != nil {
		report.FailedClients[DirectClientID] = directErr
	} else {
		if directQueried {
			report.QueriedCount++
		}
		report.Items = append(report.Items, directItems...)
	}

	return report, nil
}

// ListQueue aggregates live queue items across all enabled download clients.
func (s *Service) ListQueue(ctx context.Context) ([]QueueItem, error) {
	rep, err := s.ListQueueWithStatus(ctx)
	if err != nil {
		return nil, err
	}
	return rep.Items, nil
}
