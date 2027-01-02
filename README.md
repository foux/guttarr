<p align="center">
  <img src="web/public/icon-512.png" alt="Guttarr" width="96" height="96" />
</p>

<h1 align="center">Guttarr</h1>

<p align="center">
  A modern <code>*Arr</code> manager for <strong>Franco-Belgian BDs, Comics, and Mangas</strong>, built with Go and React.
</p>

<p align="center">
  <a href="https://github.com/guttarr/guttarr/actions/workflows/ci.yml">
    <img src="https://github.com/guttarr/guttarr/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI" />
  </a>
  <a href="https://github.com/guttarr/guttarr/releases">
    <img src="https://img.shields.io/github/v/release/guttarr/guttarr?sort=semver" alt="Latest Release" />
  </a>
  <a href="https://github.com/guttarr/guttarr/pkgs/container/guttarr">
    <img src="https://img.shields.io/badge/dynamic/regex?url=https%3A%2F%2Fgithub.com%2Fguttarr%2Fguttarr%2Fpkgs%2Fcontainer%2Fguttarr&amp;search=Total%20downloads%3C%2Fspan%3E%5Cs*%3Ch3%5B%5E%3E%5D*%3E(%5B%5E%3C%5D%2B)%3C%2Fh3%3E&amp;replace=%241&amp;label=docker%20pulls&amp;logo=docker&amp;color=blue" alt="Docker Pulls" />
  </a>
  <a href="LICENSE">
    <img src="https://img.shields.io/badge/license-GPL--3.0-blue" alt="License: GPL-3.0" />
  </a>
  <a href="#supporting-guttarr">
    <img src="https://img.shields.io/badge/Sponsor-Guttarr-EA4AAA?logo=githubsponsors&amp;logoColor=white" alt="Sponsor Guttarr" />
  </a>
</p>

<p align="center">
  <img src="docs/screenshots/library.png" alt="Guttarr Library View" width="100%" />
</p>

## Highlights

- **Multi-Provider Metadata Architecture**: Native support for **Bedetheque**, **Comic Vine**, **Metron**, and **MangaDex** — each individually toggleable, rate-limited, and configurable with default `ComicInfo.xml` languages and a built-in cover proxy.
- **Native BD / Comics / Manga Model**: Root folders (libraries) with per-library defaults, series with custom titles and search aliases, dedicated **One-Shot** support, separation of regular volumes/issues from **Specials (`HS`)** and **Omnibuses (`Intégrales`)**, existing library import, bulk actions, and `.cbl` reading lists.
- **Indexers & Interactive Search**: Direct **Prowlarr** sync plus standalone Torznab/Newznab indexers, optional **GetComics** direct download source (with RSS feed support), and **eMule / aMule** (`amuleapi` v1) eD2k/Kad search with opt-in Auto-Search — paired with parallel smart multi-query release search, exact/pack matching, language-aware ranking, colored seeder/source health, release age, indexer flags, filtering, and sorting.
- **Download Clients & Live Queue**: Native **qBittorrent** (VPN-safe `.torrent` fetching & post-import category tagging), **SABnzbd**, **NZBGet** (with optional post-import NZB cleanup), **aMule** (`amuleapi` v1 with hardlink-safe post-import `clear_completed` / `delete` / `keep`), and a **Built-in Direct Downloader** (for GetComics with Pixeldrain fallback, multi-part posts, auto-retries, and configurable speed limit) — with real-time queue monitoring via SSE, live importing status, automatic import, and an interactive manual import modal.
- **Automation, Wanted & Calendar**: Scheduled RSS sync with pack policies and minimum seeder thresholds, automatic missing-issue search with pack fallback, per-series/library monitoring rules, dedicated **Wanted** tracker, and a monthly/agenda **Release Calendar**.
- **Hardlink-Safe File Management & Tagging**: Configurable folder/file naming templates, atomic hardlink-safe operations (never mutates seeded files in place), automatic `CBR`/`RAR`/`PDF` → `CBZ` conversion (with parallel PDF rendering), configurable **Recycle Bin**, and `ComicInfo.xml` v2 preview and embedding.
- **Rich Notifications**: **Discord** (with embedded covers and metadata provider links), **Gotify**, and generic **Webhook** alerts for grabs, imports, new issues, and errors.
- **Security & Authentication**: Local auth (Argon2id + `HttpOnly` sessions), native **OIDC** (PKCE S256, Discovery, required group gating, env bootstrap), `X-Api-Key` API access, and AES-256-GCM encryption at rest for stored third-party secrets.
- **Single Binary & Lightweight Docker Image**: Pure Go backend with embedded responsive React UI and SQLite (WAL mode), published for `linux/amd64` and `linux/arm64`.

