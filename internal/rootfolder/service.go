package rootfolder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/guttarr/guttarr/internal/files"
	"github.com/google/uuid"
)

var (
	ErrValidation = errors.New("validation error")
	ErrConflict   = errors.New("root folder name or path already exists")
	ErrNotFound   = errors.New("root folder not found")
)

// RootFolder represents a library root directory with its own defaults.
type RootFolder struct {
	ID                      string    `json:"id"`
	Name                    string    `json:"name"`
	Path                    string    `json:"path"`
	MediaType               string    `json:"media_type"`
	DefaultMetadataProvider string    `json:"default_metadata_provider"`
	DefaultNamingTemplate   string    `json:"default_naming_template"`
	DefaultMonitorPolicy    string    `json:"default_monitor_policy"`
	DefaultMonitorSpecials  bool      `json:"default_monitor_specials"`
	DefaultMonitorOmnibuses bool      `json:"default_monitor_omnibuses"`
	Accessible              bool      `json:"accessible"`
	FreeSpaceBytes          uint64    `json:"free_space_bytes"`
	CreatedAt               time.Time `json:"created_at"`
	UpdatedAt               time.Time `json:"updated_at"`
}

// CreateInput defines fields required to create a root folder.
type CreateInput struct {
	Name                    string
	Path                    string
	MediaType               string
	DefaultMetadataProvider string
	DefaultNamingTemplate   string
	DefaultMonitorPolicy    string
	DefaultMonitorSpecials  *bool
	DefaultMonitorOmnibuses *bool
}

// UpdateInput defines fields for updating an existing root folder.
type UpdateInput = CreateInput

// Service manages root folders in SQLite.
type Service struct {
	db *sql.DB
}

// NewService creates a root folder service.
func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

