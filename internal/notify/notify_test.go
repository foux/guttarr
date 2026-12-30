package notify_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/notify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationChannelsDispatchAndTest(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "notify.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var discordHits, gotifyHits, webhookHits atomic.Int32
	var gotifyToken, webhookAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/discord":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "Guttarr", body["username"])
			discordHits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case "/gotify/message":
			gotifyToken = r.URL.Query().Get("token")
			gotifyHits.Add(1)
			w.WriteHeader(http.StatusOK)
		case "/webhook":
			webhookAuth = r.Header.Get("Authorization")
			webhookHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	svc := notify.NewService(db, srv.Client())

	d, err := svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord", Provider: "discord", URL: srv.URL + "/discord",
		OnGrab: true, OnImport: true, Enabled: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "thumbnail", d.CoverStyle)

	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Gotify", Provider: "gotify", URL: srv.URL + "/gotify", Token: "app-secret",
		OnImport: true, Enabled: true,
	})
	require.NoError(t, err)

	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Webhook", Provider: "webhook", URL: srv.URL + "/webhook", Token: "bearer-tok",
		OnNewIssue: true, Enabled: true,
	})
	require.NoError(t, err)

	// TestChannel triggers Discord once with a rich test embed.
	require.NoError(t, svc.TestChannel(ctx, d.ID))
	assert.Equal(t, int32(1), discordHits.Load())

	// Dispatch import -> Discord + Gotify, NOT Webhook.
	require.NoError(t, svc.Dispatch(ctx, notify.EventImport, "Imported", "Alix #45"))
	assert.Equal(t, int32(2), discordHits.Load())
	assert.Equal(t, int32(1), gotifyHits.Load())
	assert.Equal(t, "app-secret", gotifyToken)
	assert.Equal(t, int32(0), webhookHits.Load())

	// Dispatch new_issue -> Webhook only.
	require.NoError(t, svc.Dispatch(ctx, notify.EventNewIssue, "New Issue", "Alix #46"))
	assert.Equal(t, int32(1), webhookHits.Load())
	assert.Equal(t, "Bearer bearer-tok", webhookAuth)

	// Token is redacted on list.
	list, err := svc.ListChannels(ctx)
	require.NoError(t, err)
	require.Len(t, list, 3)
	for _, ch := range list {
		assert.Empty(t, ch.Token)
	}
}

