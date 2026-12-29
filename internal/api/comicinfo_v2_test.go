package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComicInfoV2APIEndpoints(t *testing.T) {
	srv := newTestServer(t)

	// Setup admin & capture cookie.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// 1. Update provider default_language_iso.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/providers/bedetheque", bytes.NewBufferString(`{
		"enabled": true,
		"base_url": "https://www.bedetheque.com",
		"rate_limit_rpm": 20,
		"default_language_iso": "fr"
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"default_language_iso":"fr"`)

	// 2. Update file management settings with embed_comicinfo_pages.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/file-management", bytes.NewBufferString(`{
		"series_folder_template": "{Series Title} ({Year})",
		"file_naming_template": "{Series Title} - T{Issue:00}.{Ext}",
		"use_hardlinks": true,
		"auto_convert_mode": "cbr_to_cbz",
		"embed_comicinfo": true,
		"auto_sync_comicinfo": true,
		"embed_comicinfo_pages": true
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"embed_comicinfo_pages":true`)

	// 3. Mock Bedetheque server, add series, patch language_iso, preview issue ComicInfo.xml.
	mockBdt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="/serie-1805-BD-Aldebaran.html">Aldébaran</a></h1>
				<div class="bdt-ah-by">· <b class="bdt-sh-parution">Série finie</b> · 1994</div>
				<dl class="bdt-sheet">
					<dt>Genre</dt><dd>Science-Fiction</dd>
					<dt>Collection</dt><dd>Mondes</dd>
					<dt>Public</dt><dd>Tous publics</dd>
				</dl>
				<p class="serie-synopsis">Synopsis série.</p>
			</section>
			<article class="bdt-album">
				<a itemprop="url" href="https://www.bedetheque.com/BD-Aldebaran-Tome-1-27141.html"><span itemprop="name">1. La catastrophe</span></a>
				<dl class="bdt-sheet">
					<dt>Scénario</dt><dd><a href="/auteur-105.html"><span itemprop="author">Martin, Jacques</span></a></dd>
					<dt>Couleurs</dt><dd><a href="/auteur-1.html">Leo</a></dd>
					<dt></dt><dd><a href="/auteur-2.html">Scarlett</a></dd>
					<dt>Editeur</dt><dd><span itemprop="publisher">Dargaud</span></dd>
				</dl>
				<p class="bdt-album-synopsis">Résumé du tome 1.</p>
			</article>
		</body></html>`))
	}))
	defer mockBdt.Close()

	// Point bedetheque provider to mock server.
	provPayload, _ := json.Marshal(map[string]any{
		"enabled":              true,
		"base_url":             mockBdt.URL,
		"rate_limit_rpm":       20,
		"default_language_iso": "fr",
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/providers/bedetheque", bytes.NewReader(provPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// Create root folder.
	rfPayload, _ := json.Marshal(map[string]any{
		"name":                      "BDs",
		"path":                      t.TempDir(),
		"media_type":                "bd",
		"default_metadata_provider": "bedetheque",
		"default_naming_template":   "{Series Title} - T{Issue:00}.{Ext}",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/root-folders", bytes.NewReader(rfPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var rf struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rf))

	// Add series.
	addPayload, _ := json.Marshal(map[string]any{
		"root_folder_id": rf.ID,
		"provider":       "bedetheque",
		"external_id":    "1805",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/series", bytes.NewReader(addPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var sr struct {
		ID                   string `json:"id"`
		EffectiveLanguageISO string `json:"effective_language_iso"`
		Genres               string `json:"genres"`
		Issues               []struct {
			ID string `json:"id"`
		} `json:"issues"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sr))
	assert.Equal(t, "fr", sr.EffectiveLanguageISO)
	assert.Equal(t, "Science-Fiction", sr.Genres)
	require.Len(t, sr.Issues, 1)

	// Patch series language_iso to "de".
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/series/"+sr.ID, bytes.NewBufferString(`{"language_iso":"de"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"language_iso":"de"`)
	assert.Contains(t, rec.Body.String(), `"effective_language_iso":"de"`)

	// Preview ComicInfo.xml for issue 1.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/issues/"+sr.Issues[0].ID+"/comicinfo", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var preview struct {
		XML                 string `json:"xml"`
		UsingSeriesSynopsis bool   `json:"using_series_synopsis"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &preview))
	assert.False(t, preview.UsingSeriesSynopsis)
	assert.Contains(t, preview.XML, "<LanguageISO>de</LanguageISO>")
	assert.Contains(t, preview.XML, "<Writer>Jacques Martin</Writer>")
	assert.Contains(t, preview.XML, "<Colorist>Leo, Scarlett</Colorist>")
	assert.Contains(t, preview.XML, "<Summary>Résumé du tome 1.</Summary>")
	assert.Contains(t, preview.XML, "<AgeRating>Everyone</AgeRating>")
	assert.Contains(t, preview.XML, "<Manga>No</Manga>")
}
