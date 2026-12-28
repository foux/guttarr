<p align="center">
  <img src="web/public/icon-512.png" alt="Guttarr" width="96" height="96" />
</p>

<h1 align="center">Guttarr</h1>

<p align="center">
  A modern <code>*Arr</code> manager for <strong>Franco-Belgian BDs, Comics, and Mangas</strong>, built with Go and React.
</p>

## Highlights

- **Pluggable Metadata Providers**: Bedetheque, Comic Vine, and extensible multi-provider architecture.
- **Native BD / Comics / Manga Model**: Root folders (libraries), series, volumes/issues/specials/omnibuses, and reading lists (`.cbl`).
- **Indexers & Download Clients**: Prowlarr (Torznab/Newznab), qBittorrent, SABnzbd, NZBGet.
- **Smart File Management**: Configurable naming templates, safe hardlinks, automatic format conversion (`CBR`/`PDF` → `CBZ`), and `ComicInfo.xml` tagging.
- **Authentication & OIDC**: Built-in local auth (Argon2id), OIDC (PKCE + Discovery), and API keys.
- **Single Binary & Lightweight Docker Image**: Pure Go backend with embedded React UI and SQLite (WAL mode).

## Docker Image

Multi-architecture images (`linux/amd64`, `linux/arm64`) are published to GitHub Container Registry:

```bash
# Latest stable release
docker pull ghcr.io/foux/guttarr:latest

# Latest development build from main
docker pull ghcr.io/foux/guttarr:edge
```

Available tags:
- `latest`, `X.Y.Z`, `X.Y` (and `X` from `1.0.0` onward): versioned SemVer releases.
- `edge`, `sha-<short>`: rolling builds published on every merge to `main`.

## Development

### Prerequisites

- Go 1.27+
- Node.js 24+ and `pnpm`

### Running Tests

```bash
# Backend tests
go test -race ./...

# Frontend tests
pnpm --dir web test
```

### Running Locally

```bash
# Build frontend
pnpm --dir web install && pnpm --dir web build

# Run server
go run ./cmd/guttarr
```
