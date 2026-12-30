# Guttarr — Agent & Contributor Guidelines

Guttarr is a modern `*Arr` application for **Franco-Belgian BDs, Comics, and Mangas** built from scratch in **Go + React**, designed to replace Mylar3 with extensible metadata providers (Bedetheque, Comic Vine, …), Prowlarr/Torznab/Newznab indexers, qBittorrent/SABnzbd/NZBGet downloaders, hardlink-safe file management, CBR/PDF → CBZ conversion, and `ComicInfo.xml` / `.cbl` support.

## 1. Language, Git Workflow & Repository Hygiene
- **100% English** in the codebase: all identifiers, comments, SQL migrations, API schemas, UI copy, commit messages, and public documentation must be in English.
- **Public repository**: never commit secrets, personal hostnames, local credentials, private specifications, or working mockups to this repository.
- **Issue → Branch → Pull Request workflow (NEVER push directly to `main`)**:
  - `main` is protected by a GitHub Ruleset requiring Pull Requests and green CI checks (`Backend (Go)`, `Frontend (React)`, `Docker Build`).
  - Every task must start from (or link to) a **GitHub Issue**.
  - Always create a dedicated branch from an up-to-date `main` using `<type>/<issue-id>-<short-slug>` (e.g., `feat/12-cbl-import`, `fix/18-sqlite-lock`, `chore/5-ci-release`).
  - Open a Pull Request targeting `main` with a Conventional Commit title, referencing the issue (`Closes #<id>`), and wait for CI checks to pass before squash-merging (branches are auto-deleted on merge).
- **Commits & Versioning (SemVer + Release Please)**:
  - Use [Conventional Commits](https://www.conventionalcommits.org/) (`feat(scope): ...`, `fix(scope): ...`, `refactor(scope): ...`, `docs: ...`, `test(scope): ...`, `chore(scope): ...`). PR titles become the squash commit message on `main` and drive `CHANGELOG.md` and SemVer bumps via Release Please (`v0.x.y` pre-1.0, then `v1.0.0+`).
  - Merging to `main` publishes `ghcr.io/guttarr/guttarr:edge` and `:sha-<short>` (`linux/amd64`, `linux/arm64`). Merging a Release Please PR creates tag `vX.Y.Z`, a GitHub Release, and publishes `:X.Y.Z`, `:X.Y`, (`:X` for `>=1.0.0`), and `:latest`.

## 2. Tech Stack & Dependencies
- **Backend**: Go (`1.27+`), `chi` router, `huma/v2` (OpenAPI 3.1), `modernc.org/sqlite` (WAL mode), `goose/v3` embedded migrations, `coreos/go-oidc/v3`, `rardecode/v2`, `testify`.
- **Frontend**: React `19`, TypeScript, Vite, Tailwind CSS v4, `pnpm`, Vitest + Testing Library, embedded into the Go binary via `embed.FS` (`web/dist`).
- **Latest stable versions**: always use the latest stable releases of libraries (Renovate is configured in `renovate.json`).

## 3. Strict TDD & Verification Workflow
Every feature and bug fix must follow **Red → Green → Refactor**:
1. Write or update unit/integration tests first (use `httptest.Server` and local fixtures — never depend on live external services in tests).
2. Implement the minimal clean change.
3. Run the full verification suite before committing:
   ```bash
   go test -race ./... && go vet ./... && pnpm --dir web typecheck && pnpm --dir web test
   ```
4. Ensure GitHub Actions CI (`.github/workflows/ci.yml`: Backend, Frontend, Docker Build) stays green.

## 4. Critical Engineering Invariants
- **SQLite `MaxOpenConns(1)` deadlock prevention**:
  - `internal/database` opens SQLite in WAL mode with `SetMaxOpenConns(1)`.
  - **NEVER** execute a nested `QueryContext` / `QueryRowContext` / `ExecContext` (or perform network I/O) while an outer `*sql.Rows` is still open. Always scan into a slice and call `rows.Close()` explicitly before issuing subsequent queries.
- **Hardlink safety (never mutate seeded files in-place)**:
  - Any operation that modifies a CBZ (e.g., `EmbedComicInfoInCBZ`) or converts a file (`ConvertToCBZ`) MUST write to a temporary file in the destination directory and atomically swap via `os.Rename`, creating a new inode so hardlinked torrent seeds are never corrupted.
- **Archive conversion**:
  - `.cbr` / `.rar` extraction uses pure-Go `github.com/nwaples/rardecode/v2` (RAR1–RAR5) with `7z` fallback for misnamed ZIP/7z archives (Alpine's `7zip` package has no proprietary RAR decoder).
  - `.pdf` conversion uses `pdftoppm` (`poppler-utils`).
- **Download clients behind VPN**:
  - For qBittorrent, fetch HTTP(S) `.torrent` URLs inside Guttarr (following redirects or intercepting `magnet:` redirects) and upload raw `.torrent` bytes via `multipart/form-data` so VPN-isolated download containers don't need direct access to Prowlarr.
- **Library & Metadata architecture**:
  - `root_folders` define libraries with default metadata provider and naming settings; each `series` belongs to a `root_folder_id` with a `folder_name` and a `primary_metadata_provider`.
  - Keep metadata providers modular behind the `MetadataProvider` interface (`internal/metadata`). Never bypass anti-bot/Cloudflare challenges.
  - Separate regular volumes/issues from Specials (`HS`) and Omnibuses (`Intégrales`) in the UI, and count progress only against monitored or downloaded issues.
- **Authentication & Security**:
  - Support local auth (Argon2id + `HttpOnly` sessions), native OIDC (PKCE S256 + discovery + admin group mapping + `GUTTARR_OIDC_*` bootstrap), and `X-Api-Key`.
  - Never return raw secrets (passwords, API keys, tokens, OIDC client secrets) in list/get API responses; expose `has_secret` / `has_api_key` / `has_token` booleans instead.

## 5. UI & Validation Standards
- **Responsive UI**: every view and navigation control must work cleanly on both desktop and mobile portrait viewports.
- **UI Mockups**: for any new UI feature or significant layout change, validate an interactive HTML mockup with the maintainer before implementing the React components.
- **Smoke Tests**: after deploying a feature/phase, provide an interactive smoke-test checklist with clickable checkboxes to validate end-to-end behavior.