## Metadata Providers

| Provider | Best For | Authentication | Notes |
| --- | --- | --- | --- |
| **Bedetheque** (`bedetheque`) | Franco-Belgian BDs | None | Built-in scraper with soft-404 detection, normalized author names, and default `fr` language. |
| **Comic Vine** (`comicvine`) | US & International Comics | API Key | Rich volume/issue metadata, credits, arcs, and covers. |
| **Metron** (`metron`) | US & International Comics | Username & Password | Native `metron.cloud` API integration with structured comic metadata. |
| **MangaDex** (`mangadex`) | Mangas | None | Volume metadata and authenticated server-side cover proxy (transparently bypasses hotlink blocks). |

## Indexers & Download Clients

| Component | Role | Protocol / API | Highlights |
| --- | --- | --- | --- |
| **Prowlarr** | Indexer manager | REST + Torznab/Newznab | One-click indexer sync, categories, and unified search/RSS. |
| **Torznab / Newznab** | Standalone indexers | XML API | Direct manual indexer configuration without Prowlarr. |
| **GetComics** | Indexer + DDL source | HTTP + RSS | Optional US comics source with Pixeldrain fallback, multi-part posts, and `EN` default language matching. |
| **eMule (aMule)** | Indexer | `amuleapi` v1 (eD2k / Kad) | Reuses configured aMule client (no duplicate credentials), extension & min-complete-sources filters, opt-in Auto-Search Wanted (disabled by default, no RSS). |
| **qBittorrent** | Download client | WebUI API v2 (`torrent`) | Fetches `.torrent` files inside Guttarr for VPN-isolated containers and supports `post_import_category` tagging. |
| **SABnzbd** | Download client | HTTP API (`usenet`) | Queue monitoring and optional post-import NZB history & folder cleanup. |
| **NZBGet** | Download client | JSON-RPC (`usenet`) | Queue monitoring and optional post-import NZB history & folder cleanup. |
| **aMule** | Download client | `amuleapi` v1 (`ed2k`) | Single-password JWT auth, automatic category creation, live queue, and post-import `clear_completed` (default, keeps file shared in Incoming), `delete`, or `keep`. |
| **Built-in Direct Downloader** | Download client | HTTP(S) (`ddl`) | Persistent SQLite queue for GetComics with auto-retries, safe `.zip` pack extraction, and live configurable speed limit. |

## Screenshots

<table>
  <tr>
    <td width="50%">
      <strong>Series Detail</strong><br />
      Volumes/issues separated from Specials (<code>HS</code>) &amp; Omnibuses (<code>Intégrales</code>), search aliases, monitoring rules, and <code>ComicInfo.xml</code> inspection.<br /><br />
      <img src="docs/screenshots/series-detail.png" alt="Series Detail View" width="100%" />
    </td>
    <td width="50%">
      <strong>Interactive Release Search</strong><br />
      Parallel multi-query search across Prowlarr, Torznab/Newznab, GetComics &amp; eMule with colored peers/sources, age, format/language badges, packs, and one-click grab.<br /><br />
      <img src="docs/screenshots/release-search.png" alt="Interactive Release Search Modal" width="100%" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>Activity &amp; Queue</strong><br />
      Live download queue (qBittorrent / SABnzbd / NZBGet / aMule / Direct Downloader), real-time importing status, manual import, and background jobs.<br /><br />
      <img src="docs/screenshots/activity-queue.png" alt="Activity and Queue View" width="100%" />
    </td>
    <td width="50%">
      <strong>Release Calendar</strong><br />
      Monthly &amp; agenda views tracking downloaded, downloading, wanted, and upcoming releases.<br /><br />
      <img src="docs/screenshots/calendar.png" alt="Release Calendar View" width="100%" />
    </td>
  </tr>
  <tr>
    <td width="50%">
      <strong>Settings — Metadata Providers</strong><br />
      Consolidated tabbed settings to enable, rate-limit, test, and configure Bedetheque, Comic Vine, Metron, and MangaDex.<br /><br />
      <img src="docs/screenshots/providers.png" alt="Settings — Metadata Providers" width="100%" />
    </td>
    <td width="50%">
      <strong>Settings — Downloads &amp; Indexers</strong><br />
      Configure Prowlarr, GetComics, eMule (aMule), manual indexers, download clients (qBittorrent, SABnzbd, NZBGet, aMule), and remote path mappings.<br /><br />
      <img src="docs/screenshots/settings-downloads.png" alt="Settings — Downloads and Indexers" width="100%" />
    </td>
  </tr>
