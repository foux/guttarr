# Changelog

## [0.9.0](https://github.com/guttarr/guttarr/compare/v0.8.0...v0.9.0) (2027-01-02)


### Features

* **library:** display and manage unmatched files in series directories ([#144](https://github.com/guttarr/guttarr/issues/144)) ([5e35225](https://github.com/guttarr/guttarr/commit/5e3522570b7dbdd91bc1521f0a35fbe58f3007da))


### Bug Fixes

* **indexer:** ignore scan revision tags and strip unbracketed leading prefixes ([#141](https://github.com/guttarr/guttarr/issues/141)) ([9382a41](https://github.com/guttarr/guttarr/commit/9382a4120e6b495b23997cea8348cda35e3399de))

## [0.8.0](https://github.com/guttarr/guttarr/compare/v0.7.2...v0.8.0) (2027-01-02)


### Features

* **amule:** add eMule / aMule downloader and indexer support ([#136](https://github.com/guttarr/guttarr/issues/136)) ([b579521](https://github.com/guttarr/guttarr/commit/b5795213add33ffbfa88d1fce84bddb1afc210e3))


### Bug Fixes

* **import:** prevent sibling issue grabs from being marked imported on title overlap ([#133](https://github.com/guttarr/guttarr/issues/133)) ([8e1b455](https://github.com/guttarr/guttarr/commit/8e1b45593d3ca0f32c9ba5a9a673973af0e9f450))

## [0.7.2](https://github.com/guttarr/guttarr/compare/v0.7.1...v0.7.2) (2027-01-01)


### Bug Fixes

* **files:** preserve recycle bin path when disabling recycle bin ([#130](https://github.com/guttarr/guttarr/issues/130)) ([12eeb2f](https://github.com/guttarr/guttarr/commit/12eeb2f851797c7ca06ba48c6cb906ffad4562d1))

## [0.7.1](https://github.com/guttarr/guttarr/compare/v0.7.0...v0.7.1) (2027-01-01)


### Bug Fixes

* **deps:** update module github.com/nwaples/rardecode/v2 to v2.4.8 ([#125](https://github.com/guttarr/guttarr/issues/125)) ([c10f1df](https://github.com/guttarr/guttarr/commit/c10f1df4715930dd256cc1e2871824262a8d70b1))

## [0.7.0](https://github.com/guttarr/guttarr/compare/v0.6.0...v0.7.0) (2026-12-31)


### Features

* **automation:** add Auto-Search pack fallback, automatic direct retries, and Recycle Bin ([#119](https://github.com/guttarr/guttarr/issues/119)) ([a88416b](https://github.com/guttarr/guttarr/commit/a88416b450d8cb5bd0cfbbc5f629cf23b7b4b2a7))
* **downloader:** add Pixeldrain fallback, auto-resume on restart, and direct download speed limit ([#118](https://github.com/guttarr/guttarr/issues/118)) ([4bcaa38](https://github.com/guttarr/guttarr/commit/4bcaa38c65732609c039fb766fbd04a1d9f990f6))
* **getcomics:** support multi-part GetComics posts with multiple download sections ([#124](https://github.com/guttarr/guttarr/issues/124)) ([351b920](https://github.com/guttarr/guttarr/commit/351b9207f194fb1cb2b75451cf34d027ceec834d))
* **indexer:** parse standalone zero-padded US comic issue numbers ([#123](https://github.com/guttarr/guttarr/issues/123)) ([ceb476f](https://github.com/guttarr/guttarr/commit/ceb476f640691426dcbfcef102ab022ea5b907e4))
* **search:** rank interactive search results by series effective language ([#122](https://github.com/guttarr/guttarr/issues/122)) ([7d3951f](https://github.com/guttarr/guttarr/commit/7d3951f700ac5c6c4f17077944ef31d531a80a67))


### Bug Fixes

* **import,search:** fix pack matching, year guard, exact-match precision, and pack history ([#113](https://github.com/guttarr/guttarr/issues/113)) ([34a81d1](https://github.com/guttarr/guttarr/commit/34a81d118782eda2f6549194ee462aba04f73266))

## [0.6.0](https://github.com/guttarr/guttarr/compare/v0.5.0...v0.6.0) (2026-12-31)


### Features

* **automation:** support GetComics RSS feed in RSS Sync ([#107](https://github.com/guttarr/guttarr/issues/107)) ([485e1bf](https://github.com/guttarr/guttarr/commit/485e1bfb8bb6ee6dc79f4ebe0b64d847718d3c17))
* **oneshot:** add dedicated One-Shot detection, naming, ComicInfo.xml, and matching ([#103](https://github.com/guttarr/guttarr/issues/103)) ([88d6296](https://github.com/guttarr/guttarr/commit/88d629657b81dabf8e9b7001519bbba65cef65b4))
* **search:** GetComics as a direct download source ([#106](https://github.com/guttarr/guttarr/issues/106)) ([7b2eedb](https://github.com/guttarr/guttarr/commit/7b2eedb2dcf89ef188a3371debf32f4dbce1babd))

## [0.5.0](https://github.com/guttarr/guttarr/compare/v0.4.0...v0.5.0) (2026-12-30)


### Features

* **import:** live importing status, concurrency guard, and parallel PDF conversion ([#98](https://github.com/guttarr/guttarr/issues/98)) ([0380ce8](https://github.com/guttarr/guttarr/commit/0380ce8efc86c26133b3546dbe1b8393bcf3cce4))
* **metadata:** add MangaDex metadata provider ([#97](https://github.com/guttarr/guttarr/issues/97)) ([c534289](https://github.com/guttarr/guttarr/commit/c534289bb13245b4a97ebcd823101df6ed40f31a))
* **metadata:** add Metron (metron.cloud) metadata provider ([#96](https://github.com/guttarr/guttarr/issues/96)) ([96dc7fc](https://github.com/guttarr/guttarr/commit/96dc7fcf45a0481d1916dfa504ca705a3d18690b))
* **metadata:** enable/disable metadata providers cleanly and support optional username credentials ([#95](https://github.com/guttarr/guttarr/issues/95)) ([6cba650](https://github.com/guttarr/guttarr/commit/6cba6503c38d21c340fb73842ff53a78e38894d6))
* **notify:** include metadata provider links in notifications ([#90](https://github.com/guttarr/guttarr/issues/90)) ([fda6f7d](https://github.com/guttarr/guttarr/commit/fda6f7d6138c471bd848c6bc56ebe6a22f5ecb44))

## [0.4.0](https://github.com/guttarr/guttarr/compare/v0.3.0...v0.4.0) (2026-12-30)


### Features

* **downloader:** post-import category (qBittorrent), NZB cleanup (SABnzbd/NZBGet), and edit download clients ([#82](https://github.com/guttarr/guttarr/issues/82)) ([653795c](https://github.com/guttarr/guttarr/commit/653795c4402af48cc0c9839d37559f1f8478145f))
* **search:** enhance interactive release search with colored peers, age, filters, and sorting ([#86](https://github.com/guttarr/guttarr/issues/86)) ([78e4b64](https://github.com/guttarr/guttarr/commit/78e4b644ed16c209dbe174087fab33dff2503ca9))


### Bug Fixes

* **automation:** tighten auto-search/RSS series matching and prevent re-importing deleted downloads ([#79](https://github.com/guttarr/guttarr/issues/79)) ([45ad43e](https://github.com/guttarr/guttarr/commit/45ad43e55c3851b35d259260ea691bc2acc8f4b7))
* **metadata:** detect Bedetheque soft-404 pages and protect RefreshSeries metadata ([#84](https://github.com/guttarr/guttarr/issues/84)) ([c7443d9](https://github.com/guttarr/guttarr/commit/c7443d9d912958ee152b7ddab63f9d77a3b90b42))

## [0.3.0](https://github.com/foux/guttarr/compare/v0.2.0...v0.3.0) (2026-12-29)


### Features

* **docker:** support PUID, PGID, and UMASK runtime configuration ([#62](https://github.com/foux/guttarr/issues/62)) ([f8f5360](https://github.com/foux/guttarr/commit/f8f53602d73ec81397611a0369ad80b36a7a0aeb))
* **library:** add per-series custom display, naming, and ComicInfo title override ([#75](https://github.com/foux/guttarr/issues/75)) ([9805647](https://github.com/foux/guttarr/commit/98056477aeabb3f826fc29602869a58c64088d5b))
* **library:** allow deleting series and issue files from disk ([#72](https://github.com/foux/guttarr/issues/72)) ([bbfa0c9](https://github.com/foux/guttarr/commit/bbfa0c956089b42b8b9fca683c02859ac097c421))
* **search:** add per-series custom search aliases ([#73](https://github.com/foux/guttarr/issues/73)) ([38effa8](https://github.com/foux/guttarr/commit/38effa88e57a789274e541fbcbbadac0b90a95a4))


### Bug Fixes

* **downloader:** include SABnzbd and NZBGet history in queue and trigger fast Usenet auto-import ([#65](https://github.com/foux/guttarr/issues/65)) ([fb939e9](https://github.com/foux/guttarr/commit/fb939e902d48c2609b9b90f8ad679ec55b77c239))
* **library:** apply series_folder_template when adding a new series ([#71](https://github.com/foux/guttarr/issues/71)) ([89588fe](https://github.com/foux/guttarr/commit/89588fe24e2da0aa10b2e24973da5db31fcb447b))
* **library:** preserve assigned file slots on scan and use Unicode-safe matching ([#68](https://github.com/foux/guttarr/issues/68)) ([f6ad7c8](https://github.com/foux/guttarr/commit/f6ad7c875b78a7b9b7e925819922cc9d66eb18f1))
* **metadata:** normalize Bedetheque author names for ComicInfo.xml ([#77](https://github.com/foux/guttarr/issues/77)) ([7c8b9bd](https://github.com/foux/guttarr/commit/7c8b9bd3d3a1e81be6a0aba26271c794697b791a))

## [0.2.0](https://github.com/foux/guttarr/compare/v0.1.0...v0.2.0) (2026-12-29)


### Features

* **automation:** Sonarr/Radarr-style RSS Sync with per-series language filter, pack policies, and dry-run preview ([#45](https://github.com/foux/guttarr/issues/45)) ([3fb3b4c](https://github.com/foux/guttarr/commit/3fb3b4ce41f0e19c62898f5e66ce11accdf9ba9a))
* **import:** add Manual Import from arbitrary local folder via FolderBrowserModal ([#49](https://github.com/foux/guttarr/issues/49)) ([5720f6a](https://github.com/foux/guttarr/commit/5720f6a08be44e521e3bd2f19a72f9c3cd3cd654))
* **notify:** rich Notifiarr-style Discord embeds, cover uploads, and channel editing ([#51](https://github.com/foux/guttarr/issues/51)) ([3c29f92](https://github.com/foux/guttarr/commit/3c29f928395c439f89c73f5db64972ef5f2de9e2))
* **security:** encrypt SQLite secrets at rest, run Docker non-root, and add CI scans ([#59](https://github.com/foux/guttarr/issues/59)) ([1a1644a](https://github.com/foux/guttarr/commit/1a1644a7d7ef2804d9f884177bfe4fab7961e237))


### Bug Fixes

* **automation:** reconcile stale downloading issue status on import, queue removal, and unmonitor ([#48](https://github.com/foux/guttarr/issues/48)) ([f62ba9e](https://github.com/foux/guttarr/commit/f62ba9e1c42d8e2155dcc77c6c2e369cc8ec58cc))
* **deps:** update module github.com/nwaples/rardecode/v2 to v2.4.7 ([#61](https://github.com/foux/guttarr/issues/61)) ([86dc191](https://github.com/foux/guttarr/commit/86dc191e2a2b7c7f0ab11df5606dae626cfbd8a3))
* **security:** enforce browse-root confinement, symlink checks, safe naming templates, and archive quotas ([#57](https://github.com/foux/guttarr/issues/57)) ([bb9cd37](https://github.com/foux/guttarr/commit/bb9cd3711eb98bacfe629c9bd05e01417b6fdc63))
* **security:** harden HTTP headers, CSRF, OpenAPI exposure, and outbound HTTP limits ([#58](https://github.com/foux/guttarr/issues/58)) ([7bf79ac](https://github.com/foux/guttarr/commit/7bf79ac1c208e8555d470d5cc82b86157f789efa))
* **security:** harden OIDC linking, single-role admin auth, login rate limiting, and secret redaction ([#56](https://github.com/foux/guttarr/issues/56)) ([6b3d8c7](https://github.com/foux/guttarr/commit/6b3d8c701b8ae2e78045996975a6b43363066a90))

## 0.1.0 (2026-12-28)


### Features

* **brand:** add Guttarr icon, favicons, PWA manifest, and GitHub social preview ([5f61730](https://github.com/foux/guttarr/commit/5f6173073760055c4b396beffbea166a8a525b70))
* **bulk:** bulk actions with dry-run preview, provider rate limiting, folder rename, and auto-enrichment ([#12](https://github.com/foux/guttarr/issues/12)) ([d44e4ae](https://github.com/foux/guttarr/commit/d44e4ae6f15665cd7b181194cc4c001cd1370918))
* **import:** multi-file pack auto-import, enriched queue status, and manual import modal ([#16](https://github.com/foux/guttarr/issues/16)) ([0d9bc53](https://github.com/foux/guttarr/commit/0d9bc53e11b49f45b105660dae18ad375ebf65ac))
* **jobs:** add real-time SSE job progress tracker & UI toast for ComicInfo sync and CBZ conversion ([5c1e824](https://github.com/foux/guttarr/commit/5c1e824d166ddcf762b88acde0c13a3d3a394a7e))
* **library:** add existing library folder discovery, Mylar cvinfo detection, and Import Existing UI ([b565202](https://github.com/foux/guttarr/commit/b565202996e15bb51ec1684a34c7dc7ae0808f1c))
* **library:** configurable monitoring rules for Specials (HS) and Omnibuses (Intégrales) ([#9](https://github.com/foux/guttarr/issues/9)) ([38f52d9](https://github.com/foux/guttarr/commit/38f52d9b58ad03b210ac1dae1d8b94e6e85e540f))
* **metadata,comicinfo:** full ComicInfo v2.0/v2.1 schema & Bedetheque/ComicVine enrichment ([#10](https://github.com/foux/guttarr/issues/10)) ([716bbeb](https://github.com/foux/guttarr/commit/716bbeb131877ed8d40bc65c90805eab9ea2b277))
* **phase1:** add local auth (Argon2id), OIDC (PKCE), API keys, root folders, and Phase 1 UI ([1002747](https://github.com/foux/guttarr/commit/10027476dbd7ee782121c86062cf2e9f725b5d86))
* **phase2:** add Bedetheque & Comic Vine providers, library CRUD, disk scanner, and Phase 2 UI ([0e36a57](https://github.com/foux/guttarr/commit/0e36a5718bfbd3408011fcbdd27da7841ff7bdc0))
* **phase3:** add series/file naming templates, safe hardlinks, CBR/PDF-&gt;CBZ conversion, ComicInfo.xml tagging, and CBL reading lists ([091610a](https://github.com/foux/guttarr/commit/091610a6207ff8a36af528fc4b5df034bbf8e9ea))
* **phase4:** add Prowlarr/Torznab/Newznab indexers, release parser, qBittorrent/SABnzbd/NZBGet clients, interactive search, and unified queue ([0e13860](https://github.com/foux/guttarr/commit/0e1386086ee9e1a51411479126e135c22adf5d48))
* **phase5:** add release calendar, scheduled automation tasks, auto-import, and notifications ([364a558](https://github.com/foux/guttarr/commit/364a558f165d909fb6265501545346cd0349ed1a))
* **queue:** adaptive queue watcher, stalled detection, instant auto-import, and live SSE updates ([#40](https://github.com/foux/guttarr/issues/40)) ([43b4d60](https://github.com/foux/guttarr/commit/43b4d60726fda443f8d6daa1a77d2e9a79388864))
* **root-folders:** add server-side filesystem path browser in UI ([5c45bc3](https://github.com/foux/guttarr/commit/5c45bc310ca37390775ad867561bf57ab1ce90b5)), refs [#1](https://github.com/foux/guttarr/issues/1)
* **search:** smart multi-query release search, title normalization, and pack detection ([#14](https://github.com/foux/guttarr/issues/14)) ([e2528d4](https://github.com/foux/guttarr/commit/e2528d4e420f86fbd0a0ded67e03b1d9ee6160a5))
* **ui:** add Library Posters/Table/Compact view modes, unified Filters popover, and sorting ([#34](https://github.com/foux/guttarr/issues/34)) ([0f8d34c](https://github.com/foux/guttarr/commit/0f8d34c18e6e1eac55425b8687aabe5fcff6e705))
* **ui:** client-side URL routing and browser history navigation ([#27](https://github.com/foux/guttarr/issues/27)) ([9f6a7a4](https://github.com/foux/guttarr/commit/9f6a7a401baf46812c55940dea21eb202eac5662))
* **ui:** Sonarr-style Wanted (Missing Monitored Issues) view ([#31](https://github.com/foux/guttarr/issues/31)) ([ac90240](https://github.com/foux/guttarr/commit/ac9024090165e1a648576a71389f7ac053e67feb))


### Bug Fixes

* **automation,notify:** close SQLite rows before nested queries to prevent MaxOpenConns(1) deadlock ([c002356](https://github.com/foux/guttarr/commit/c002356582b95b1d47cd3304ef927fe70dc8a5e8))
* **automation:** include synopsis, writers, artists, and ISBN in auto-imported ComicInfo.xml ([0a3f3e9](https://github.com/foux/guttarr/commit/0a3f3e9517aec26bc130358995e9992d6f7b07c8))
* **automation:** normalize dot/accented release titles and skip already-imported issues ([98025cf](https://github.com/foux/guttarr/commit/98025cfc802ccc7eb61eb78d466f3d39aac00a40))
* **bedetheque:** classify non-numeric prefixes as specials and widen long tome prefix parsing ([d365a0d](https://github.com/foux/guttarr/commit/d365a0d8a4dde32f75f8b2081313c7b5c1a5b78e))
* **bedetheque:** fetch full unpaginated album list using __10000 URL ([9019222](https://github.com/foux/guttarr/commit/9019222dcae48cee63e866ed7396ce60c8da0f7d))
* **bedetheque:** trim trailing apostrophes/quotes from album numbers (e.g. "3 '" -&gt; "3") ([c7faf07](https://github.com/foux/guttarr/commit/c7faf0759cb8de44a1e742ae5ac532deac28a52c))
* **bedetheque:** use public alphabetical index with 24h cache, accent folding, and modern bdt-* series selectors ([7b68029](https://github.com/foux/guttarr/commit/7b68029dd4027aec6d86aad7fc6d0c7d7a043e1e))
* **comicvine:** use /search/?resources=volume for series search and paginate issues ([6a5faaa](https://github.com/foux/guttarr/commit/6a5faaae91ccdcb5f23b6c17f67bccec9e6b20d7))
* **docker:** install pnpm from packageManager instead of corepack for Node 26+ ([#43](https://github.com/foux/guttarr/issues/43)) ([bcd9602](https://github.com/foux/guttarr/commit/bcd9602c83c919f798b3a1101f2497f7ad8fd90c))
* **downloader,web:** upload .torrent via multipart to qBittorrent and keep search modal open on grab ([59d1242](https://github.com/foux/guttarr/commit/59d12423c098e4cb11a0f45ef02e5473a626d972))
* **files,automation:** native pure-Go RAR5 CBR extraction via rardecode/v2 and report import errors ([4036178](https://github.com/foux/guttarr/commit/4036178de218276285e8fd314b23fe4274b9e3f3))
* **files:** detect misnamed comic archives by magic bytes and repack atomically to CBZ ([#33](https://github.com/foux/guttarr/issues/33)) ([78f0fc1](https://github.com/foux/guttarr/commit/78f0fc171f3f1c16db314199327a04645b83c231))
* **indexer,web:** fix T06.2020 year parsing, boost & filter target issue matches, and auto-save Prowlarr on test/sync ([86573e1](https://github.com/foux/guttarr/commit/86573e143d3170f9eb9ef0c0a1276b23b57acc8a))
* **library,bedetheque:** parse Bedetheque release dates/publisher/ISBN, separate HS/Omnibus UI, and count only monitored or downloaded issues ([2e38414](https://github.com/foux/guttarr/commit/2e38414045de1f6ccf14ebd2b9b31ed1e051e252))
* **metadata:** skip pending Bedetheque editions, deduplicate issues, and sanitize NULL dates ([#29](https://github.com/foux/guttarr/issues/29)) ([d317264](https://github.com/foux/guttarr/commit/d3172642b5213c50b10dd2feb97e8a4594932f84))
* **release:** set initial-version to 0.1.0 for pre-1.0 releases ([#8](https://github.com/foux/guttarr/issues/8)) ([615d055](https://github.com/foux/guttarr/commit/615d055dff7b76f94b2a662f369d00cca56694d0))
* **sse:** auto-reconnect EventSource after proxy/restart drops and add SSE heartbeat ([#18](https://github.com/foux/guttarr/issues/18)) ([82b3ce6](https://github.com/foux/guttarr/commit/82b3ce6c5a59921dee49fa29390a0f5e147cb7ba))
* **ui:** use full viewport width on wide screens and responsive auto-fill library grid ([#20](https://github.com/foux/guttarr/issues/20)) ([a346c6f](https://github.com/foux/guttarr/commit/a346c6fdbd6e27ca1b648b7b75ed3fc4af1128f8))
* **web:** add mobile top bar and slide-over navigation drawer ([ba581a5](https://github.com/foux/guttarr/commit/ba581a5974af5d7f2439baa0db1cc27173a879e4))
* **web:** display search/import errors inside the Match & Import modal ([39aa860](https://github.com/foux/guttarr/commit/39aa860fb0a00b181a26396e5e96794dcb5b3b3b))
* **web:** insert naming template tokens at the current input cursor position ([fd65a9e](https://github.com/foux/guttarr/commit/fd65a9ea6f23c8fadb82e1b1f5599a85680cc9d0))
* **web:** replace native URL validation with explicit inline validation in notifications form ([c7426de](https://github.com/foux/guttarr/commit/c7426de5445984943e4913f9ed58c308a65b04c9))
