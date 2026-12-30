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
docker pull ghcr.io/guttarr/guttarr:latest

# Latest development build from main
docker pull ghcr.io/guttarr/guttarr:edge
```

Available tags:
- `latest`, `X.Y.Z`, `X.Y` (and `X` from `1.0.0` onward): versioned SemVer releases.
- `edge`, `sha-<short>`: rolling builds published on every merge to `main`.

### Docker Compose

```yaml
services:
  guttarr:
    image: ghcr.io/guttarr/guttarr:latest
    container_name: guttarr
    restart: unless-stopped
    ports:
      - "8787:8787"
    environment:
      - PUID=1000
      - PGID=1000
      - UMASK=0022
      - TZ=Etc/UTC
      - GUTTARR_PUBLIC_URL=https://guttarr.example.com
      - GUTTARR_BROWSE_ROOTS=/data
    volumes:
      - ./config:/config
      - /path/to/media:/data
```

### Runtime User & Permissions (`PUID`/`PGID` vs `user: UID:GID`)

Guttarr supports two non-root container execution modes so you can choose between `*Arr`-ecosystem convenience and strict PID-1 non-root isolation:

| Mode | Configuration | Trade-off & Best For |
| --- | --- | --- |
| **`PUID` / `PGID` (default)** | Set `PUID`, `PGID` (default `1000`/`1000`), and optional `UMASK` (default `0022`) | Starts briefly as root in the entrypoint to sync the `guttarr` UID/GID, ensure ownership of `$GUTTARR_DATA_DIR` (`/config`) only (never crossing filesystems, following symlinks, or touching media mounts), and immediately drops privileges via `exec su-exec`. Ideal for Unraid, Synology, TrueNAS, Portainer, Docker Compose, and seamless migration of root-owned `/config` volumes. Refuses `0` (`root`). |
| **Strict non-root (`user: UID:GID`)** | Pass `--user 1000:1000` / Compose `user: "1000:1000"` / Kubernetes `runAsNonRoot: true` **with** numeric `runAsUser: 1000` & `runAsGroup: 1000` | Container never runs as root, not even at PID 1. The entrypoint skips all user/group and `chown` operations (compatible with `--read-only` / `readOnlyRootFilesystem: true`), applies optional `UMASK`, and directly `exec`s `guttarr`. Preferred for Kubernetes and rootless/hardened deployments; `/config` must already be owned by that `UID:GID`. |

> **Kubernetes migration note:** Because the image now starts as root in the entrypoint to support `PUID`/`PGID`, manifests setting `securityContext.runAsNonRoot: true` **must** also specify explicit numeric `runAsUser: 1000` and `runAsGroup: 1000` (otherwise kubelet will reject the pod before the entrypoint starts).

If you use strict non-root (`user: UID:GID`) with an existing root-owned `/config` volume, update ownership once before starting the container:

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
| `PUID` | `1000` | *(Docker only)* Numeric runtime user ID for the entrypoint privilege drop (`> 0`). Ignored when started with `--user` / `user:`. |
| `PGID` | `1000` | *(Docker only)* Numeric runtime group ID for the entrypoint privilege drop (`> 0`). Ignored when started with `--user` / `user:`. |
| `UMASK` | `0022` | *(Docker only)* 3- or 4-digit octal file creation mask (e.g. `002`, `0022`, `0027`). Applied in both `PUID`/`PGID` and `--user` modes. |
| `GUTTARR_ADDR` | `:8787` | HTTP listen address. |
| `GUTTARR_DATA_DIR` | `./data` (`/config` in Docker) | Directory for the SQLite database (`guttarr.db`) and persistent state. |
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