// List returns all configured root folders enriched with live disk status.
func (s *Service) List(ctx context.Context) ([]RootFolder, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, path, media_type, default_metadata_provider, default_naming_template,
		       default_monitor_policy, default_monitor_specials, default_monitor_omnibuses,
		       created_at, updated_at
		FROM root_folders
		ORDER BY name ASC`)
	if err != nil {
		return nil, fmt.Errorf("list root folders: %w", err)
	}
	defer func() { _ = rows.Close() }()

	folders := make([]RootFolder, 0)
	for rows.Next() {
		var rf RootFolder
		var monSpec, monOmni int
		if err := rows.Scan(
			&rf.ID, &rf.Name, &rf.Path, &rf.MediaType,
			&rf.DefaultMetadataProvider, &rf.DefaultNamingTemplate,
			&rf.DefaultMonitorPolicy, &monSpec, &monOmni,
			&rf.CreatedAt, &rf.UpdatedAt,
		); err != nil {
			return nil, err
		}
		rf.DefaultMonitorSpecials = monSpec == 1
		rf.DefaultMonitorOmnibuses = monOmni == 1
		enrichDiskInfo(&rf)
		folders = append(folders, rf)
	}
	return folders, rows.Err()
}

func (s *Service) validateNotOverlappingRecycleBin(ctx context.Context, rootPath string) error {
	binPath, _, err := files.LoadRecycleBinConfig(ctx, s.db)
	if err != nil || binPath == "" {
		return nil
	}
	cleanRoot := filepath.Clean(rootPath)
	cleanBin := filepath.Clean(binPath)
	if cleanRoot == cleanBin || files.EnsurePathConfined(cleanBin, cleanRoot, false) == nil {
		return fmt.Errorf("%w: root folder path cannot overlap the configured Recycle Bin directory", ErrValidation)
	}
	return nil
}

// Create validates and inserts a new root folder.
func (s *Service) Create(ctx context.Context, in CreateInput) (*RootFolder, error) {
	rf, err := normalizeInput(in)
	if err != nil {
		return nil, err
	}
	if err := s.validateNotOverlappingRecycleBin(ctx, rf.Path); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	rf.ID = uuid.NewString()
	rf.CreatedAt = now
	rf.UpdatedAt = now

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO root_folders (
			id, name, path, media_type, default_metadata_provider, default_naming_template,
			default_monitor_policy, default_monitor_specials, default_monitor_omnibuses,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rf.ID, rf.Name, rf.Path, rf.MediaType, rf.DefaultMetadataProvider, rf.DefaultNamingTemplate,
		rf.DefaultMonitorPolicy, boolToInt(rf.DefaultMonitorSpecials), boolToInt(rf.DefaultMonitorOmnibuses),
		rf.CreatedAt, rf.UpdatedAt,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("insert root folder: %w", err)
	}

	enrichDiskInfo(&rf)
	return &rf, nil
}

// Update modifies an existing root folder.
func (s *Service) Update(ctx context.Context, id string, in UpdateInput) (*RootFolder, error) {
	rf, err := normalizeInput(in)
	if err != nil {
		return nil, err
	}
	if err := s.validateNotOverlappingRecycleBin(ctx, rf.Path); err != nil {
		return nil, err
	}

	rf.ID = id
	rf.UpdatedAt = time.Now().UTC()

	res, err := s.db.ExecContext(ctx, `
		UPDATE root_folders
		SET name = ?, path = ?, media_type = ?, default_metadata_provider = ?, default_naming_template = ?,
		    default_monitor_policy = ?, default_monitor_specials = ?, default_monitor_omnibuses = ?,
		    updated_at = ?
		WHERE id = ?`,
		rf.Name, rf.Path, rf.MediaType, rf.DefaultMetadataProvider, rf.DefaultNamingTemplate,
		rf.DefaultMonitorPolicy, boolToInt(rf.DefaultMonitorSpecials), boolToInt(rf.DefaultMonitorOmnibuses),
		rf.UpdatedAt, id,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("update root folder: %w", err)
	}

	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}

	enrichDiskInfo(&rf)
	return &rf, nil
}

// Delete removes a root folder by ID.
func (s *Service) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM root_folders WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete root folder: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func normalizeInput(in CreateInput) (RootFolder, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return RootFolder{}, fmt.Errorf("%w: name is required", ErrValidation)
	}

	rawPath := strings.TrimSpace(in.Path)
	if rawPath == "" || !filepath.IsAbs(rawPath) {
		return RootFolder{}, fmt.Errorf("%w: path must be an absolute directory path", ErrValidation)
	}
	cleanPath := filepath.Clean(rawPath)

	mediaType := strings.ToLower(strings.TrimSpace(in.MediaType))
	switch mediaType {
	case "bd", "comic", "manga", "mixed":
	default:
		return RootFolder{}, fmt.Errorf("%w: media_type must be one of bd, comic, manga, mixed", ErrValidation)
	}

	provider := strings.ToLower(strings.TrimSpace(in.DefaultMetadataProvider))
	if provider == "" {
		if mediaType == "comic" {
			provider = "comicvine"
		} else {
			provider = "bedetheque"
		}
	}

	template := strings.TrimSpace(in.DefaultNamingTemplate)
	if template == "" {
		template = "{Series Title} - T{Issue:00} - {Issue Title}.{Ext}"
	}
	if err := files.ValidateFileTemplate(template); err != nil {
		return RootFolder{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}

	policy := strings.ToLower(strings.TrimSpace(in.DefaultMonitorPolicy))
	if policy == "" {
		policy = "main_only"
	}
	switch policy {
	case "main_only", "all", "future", "none":
	default:
		return RootFolder{}, fmt.Errorf("%w: default_monitor_policy must be one of main_only, all, future, none", ErrValidation)
	}

	var monitorSpecials, monitorOmnibuses bool
	switch policy {
	case "none":
		monitorSpecials = false
		monitorOmnibuses = false
	case "all":
		monitorSpecials = true
		if in.DefaultMonitorSpecials != nil {
			monitorSpecials = *in.DefaultMonitorSpecials
		}
		monitorOmnibuses = true
		if in.DefaultMonitorOmnibuses != nil {
			monitorOmnibuses = *in.DefaultMonitorOmnibuses
		}
	default: // "main_only", "future"
		if in.DefaultMonitorSpecials != nil {
			monitorSpecials = *in.DefaultMonitorSpecials
		}
		if in.DefaultMonitorOmnibuses != nil {
			monitorOmnibuses = *in.DefaultMonitorOmnibuses
		}
	}

	return RootFolder{
		Name:                    name,
		Path:                    cleanPath,
		MediaType:               mediaType,
		DefaultMetadataProvider: provider,
		DefaultNamingTemplate:   template,
		DefaultMonitorPolicy:    policy,
		DefaultMonitorSpecials:  monitorSpecials,
		DefaultMonitorOmnibuses: monitorOmnibuses,
	}, nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func enrichDiskInfo(rf *RootFolder) {
	info, err := os.Stat(rf.Path)
	if err != nil || !info.IsDir() {
		rf.Accessible = false
		rf.FreeSpaceBytes = 0
		return
	}
	rf.Accessible = true

	var stat syscall.Statfs_t
	if err := syscall.Statfs(rf.Path, &stat); err == nil {
		rf.FreeSpaceBytes = stat.Bavail * uint64(stat.Bsize)
	}
}