func TestUpdateChannelPreservesTokenAndOptions(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "update.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var lastToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastToken = r.URL.Query().Get("token")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	svc := notify.NewService(db, srv.Client())

	ch, err := svc.CreateChannel(ctx, notify.Channel{
		Name: "Gotify Mobile", Provider: "gotify", URL: srv.URL, Token: "initial-secret",
		OnImport: true, Enabled: true,
	})
	require.NoError(t, err)
	assert.True(t, ch.HasToken)
	assert.Empty(t, ch.Token)

	// Update without providing a new token: existing token must be preserved.
	updated, err := svc.UpdateChannel(ctx, ch.ID, notify.Channel{
		Name: "Gotify Renamed", Provider: "gotify", URL: srv.URL, Token: "",
		OnGrab: true, OnImport: true, OnError: true, Enabled: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Gotify Renamed", updated.Name)
	assert.True(t, updated.HasToken)
	assert.Empty(t, updated.Token)
	assert.True(t, updated.OnGrab)
	assert.True(t, updated.OnError)

	require.NoError(t, svc.TestChannel(ctx, ch.ID))
	assert.Equal(t, "initial-secret", lastToken)

	// Discord channel update with custom username, avatar URL, and cover style.
	dc, err := svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord", Provider: "discord", URL: srv.URL + "/dc",
		Username: "ComicBot", AvatarURL: "https://example.com/icon.png", CoverStyle: "large",
		OnImport: true, Enabled: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "ComicBot", dc.Username)
	assert.Equal(t, "https://example.com/icon.png", dc.AvatarURL)
	assert.Equal(t, "large", dc.CoverStyle)

	_, err = svc.UpdateChannel(ctx, dc.ID, notify.Channel{
		Name: "Discord", Provider: "discord", URL: srv.URL + "/dc", CoverStyle: "invalid",
	})
	require.Error(t, err)
}

func TestRichNotificationsDiscordMultipartGotifyAndWebhook(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "rich.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	fakeJPEG := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0xFF, 0xD9}
	var coverHits atomic.Int32

	type capturedDiscord struct {
		isMultipart bool
		payload     map[string]any
		fileNames   []string
		fileSize    int
	}
	var mu sync.Mutex
	var discordReqs []capturedDiscord
	var gotifyPayload map[string]any
	var webhookPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/covers/cb-t00.jpg":
			coverHits.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(fakeJPEG)
		case "/covers/forbidden.jpg":
			w.WriteHeader(http.StatusForbidden)
		case "/discord", "/discord-large", "/discord-none":
			rec := capturedDiscord{}
			ct := r.Header.Get("Content-Type")
			mediaType, params, err := mime.ParseMediaType(ct)
			require.NoError(t, err)
			if strings.HasPrefix(mediaType, "multipart/") {
				rec.isMultipart = true
				mr := multipart.NewReader(r.Body, params["boundary"])
				for {
					part, err := mr.NextPart()
					if err == io.EOF {
						break
					}
					require.NoError(t, err)
					data, err := io.ReadAll(part)
					require.NoError(t, err)
					if part.FormName() == "payload_json" {
						require.NoError(t, json.Unmarshal(data, &rec.payload))
					} else {
						rec.fileNames = append(rec.fileNames, part.FileName())
						rec.fileSize += len(data)
					}
				}
			} else {
				require.NoError(t, json.NewDecoder(r.Body).Decode(&rec.payload))
			}
			mu.Lock()
			discordReqs = append(discordReqs, rec)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/gotify/message":
			var p map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&p))
			mu.Lock()
			gotifyPayload = p
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case "/webhook":
			var p map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&p))
			mu.Lock()
			webhookPayload = p
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Seed root folder, series, issue, book_file, and download_history.
	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at)
		VALUES ('rf-1', 'BDs — Tous-publics', '/datas/medias/BDs/Tous-publics', 'bd', 'bedetheque', ?)`, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, cover_url, monitored, created_at, updated_at)
		VALUES ('ser-1', 'rf-1', 'Caroline Baldwin', 'Caroline Baldwin', 'caroline baldwin', 'bd', 'bedetheque', 'continuing', 'Paquet', 1998, ?, 1, ?, ?)`,
		srv.URL+"/covers/series.jpg", now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, writers, artists, cover_url, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-1', '0', 0, 'volume', 'Le Voyageur', '2023-09-20', 'André Taymans', 'Bruno Wesel', ?, 1, 'downloaded', ?, ?)`,
		srv.URL+"/covers/cb-t00.jpg", now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, comicinfo_synced_at, created_at)
		VALUES ('bf-1', 'ser-1', 'iss-1', 'Caroline Baldwin - T00 - Le Voyageur (2023).cbz', 'cbz', 149212160, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, status, created_at)
		VALUES ('dh-1', 'ser-1', 'iss-1', 'Caroline.Baldwin.T00.Le.Voyageur-Albert', 'YggTorrent (Prowlarr)', 'torrent', 'imported', ?)`, now)
	require.NoError(t, err)

	svc := notify.NewService(db, srv.Client())
	svc.SetPublicURL("https://guttarr.example.com")

	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord Thumb", Provider: "discord", URL: srv.URL + "/discord",
		Username: "Guttarr BD", CoverStyle: "thumbnail", OnImport: true, OnGrab: true, OnNewIssue: true, OnError: true, Enabled: true,
	})
	require.NoError(t, err)
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord Large", Provider: "discord", URL: srv.URL + "/discord-large",
		CoverStyle: "large", OnImport: true, Enabled: true,
	})
	require.NoError(t, err)
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord None", Provider: "discord", URL: srv.URL + "/discord-none",
		CoverStyle: "none", OnImport: true, Enabled: true,
	})
	require.NoError(t, err)
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Gotify", Provider: "gotify", URL: srv.URL + "/gotify",
		OnImport: true, Enabled: true,
	})
	require.NoError(t, err)
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Webhook", Provider: "webhook", URL: srv.URL + "/webhook",
		OnImport: true, Enabled: true,
	})
	require.NoError(t, err)

	// Dispatch enriched import event.
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:         notify.EventImport,
		SeriesID:     "ser-1",
		IssueID:      "iss-1",
		ReleaseTitle: "Caroline.Baldwin.T00.Le.Voyageur-Albert",
		SourceFormat: "cbr",
	}))

	// Cover should be fetched only once even across multiple Discord channels.
	assert.Equal(t, int32(1), coverHits.Load())

	mu.Lock()
	require.Len(t, discordReqs, 3)
	// Channel 1: thumbnail multipart
	thumbReq := discordReqs[0]
	largeReq := discordReqs[1]
	noneReq := discordReqs[2]
	mu.Unlock()

	// Find each by username/structure (channels are ordered by name: Discord Large, Discord None, Discord Thumb).
	var foundThumb, foundLarge, foundNone bool
	for _, r := range []capturedDiscord{thumbReq, largeReq, noneReq} {
		embeds, ok := r.payload["embeds"].([]any)
		require.True(t, ok)
		require.Len(t, embeds, 1)
		emb := embeds[0].(map[string]any)
		assert.Equal(t, "Caroline Baldwin — T00", emb["title"])
		assert.Equal(t, "https://guttarr.example.com/series/ser-1", emb["url"])
		assert.Equal(t, float64(1096065), emb["color"])

		author := emb["author"].(map[string]any)
		assert.Equal(t, "Issue Imported", author["name"])
		assert.NotEmpty(t, author["icon_url"])

		fields := fieldMap(emb["fields"].([]any))
		assert.Equal(t, "Le Voyageur", fields["Issue"])
		assert.Equal(t, "Paquet", fields["Publisher"])
		assert.Equal(t, "2023-09-20", fields["Release Date"])
		assert.Equal(t, "BDs — Tous-publics", fields["Library"])
		assert.Equal(t, "142.3 MiB", fields["Size"])
		assert.Equal(t, "CBR → CBZ", fields["Format"])
		assert.Equal(t, "Hardlink · ComicInfo", fields["Import"])
		assert.Equal(t, "André Taymans, Bruno Wesel", fields["Authors"])
		assert.Equal(t, "YggTorrent (Prowlarr)", fields["Indexer"])
		assert.Contains(t, fields["Filename"], "Caroline Baldwin/Caroline Baldwin - T00 - Le Voyageur (2023).cbz")

		switch {
		case r.payload["username"] == "Guttarr BD":
			foundThumb = true
			assert.True(t, r.isMultipart)
			assert.Equal(t, len(fakeJPEG), r.fileSize)
			thumb := emb["thumbnail"].(map[string]any)
			assert.Equal(t, "attachment://cover.jpg", thumb["url"])
			assert.Nil(t, emb["image"])
		case emb["image"] != nil:
			foundLarge = true
			assert.True(t, r.isMultipart)
			img := emb["image"].(map[string]any)
			assert.Equal(t, "attachment://cover.jpg", img["url"])
			assert.Nil(t, emb["thumbnail"])
		default:
			foundNone = true
			assert.False(t, r.isMultipart)
			assert.Nil(t, emb["thumbnail"])
			assert.Nil(t, emb["image"])
		}
	}
	assert.True(t, foundThumb)
	assert.True(t, foundLarge)
	assert.True(t, foundNone)

	// Gotify markdown check.
	require.NotNil(t, gotifyPayload)
	assert.Contains(t, gotifyPayload["title"], "Caroline Baldwin")
	assert.Contains(t, gotifyPayload["message"], "Le Voyageur")
	assert.Contains(t, gotifyPayload["message"], "CBR → CBZ")
	extras := gotifyPayload["extras"].(map[string]any)
	display := extras["client::display"].(map[string]any)
	assert.Equal(t, "text/markdown", display["contentType"])

	// Generic webhook structured JSON check.
	require.NotNil(t, webhookPayload)
	assert.Equal(t, "import", webhookPayload["event"])
	assert.NotEmpty(t, webhookPayload["message"])
	serObj := webhookPayload["series"].(map[string]any)
	assert.Equal(t, "Caroline Baldwin", serObj["title"])
	assert.Equal(t, "https://guttarr.example.com/series/ser-1", serObj["url"])
	fileObj := webhookPayload["file"].(map[string]any)
	assert.Equal(t, "cbz", fileObj["format"])
	assert.Equal(t, "cbr", fileObj["source_format"])
	assert.Equal(t, true, fileObj["hardlinked"])

	// Cover fetch failure falls back cleanly to direct URL without failing dispatch.
	mu.Lock()
	discordReqs = nil
	mu.Unlock()
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:           notify.EventGrab,
		SeriesTitle:    "Fallback Series",
		IssueLabel:     "T01",
		CoverURL:       srv.URL + "/covers/forbidden.jpg",
		DownloadClient: "qBittorrent",
		Indexer:        "Prowlarr",
		Protocol:       "torrent",
		GrabSource:     "RSS Sync",
		SizeBytes:      52428800,
		ReleaseTitle:   "Fallback.T01.cbz",
	}))
	mu.Lock()
	require.Len(t, discordReqs, 1)
	fb := discordReqs[0]
	mu.Unlock()
	assert.False(t, fb.isMultipart)
	fbEmb := fb.payload["embeds"].([]any)[0].(map[string]any)
	assert.Equal(t, srv.URL+"/covers/forbidden.jpg", fbEmb["thumbnail"].(map[string]any)["url"])
	fbFields := fieldMap(fbEmb["fields"].([]any))
	assert.Equal(t, "qBittorrent", fbFields["Client"])
	assert.Equal(t, "50.0 MiB", fbFields["Size"])
	assert.Equal(t, "RSS Sync", fbFields["Source"])
	assert.Contains(t, fbFields["Release"], "Fallback.T01.cbz")

	// New Issue + Error events.
	mu.Lock()
	discordReqs = nil
	mu.Unlock()
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:     notify.EventNewIssue,
		SeriesID: "ser-1",
		AddedIssues: []notify.AddedIssueSummary{
			{Number: "21", IssueType: "volume", Title: "Nouvel Album", ReleaseDate: "2026-11-01"},
			{Number: "2", IssueType: "special", Title: "Hors-Série", ReleaseDate: "2026-12-01"},
		},
	}))
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:     notify.EventError,
		TaskID:   "import_completed",
		TaskName: "Import Completed Downloads",
		ErrorMsg: "qBittorrent: connection refused",
	}))
	mu.Lock()
	require.Len(t, discordReqs, 2)
	newEmb := discordReqs[0].payload["embeds"].([]any)[0].(map[string]any)
	errEmb := discordReqs[1].payload["embeds"].([]any)[0].(map[string]any)
	mu.Unlock()

	newFields := fieldMap(newEmb["fields"].([]any))
	assert.Contains(t, newFields["Added Issues (2)"], "T21")
	assert.Contains(t, newFields["Added Issues (2)"], "HS02")

	assert.Equal(t, float64(15680580), errEmb["color"])
	assert.Equal(t, "Import Completed Downloads", errEmb["title"])
	errFields := fieldMap(errEmb["fields"].([]any))
	assert.Equal(t, "import_completed", errFields["Task ID"])
	assert.Contains(t, errFields["Details"], "connection refused")
}

func fieldMap(raw []any) map[string]string {
	out := make(map[string]string, len(raw))
	for _, item := range raw {
		m := item.(map[string]any)
		out[m["name"].(string)] = m["value"].(string)
	}
	return out
}

func TestRichNotificationPackImport(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "pack.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var gotPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotPayload))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at)
		VALUES ('rf-m', 'Mangas — Shōnen', '/datas/medias/Mangas', 'manga', 'bedetheque', ?)`, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, cover_url, monitored, created_at, updated_at)
		VALUES ('ser-op', 'rf-m', 'One Piece', 'One Piece', 'one piece', 'manga', 'bedetheque', 'continuing', 'Glénat', 1997, '', 1, ?, ?)`, now, now)
	require.NoError(t, err)

	issueIDs := []string{"op-104", "op-105", "op-106"}
	nums := []string{"104", "105", "106"}
	for idx, iid := range issueIDs {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
			VALUES (?, 'ser-op', ?, ?, 'volume', ?, '2024-01-01', 1, 'downloaded', ?, ?)`,
			iid, nums[idx], float64(104+idx), "Tome "+nums[idx], now, now)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `
			INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, comicinfo_synced_at, created_at)
			VALUES (?, 'ser-op', ?, ?, 'cbz', 104857600, 1, ?, ?)`,
			"bf-"+iid, iid, "One Piece - T"+nums[idx]+".cbz", now, now)
		require.NoError(t, err)
	}

	svc := notify.NewService(db, srv.Client())
	svc.SetPublicURL("https://guttarr.example.com")
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord", Provider: "discord", URL: srv.URL, CoverStyle: "none", OnImport: true, Enabled: true,
	})
	require.NoError(t, err)

	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:         notify.EventImport,
		SeriesID:     "ser-op",
		IssueIDs:     issueIDs,
		ReleaseTitle: "One.Piece.T104-T106.FR.CBZ",
		Indexer:      "Nyaa (Prowlarr)",
	}))

	require.NotNil(t, gotPayload)
	emb := gotPayload["embeds"].([]any)[0].(map[string]any)
	assert.Equal(t, "One Piece — T104–T106", emb["title"])
	assert.Equal(t, "Pack Imported (3 issues)", emb["author"].(map[string]any)["name"])
	fields := fieldMap(emb["fields"].([]any))
	assert.Equal(t, "Glénat", fields["Publisher"])
	assert.Equal(t, "300.0 MiB", fields["Total Size"])
	assert.Equal(t, "CBZ", fields["Format"])
	assert.Equal(t, "Hardlink · ComicInfo", fields["Import"])
	assert.Contains(t, fields["Files (3)"], "One Piece/One Piece - T104.cbz")
	assert.Contains(t, fields["Files (3)"], "One Piece/One Piece - T106.cbz")
}

