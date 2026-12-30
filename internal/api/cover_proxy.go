package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

const (
	defaultMangaDexCoverBase = "https://uploads.mangadex.org"
	maxCoverProxyBytes       = 10 << 20 // 10 MiB
	coverProxyUserAgent      = "Guttarr/0.2 (+https://github.com/guttarr/guttarr)"
)

var (
	mangaDexUUIDRe      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	mangaDexCoverFileRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+\.(?:jpg|jpeg|png|webp|gif)(?:\.(?:256|512)\.jpg)?$`)

	// mangaDexCoverBaseURL can be overridden in unit tests to point at an httptest.Server.
	mangaDexCoverBaseURL = defaultMangaDexCoverBase
)

func (s *Server) handleMangaDexCoverProxy(w http.ResponseWriter, r *http.Request) {
	if _, err := requireAuth(r.Context()); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	mangaID := strings.TrimSpace(chi.URLParam(r, "mangaID"))
	fileName := strings.TrimSpace(chi.URLParam(r, "fileName"))
	if !mangaDexUUIDRe.MatchString(mangaID) || !mangaDexCoverFileRe.MatchString(fileName) {
		http.Error(w, "invalid cover parameters", http.StatusBadRequest)
		return
	}

	target := fmt.Sprintf("%s/covers/%s/%s", strings.TrimRight(mangaDexCoverBaseURL, "/"), mangaID, fileName)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		http.Error(w, "failed to build upstream request", http.StatusInternalServerError)
		return
	}
	req.Header.Set("User-Agent", coverProxyUserAgent)
	req.Header.Set("Accept", "image/*")

	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return errors.New("redirects not allowed for cover proxy")
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "failed to fetch cover", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		http.Error(w, "cover not found", http.StatusNotFound)
		return
	}
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "upstream cover error", http.StatusBadGateway)
		return
	}

	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if idx := strings.Index(ct, ";"); idx != -1 {
		ct = strings.TrimSpace(ct[:idx])
	}
	if !strings.HasPrefix(ct, "image/") {
		http.Error(w, "upstream response is not an image", http.StatusBadGateway)
		return
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverProxyBytes+1))
	if err != nil {
		http.Error(w, "failed to read cover", http.StatusBadGateway)
		return
	}
	if int64(len(data)) > maxCoverProxyBytes {
		http.Error(w, "cover exceeds size limit", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
