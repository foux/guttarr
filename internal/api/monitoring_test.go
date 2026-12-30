package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type monitoringStubProvider struct {
	issues []metadata.IssueMetadata
}

func (p *monitoringStubProvider) ID() string          { return "bedetheque" }
func (p *monitoringStubProvider) DisplayName() string { return "Bedetheque" }
func (p *monitoringStubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (p *monitoringStubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, id string) (*metadata.SeriesDetails, error) {
	return &metadata.SeriesDetails{
		Provider:   "bedetheque",
		ExternalID: id,
		Title:      "Thorgal",
		Publisher:  "Le Lombard",
		Status:     "continuing",
		StartYear:  1980,
		MediaType:  "bd",
		Issues:     p.issues,
	}, nil
}
func (p *monitoringStubProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}

func TestMonitoringPolicyAPIFlow(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "mon-api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	stub := &monitoringStubProvider{
		issues: []metadata.IssueMetadata{
			{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Tome 1", ReleaseDate: "1980-01-01"},
			{ExternalID: "2", Number: "HS1", SortOrder: 1, IssueType: "special", Title: "Hors-Serie 1", ReleaseDate: "2010-01-01"},
			{ExternalID: "3", Number: "INT1", SortOrder: 1, IssueType: "omnibus", Title: "Integrale 1", ReleaseDate: "2015-01-01"},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	srv := api.NewServer(api.Options{
		DB:              db,
		Version:         "0.2.0-test",
		MetadataManager: metaMgr,
	})

	// Setup admin.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Create root folder with main_only + monitor specials, no omnibuses.
	rfPayload, _ := json.Marshal(map[string]any{
		"name":                      "BDs",
		"path":                      t.TempDir(),
		"media_type":                "bd",
		"default_monitor_policy":    "main_only",
		"default_monitor_specials":  true,
		"default_monitor_omnibuses": false,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/root-folders", bytes.NewReader(rfPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var rf struct {
		ID                      string `json:"id"`
		DefaultMonitorPolicy    string `json:"default_monitor_policy"`
		DefaultMonitorSpecials  bool   `json:"default_monitor_specials"`
		DefaultMonitorOmnibuses bool   `json:"default_monitor_omnibuses"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rf))
	assert.Equal(t, "main_only", rf.DefaultMonitorPolicy)
	assert.True(t, rf.DefaultMonitorSpecials)
	assert.False(t, rf.DefaultMonitorOmnibuses)

	// Add series without monitor_policy -> inherits root folder's main + HS (no omnibus).
	addPayload, _ := json.Marshal(map[string]any{
		"root_folder_id": rf.ID,
		"folder_name":    "Thorgal",
		"provider":       "bedetheque",
		"external_id":    "12",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/series", bytes.NewReader(addPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var detail struct {
		ID                     string `json:"id"`
		MonitorPolicy          string `json:"monitor_policy"`
		MonitorSpecials        bool   `json:"monitor_specials"`
		MonitorOmnibuses       bool   `json:"monitor_omnibuses"`
		MonitorPolicyInherited bool   `json:"monitor_policy_inherited"`
		Issues                 []struct {
			Number    string `json:"number"`
			Monitored bool   `json:"monitored"`
		} `json:"issues"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &detail))
	assert.True(t, detail.MonitorPolicyInherited)
	assert.Equal(t, "main_only", detail.MonitorPolicy)
	assert.True(t, detail.MonitorSpecials)
	assert.False(t, detail.MonitorOmnibuses)
	require.Len(t, detail.Issues, 3)

	byNum := map[string]bool{}
	for _, iss := range detail.Issues {
		byNum[iss.Number] = iss.Monitored
	}
	assert.True(t, byNum["1"])
	assert.True(t, byNum["HS1"])
	assert.False(t, byNum["INT1"])

	// PATCH series to override policy to main_only (no HS, no omnibus) and apply to existing issues.
	patchPayload, _ := json.Marshal(map[string]any{
		"monitor_policy":    "main_only",
		"monitor_specials":  false,
		"monitor_omnibuses": false,
		"apply_to_existing": true,
	})
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/series/"+detail.ID, bytes.NewReader(patchPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &detail))
	assert.False(t, detail.MonitorPolicyInherited)
	assert.False(t, detail.MonitorSpecials)
	for _, iss := range detail.Issues {
		byNum[iss.Number] = iss.Monitored
	}
	assert.True(t, byNum["1"])
	assert.False(t, byNum["HS1"])
	assert.False(t, byNum["INT1"])
}
