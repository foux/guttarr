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
		SELECT id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at
		FROM root_folders
		ORDER BY name ASC`)
	if err != nil {
		return nil, fmt.Errorf("list root folders: %w", err)
	}
	defer func() { _ = rows.Close() }()

	folders := make([]RootFolder, 0)
	for rows.Next() {
		var rf RootFolder
		if err := rows.Scan(
			&rf.ID, &rf.Name, &rf.Path, &rf.MediaType,
			&rf.DefaultMetadataProvider, &rf.DefaultNamingTemplate,
			&rf.CreatedAt, &rf.UpdatedAt,
		); err != nil {
			return nil, err
		}
		enrichDiskInfo(&rf)
		folders = append(folders, rf)
	}
	return folders, rows.Err()
}

// Create validates and inserts a new root folder.
func (s *Service) Create(ctx context.Context, in CreateInput) (*RootFolder, error) {
	rf, err := normalizeInput(in)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	rf.ID = uuid.NewString()
	rf.CreatedAt = now
	rf.UpdatedAt = now

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		rf.ID, rf.Name, rf.Path, rf.MediaType, rf.DefaultMetadataProvider, rf.DefaultNamingTemplate, rf.CreatedAt, rf.UpdatedAt,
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

	rf.ID = id
	rf.UpdatedAt = time.Now().UTC()

	res, err := s.db.ExecContext(ctx, `
		UPDATE root_folders
		SET name = ?, path = ?, media_type = ?, default_metadata_provider = ?, default_naming_template = ?, updated_at = ?
		WHERE id = ?`,
		rf.Name, rf.Path, rf.MediaType, rf.DefaultMetadataProvider, rf.DefaultNamingTemplate, rf.UpdatedAt, id,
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

	return RootFolder{
		Name:                    name,
		Path:                    cleanPath,
		MediaType:               mediaType,
		DefaultMetadataProvider: provider,
		DefaultNamingTemplate:   template,
	}, nil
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
