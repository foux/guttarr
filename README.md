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

### Upgrading Existing Volumes to Non-Root (UID 1000)

The container now runs as non-root `USER 1000:1000` by default. If upgrading from an older root-owned `/config` volume, update ownership once before starting the new container:

```bash
# Host bind mount
chown -R 1000:1000 /path/to/guttarr/config

# Named Docker volume
docker run --rm --user 0:0 -v guttarr_config:/config alpine:3.25 chown -R 1000:1000 /config
```

## Configuration

Guttarr is configured via environment variables:

| Variable | Default | Description |
| --- | --- | --- |
| `GUTTARR_ADDR` | `:8787` | HTTP listen address. |
| `GUTTARR_DATA_DIR` | `./data` | Directory for the SQLite database (`guttarr.db`) and persistent state. |
| `GUTTARR_LOG_LEVEL` | `info` | Log level (`debug`, `info`, `warn`, `error`). |
| `GUTTARR_PUBLIC_URL` | *(empty)* | External base URL (e.g. `https://guttarr.example.com`). **Required for OIDC** and recommended behind a TLS-terminating reverse proxy so CSRF `Origin` validation matches the external scheme. |
| `GUTTARR_TRUSTED_PROXIES` | *(empty)* | Comma-separated proxy IPs/CIDRs allowed to supply `X-Forwarded-For`, `X-Real-IP`, and `X-Forwarded-Proto`. |
| `GUTTARR_BROWSE_ROOTS` | *(empty)* | Comma-separated absolute paths restricting filesystem browsing, root folders, mappings, and imports. `GUTTARR_DATA_DIR` is always denied. |
| `GUTTARR_SECRET_KEY` | *(auto)* | Optional 32-byte AES-256-GCM key (hex or base64) encrypting stored third-party secrets in SQLite. When unset, Guttarr auto-generates `${GUTTARR_DATA_DIR}/master.key` (`0600`). **Back up this key together with `guttarr.db`.** |
| `GUTTARR_SECRET_KEY_FILE` | *(empty)* | Path to a file containing the 32-byte AES-256-GCM key (e.g. Docker secret). Used when `GUTTARR_SECRET_KEY` is unset. |
| `GUTTARR_SECRET_KEY_PREVIOUS` | *(empty)* | Previous 32-byte key used during zero-downtime key rotation; startup transparently re-encrypts stored secrets under the new primary key. |

> **Upgrade note (TLS-terminating reverse proxy):** CSRF protection validates the browser `Origin` header against the expected scheme and host. If Guttarr runs over HTTP behind an HTTPS reverse proxy with both `GUTTARR_PUBLIC_URL` and `GUTTARR_TRUSTED_PROXIES` unset, mutating browser requests (including setup and login) will fail with `403` (`origin mismatch`). Set `GUTTARR_PUBLIC_URL` (and/or `GUTTARR_TRUSTED_PROXIES` for your proxy network) before upgrading.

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