func TestCodeRabbitHardeningFixes(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "hardening.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// 1. Mixed destination formats in a pack must NOT misreport the first file's format.
	var lastDiscord map[string]any
	var lastWebhook map[string]any
	var loopbackCoverHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/discord":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&lastDiscord))
			w.WriteHeader(http.StatusNoContent)
		case "/webhook":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&lastWebhook))
			w.WriteHeader(http.StatusOK)
		case "/secret-cover.jpg":
			loopbackCoverHits.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
		}
	}))
	defer srv.Close()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at)
		VALUES ('rf-mix', 'Mixed', '/datas/mixed', 'bd', 'bedetheque', ?)`, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, monitored, created_at, updated_at)
		VALUES ('ser-mix', 'rf-mix', 'Mix', 'Mix Series', 'mix series', 'bd', 'bedetheque', 'continuing', 1, ?, ?)`, now, now)
	require.NoError(t, err)
	for i, fmtStr := range []string{"cbz", "pdf"} {
		iid := "mix-" + string(rune('1'+i))
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, monitored, status, created_at, updated_at)
			VALUES (?, 'ser-mix', ?, ?, 'volume', 'Tome', 1, 'downloaded', ?, ?)`,
			iid, string(rune('1'+i)), float64(i+1), now, now)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `
			INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, created_at)
			VALUES (?, 'ser-mix', ?, ?, ?, 1024, 1, ?)`,
			"bf-"+iid, iid, "file."+fmtStr, fmtStr, now)
		require.NoError(t, err)
	}

	svc := notify.NewService(db, srv.Client())
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord", Provider: "discord", URL: srv.URL + "/discord", CoverStyle: "none",
		OnGrab: true, OnImport: true, Enabled: true,
	})
	require.NoError(t, err)
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Webhook", Provider: "webhook", URL: srv.URL + "/webhook",
		OnGrab: true, OnImport: true, Enabled: true,
	})
	require.NoError(t, err)

	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:     notify.EventImport,
		SeriesID: "ser-mix",
		IssueIDs: []string{"mix-1", "mix-2"},
	}))
	mixFields := fieldMap(lastDiscord["embeds"].([]any)[0].(map[string]any)["fields"].([]any))
	_, hasFormat := mixFields["Format"]
	assert.False(t, hasFormat, "mixed destination pack should omit Format field")

	// 2. Legacy grab message preserves ReleaseTitle when SeriesID/SeriesTitle are absent.
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:           notify.EventGrab,
		ReleaseTitle:   "Unknown.Release.T01.CBZ",
		DownloadClient: "qBittorrent",
	}))
	assert.Equal(t, "Unknown.Release.T01.CBZ sent to qBittorrent.", lastWebhook["message"])

	// 3. UTF-8 safe truncation + Discord 6000-character aggregate embed limit.
	longUTF8 := strings.Repeat("x", 1022) + "éz"
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:           notify.EventImport,
		SeriesTitle:    strings.Repeat("é", 260),
		IssueTitle:     longUTF8,
		Publisher:      strings.Repeat("P", 1024),
		Library:        strings.Repeat("L", 1024),
		Authors:        strings.Repeat("A", 1024),
		Indexer:        strings.Repeat("I", 1024),
		ReleaseTitle:   strings.Repeat("R", 1024),
		FilePath:       strings.Repeat("F", 1024),
		ReleaseDate:    "2026-12-28",
	}))
	emb := lastDiscord["embeds"].([]any)[0].(map[string]any)
	totalRunes := utf8.RuneCountInString(emb["title"].(string)) +
		utf8.RuneCountInString(emb["author"].(map[string]any)["name"].(string)) +
		utf8.RuneCountInString(emb["footer"].(map[string]any)["text"].(string))
	assert.True(t, utf8.ValidString(emb["title"].(string)))
	for _, rawField := range emb["fields"].([]any) {
		fm := rawField.(map[string]any)
		val := fm["value"].(string)
		assert.True(t, utf8.ValidString(val), "field %s must remain valid UTF-8", fm["name"])
		assert.NotContains(t, val, "\uFFFD", "field %s must not contain replacement char", fm["name"])
		totalRunes += utf8.RuneCountInString(fm["name"].(string)) + utf8.RuneCountInString(val)
	}
	assert.LessOrEqual(t, totalRunes, 6000, "Discord aggregate embed text must not exceed 6000 runes")

	// 4. Production default cover HTTP client blocks loopback/private cover fetches (SSRF protection).
	prodSvc := notify.NewService(db, nil)
	_, err = prodSvc.CreateChannel(ctx, notify.Channel{
		Name: "ProdDiscord", Provider: "discord", URL: srv.URL + "/discord", CoverStyle: "thumbnail",
		OnGrab: true, Enabled: true,
	})
	require.NoError(t, err)
	require.NoError(t, prodSvc.DispatchEvent(ctx, notify.Event{
		Type:           notify.EventGrab,
		SeriesTitle:    "SSRF Check",
		CoverURL:       srv.URL + "/secret-cover.jpg",
		DownloadClient: "qBittorrent",
	}))
	assert.Equal(t, int32(0), loopbackCoverHits.Load(), "production cover client must never request loopback hosts")
}

func TestDiscordWebhookURLMaskingAndErrorRedaction(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "mask.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var hitPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	svc := notify.NewService(db, srv.Client())

	rawWebhook := srv.URL + "/api/webhooks/987654321/SuperSecretDiscordWebhookToken_XYZ"
	created, err := svc.CreateChannel(ctx, notify.Channel{
		Name:     "Discord Comics",
		Provider: "discord",
		URL:      rawWebhook,
		OnGrab:   true,
		Enabled:  true,
	})
	require.NoError(t, err)
	assert.NotContains(t, created.URL, "SuperSecretDiscordWebhookToken_XYZ")
	assert.Equal(t, srv.URL+"/api/webhooks/987654321/••••••••", created.URL)
	assert.True(t, created.HasToken)

	// ListChannels also returns the masked URL, never the raw webhook secret.
	listed, err := svc.ListChannels(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, srv.URL+"/api/webhooks/987654321/••••••••", listed[0].URL)
	assert.True(t, listed[0].HasToken)

	// Updating other fields while submitting the masked URL preserves the real underlying webhook URL.
	updated, err := svc.UpdateChannel(ctx, created.ID, notify.Channel{
		Name:       "Discord Comics Renamed",
		Provider:   "discord",
		URL:        listed[0].URL,
		CoverStyle: "large",
		OnGrab:     true,
		Enabled:    true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Discord Comics Renamed", updated.Name)
	assert.Equal(t, srv.URL+"/api/webhooks/987654321/••••••••", updated.URL)

	// Editing the masked URL while leaving the placeholder (e.g. changing host or query) must be rejected.
	_, err = svc.UpdateChannel(ctx, created.ID, notify.Channel{
		Name:     "Discord Comics Tampered",
		Provider: "discord",
		URL:      "https://evil.example.com/api/webhooks/987654321/••••••••",
		OnGrab:   true,
		Enabled:  true,
	})
	require.ErrorIs(t, err, notify.ErrValidation)

	// Creating a new channel with a masked placeholder must also be rejected.
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name:     "Placeholder Create",
		Provider: "webhook",
		URL:      "https://hooks.example.com/notify?token=••••••••",
		Enabled:  true,
	})
	require.ErrorIs(t, err, notify.ErrValidation)

	// TestChannel still dispatches to the real unmasked Discord webhook path!
	require.NoError(t, svc.TestChannel(ctx, created.ID))
	assert.Equal(t, "/api/webhooks/987654321/SuperSecretDiscordWebhookToken_XYZ", hitPath)

	// Close server to provoke a transport *url.Error and verify tokens are redacted in the error string.
	closedURL := srv.URL
	srv.Close()

	gotifyCh, err := svc.CreateChannel(ctx, notify.Channel{
		Name:     "Dead Gotify",
		Provider: "gotify",
		URL:      closedURL,
		Token:    "GOTIFY_RAW_SECRET_999",
		Enabled:  true,
	})
	require.NoError(t, err)

	err = svc.TestChannel(ctx, gotifyCh.ID)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "GOTIFY_RAW_SECRET_999")

	err = svc.TestChannel(ctx, created.ID)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "SuperSecretDiscordWebhookToken_XYZ")
}

func TestNotificationProviderLinks(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "notify_links.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var mu sync.Mutex
	var discordPayload map[string]any
	var gotifyPayload map[string]any
	var webhookPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/discord"):
			discordPayload = body
		case strings.HasPrefix(r.URL.Path, "/gotify"):
			gotifyPayload = body
		case strings.HasPrefix(r.URL.Path, "/webhook"):
			webhookPayload = body
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at)
		VALUES ('rf-bd', 'BDs', '/data/bds', 'bd', 'bedetheque', ?),
		       ('rf-us', 'Comics', '/data/comics', 'comic', 'comicvine', ?),
		       ('rf-jp', 'Mangas', '/data/mangas', 'manga', 'anilist', ?)`, now, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, publisher, primary_metadata_provider, status, monitored, created_at, updated_at)
		VALUES ('ser-bd', 'rf-bd', 'Thorgal', 'thorgal', 'Thorgal', 'bd', 'Le Lombard', 'bedetheque', 'continuing', 1, ?, ?),
		       ('ser-cv', 'rf-us', 'Saga', 'saga', 'Saga', 'comic', 'Image Comics', 'comicvine', 'continuing', 1, ?, ?),
		       ('ser-al', 'rf-jp', 'Berserk', 'berserk', 'Berserk', 'manga', 'Glénat', 'anilist', 'continuing', 1, ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO series_external_ids (series_id, provider, external_id, external_url)
		VALUES ('ser-bd', 'bedetheque', '12', 'https://www.bedetheque.com/serie-12-BD-Thorgal.html'),
		       ('ser-cv', 'comicvine', '49154', 'https://comicvine.gamespot.com/saga/4050-49154/'),
		       ('ser-al', 'bedetheque', '999', 'https://www.bedetheque.com/serie-999-BD-Berserk.html'),
		       ('ser-al', 'anilist', '30002', 'https://anilist.co/manga/30002')`)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-bd-1', 'ser-bd', '1', 1, 'volume', 'La Magicienne trahie', '1980-01-01', 1, 'downloaded', ?, ?),
		       ('iss-cv-1', 'ser-cv', '1', 1, 'issue', 'Chapter One', '2012-03-14', 1, 'downloaded', ?, ?),
		       ('iss-al-1', 'ser-al', '1', 1, 'volume', 'The Black Swordsman', '1990-11-26', 1, 'wanted', ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issue_external_ids (issue_id, provider, external_id, external_url)
		VALUES ('iss-bd-1', 'bedetheque', '1001', 'https://www.bedetheque.com/BD-Thorgal-Tome-1-La-Magicienne-trahie-1001.html'),
		       ('iss-al-1', 'bedetheque', '5555', 'https://www.bedetheque.com/BD-Berserk-Tome-1-5555.html'),
		       ('iss-al-1', 'anilist', '30002-1', 'https://anilist.co/manga/30002/vol-1')`)
	require.NoError(t, err)

	svc := notify.NewService(db, srv.Client())
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord", Provider: "discord", URL: srv.URL + "/discord", CoverStyle: "none",
		OnImport: true, OnGrab: true, OnNewIssue: true, Enabled: true,
	})
	require.NoError(t, err)
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Gotify", Provider: "gotify", URL: srv.URL + "/gotify",
		OnImport: true, OnGrab: true, OnNewIssue: true, Enabled: true,
	})
	require.NoError(t, err)
	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Webhook", Provider: "webhook", URL: srv.URL + "/webhook",
		OnImport: true, OnGrab: true, OnNewIssue: true, Enabled: true,
	})
	require.NoError(t, err)

	// 1. Bedetheque single-issue import: prefers issue-level URL over series-level URL.
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:     notify.EventImport,
		SeriesID: "ser-bd",
		IssueID:  "iss-bd-1",
	}))
	mu.Lock()
	emb := discordPayload["embeds"].([]any)[0].(map[string]any)
	fields := fieldMap(emb["fields"].([]any))
	assert.Equal(t, "[Bedetheque](https://www.bedetheque.com/BD-Thorgal-Tome-1-La-Magicienne-trahie-1001.html)", fields["Provider"])
	assert.Contains(t, gotifyPayload["message"], "[Bedetheque](https://www.bedetheque.com/BD-Thorgal-Tome-1-La-Magicienne-trahie-1001.html)")
	serObj := webhookPayload["series"].(map[string]any)
	issObj := webhookPayload["issue"].(map[string]any)
	assert.Equal(t, "https://www.bedetheque.com/serie-12-BD-Thorgal.html", serObj["external_url"])
	assert.Equal(t, "https://www.bedetheque.com/BD-Thorgal-Tome-1-La-Magicienne-trahie-1001.html", issObj["external_url"])
	mu.Unlock()

	// 2. Comic Vine issue without issue_external_ids: falls back to series-level URL.
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:     notify.EventImport,
		SeriesID: "ser-cv",
		IssueID:  "iss-cv-1",
	}))
	mu.Lock()
	emb = discordPayload["embeds"].([]any)[0].(map[string]any)
	fields = fieldMap(emb["fields"].([]any))
	assert.Equal(t, "[Comic Vine](https://comicvine.gamespot.com/saga/4050-49154/)", fields["Provider"])
	assert.Contains(t, gotifyPayload["message"], "[Comic Vine](https://comicvine.gamespot.com/saga/4050-49154/)")
	serObj = webhookPayload["series"].(map[string]any)
	issObj = webhookPayload["issue"].(map[string]any)
	assert.Equal(t, "https://comicvine.gamespot.com/saga/4050-49154/", serObj["external_url"])
	assert.Nil(t, issObj["external_url"])
	mu.Unlock()

	// 3. Future/other provider (AniList) on Grab: selects primary_metadata_provider over other rows.
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:           notify.EventGrab,
		SeriesID:       "ser-al",
		IssueID:        "iss-al-1",
		DownloadClient: "qBittorrent",
	}))
	mu.Lock()
	emb = discordPayload["embeds"].([]any)[0].(map[string]any)
	fields = fieldMap(emb["fields"].([]any))
	assert.Equal(t, "[AniList](https://anilist.co/manga/30002/vol-1)", fields["Provider"])
	assert.Contains(t, gotifyPayload["message"], "[AniList](https://anilist.co/manga/30002/vol-1)")
	serObj = webhookPayload["series"].(map[string]any)
	issObj = webhookPayload["issue"].(map[string]any)
	assert.Equal(t, "https://anilist.co/manga/30002", serObj["external_url"])
	assert.Equal(t, "https://anilist.co/manga/30002/vol-1", issObj["external_url"])
	mu.Unlock()

	// 4. EventNewIssue: clickable Provider field + clickable per-issue links + Webhook added_issues external_url.
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:     notify.EventNewIssue,
		SeriesID: "ser-bd",
		AddedIssues: []notify.AddedIssueSummary{
			{
				Number:      "42",
				IssueType:   "volume",
				Title:       "Ozurr le Varègue",
				ReleaseDate: "2026-11-01",
				ExternalURL: "https://www.bedetheque.com/BD-Thorgal-Tome-42-99999.html",
			},
		},
	}))
	mu.Lock()
	emb = discordPayload["embeds"].([]any)[0].(map[string]any)
	fields = fieldMap(emb["fields"].([]any))
	assert.Equal(t, "[Bedetheque](https://www.bedetheque.com/serie-12-BD-Thorgal.html)", fields["Provider"])
	assert.Contains(t, fields["Added Issues (1)"], "[Ozurr le Varègue](https://www.bedetheque.com/BD-Thorgal-Tome-42-99999.html)")
	assert.Contains(t, gotifyPayload["message"], "[Bedetheque](https://www.bedetheque.com/serie-12-BD-Thorgal.html)")
	assert.Contains(t, gotifyPayload["message"], "[Ozurr le Varègue](https://www.bedetheque.com/BD-Thorgal-Tome-42-99999.html)")
	addedArr := webhookPayload["added_issues"].([]any)
	require.Len(t, addedArr, 1)
	assert.Equal(t, "https://www.bedetheque.com/BD-Thorgal-Tome-42-99999.html", addedArr[0].(map[string]any)["external_url"])
	mu.Unlock()

	// 5. Missing primary-provider issue URL must NOT pick another provider's issue URL; falls back to primary series URL.
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-al-2', 'ser-al', '2', 2, 'volume', 'Volume 2', '1991-02-26', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issue_external_ids (issue_id, provider, external_id, external_url)
		VALUES ('iss-al-2', 'bedetheque', '5556', 'https://www.bedetheque.com/BD-Berserk-Tome-2-5556.html')`)
	require.NoError(t, err)

	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:     notify.EventImport,
		SeriesID: "ser-al",
		IssueID:  "iss-al-2",
	}))
	mu.Lock()
	emb = discordPayload["embeds"].([]any)[0].(map[string]any)
	fields = fieldMap(emb["fields"].([]any))
	assert.Equal(t, "[AniList](https://anilist.co/manga/30002)", fields["Provider"])
	issObj = webhookPayload["issue"].(map[string]any)
	assert.Nil(t, issObj["external_url"])
	mu.Unlock()

	// 6. Bracket escaping in issue titles + 1024-char Discord field budget without truncating links.
	manyIssues := make([]notify.AddedIssueSummary, 0, 12)
	for i := 1; i <= 12; i++ {
		manyIssues = append(manyIssues, notify.AddedIssueSummary{
			Number:      strconv.Itoa(i),
			IssueType:   "volume",
			Title:       fmt.Sprintf("Album [Édition %d] \\ Special", i),
			ReleaseDate: "2026-11-01",
			ExternalURL: fmt.Sprintf("https://www.bedetheque.com/BD-Thorgal-Tome-%d-Very-Long-Slug-For-Budget-Check-%05d.html", i, i),
		})
	}
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:        notify.EventNewIssue,
		SeriesID:    "ser-bd",
		AddedIssues: manyIssues,
	}))
	mu.Lock()
	emb = discordPayload["embeds"].([]any)[0].(map[string]any)
	fields = fieldMap(emb["fields"].([]any))
	addedField := fields["Added Issues (12)"]
	assert.LessOrEqual(t, len([]rune(addedField)), 1024)
	assert.Contains(t, addedField, `[Album \[Édition 1\] \\ Special](https://www.bedetheque.com/BD-Thorgal-Tome-1-Very-Long-Slug-For-Budget-Check-00001.html)`)
	assert.Contains(t, addedField, "• *… +")
	// Every rendered link must end cleanly with a closing parenthesis (no truncated URL).
	for _, line := range strings.Split(addedField, "\n") {
		if strings.Contains(line, "](https://") {
			assert.Contains(t, line, ".html)")
		}
	}
	assert.Contains(t, gotifyPayload["message"], `[Album \[Édition 1\] \\ Special](https://www.bedetheque.com/BD-Thorgal-Tome-1-Very-Long-Slug-For-Budget-Check-00001.html)`)
	mu.Unlock()

	// 7. Parentheses and spaces in external URLs are percent-encoded in Markdown destinations.
	require.NoError(t, svc.DispatchEvent(ctx, notify.Event{
		Type:             notify.EventImport,
		SeriesTitle:      "Thorgal",
		Provider:         "bedetheque",
		IssueLabel:       "T01",
		IssueExternalURL: "https://www.bedetheque.com/BD-Thorgal-(Intégrale) 1.html",
	}))
	mu.Lock()
	emb = discordPayload["embeds"].([]any)[0].(map[string]any)
	fields = fieldMap(emb["fields"].([]any))
	assert.Equal(t, "[Bedetheque](https://www.bedetheque.com/BD-Thorgal-%28Intégrale%29%201.html)", fields["Provider"])
	assert.Contains(t, gotifyPayload["message"], "[Bedetheque](https://www.bedetheque.com/BD-Thorgal-%28Intégrale%29%201.html)")
	mu.Unlock()
}