</table>

> *All screenshots are generated deterministically from fictional demo data and royalty-free local SVG artwork — see [Regenerating Screenshots](#regenerating-screenshots).*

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

> **Kubernetes migration note:** Because the image starts as root in the entrypoint to support `PUID`/`PGID`, manifests setting `securityContext.runAsNonRoot: true` **must** also specify explicit numeric `runAsUser: 1000` and `runAsGroup: 1000` (otherwise kubelet will reject the pod before the entrypoint starts).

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

### OIDC Bootstrap (Optional)

OIDC can be configured in the UI under **Settings → Security** or bootstrapped on first start via environment variables (used only when no OIDC issuer is saved in SQLite yet; requires `GUTTARR_PUBLIC_URL`):

| Variable | Default | Description |
| --- | --- | --- |
| `GUTTARR_OIDC_ISSUER_URL` | *(empty)* | OpenID Connect issuer URL (Discovery `.well-known/openid-configuration`). |
| `GUTTARR_OIDC_CLIENT_ID` | *(empty)* | OIDC client ID. |
| `GUTTARR_OIDC_CLIENT_SECRET` | *(empty)* | Optional OIDC client secret (confidential clients; PKCE S256 is always enabled). |
| `GUTTARR_OIDC_DISPLAY_NAME` | `Authentik` | Label shown on the SSO login button. |
| `GUTTARR_OIDC_ADMIN_GROUP` | *(empty)* | Optional OIDC `groups` claim required to sign in. Guttarr uses a single-role admin model (every signed-in user is an administrator); when empty, no group check applies. |
| `GUTTARR_OIDC_AUTO_REGISTER` | `false` | Set to `true` (`1`/`yes`) to automatically create an administrator account for each new OIDC user on first sign-in (bypassing initial local admin setup). Set `GUTTARR_OIDC_ADMIN_GROUP` to restrict who can sign in and register. |

> **Upgrade note (TLS-terminating reverse proxy):** CSRF protection validates the browser `Origin` header against the expected scheme and host. If Guttarr runs over HTTP behind an HTTPS reverse proxy with both `GUTTARR_PUBLIC_URL` and `GUTTARR_TRUSTED_PROXIES` unset, mutating browser requests (including setup and login) will fail with `403` (`origin mismatch`). Set `GUTTARR_PUBLIC_URL` (and/or `GUTTARR_TRUSTED_PROXIES` for your proxy network) before upgrading.

## Development

### Prerequisites

- Go 1.27+
- Node.js 24+ and `pnpm`

### Running Tests

```bash
# Backend tests & vet
go test -race ./... && go vet ./...

# Frontend typecheck & tests
pnpm --dir web typecheck && pnpm --dir web test
```

### Running Locally

```bash
# Build frontend
pnpm --dir web install && pnpm --dir web build

# Run server
go run ./cmd/guttarr
```

### Regenerating Screenshots

README screenshots live in `docs/screenshots/` and are generated automatically using Playwright against the built React UI with typed fictional fixtures ([web/scripts/screenshots/fixtures.ts](web/scripts/screenshots/fixtures.ts)) and local royalty-free SVG cover art ([web/scripts/screenshots/covers.ts](web/scripts/screenshots/covers.ts)) — no running backend, external services, or personal library data required.

```bash
# One-time Chromium download for Playwright (if not already installed)
pnpm --dir web exec playwright install chromium

# Build web/dist and regenerate all screenshots in docs/screenshots/
pnpm --dir web screenshots
```

## Supporting Guttarr

Guttarr is free and open source, with no ads and no tracking. If you find it useful and would like to help cover its
running costs (development tools and test infrastructure), you can support the project through
[GitHub Sponsors](https://github.com/sponsors/foux) or [Liberapay](https://liberapay.com/foux).

## License

Copyright © 2026 Guttarr Contributors.

This project is licensed under the **GNU General Public License v3.0** — see the [LICENSE](LICENSE) file for details.
