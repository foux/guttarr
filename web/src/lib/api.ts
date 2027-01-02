export interface User {
  id: string;
  username: string;
  display_name: string;
  email: string;
  role: 'admin';
  has_password?: boolean;
  oidc_issuer?: string;
  created_at: string;
}

export interface AuthStatus {
  needs_setup: boolean;
  authenticated: boolean;
  user?: User;
  current_session_id?: string;
  oidc_enabled: boolean;
  oidc_auto_register?: boolean;
  oidc_display_name: string;
  oidc_redirect_uri: string;
}

export interface SessionInfo {
  id: string;
  user_id: string;
  auth_method: 'local' | 'oidc';
  user_agent: string;
  ip_address: string;
  expires_at: string;
  created_at: string;
}

export interface APIKeyInfo {
  id: string;
  name: string;
  key_prefix: string;
  user_id: string;
  last_used_at?: string;
  created_at: string;
}

export interface OIDCConfig {
  enabled: boolean;
  display_name: string;
  issuer_url: string;
  client_id: string;
  client_secret?: string;
  has_secret: boolean;
  scopes: string;
  admin_group: string;
  auto_register: boolean;
}

export type MonitorPolicy = 'main_only' | 'all' | 'future' | 'none';

export interface RootFolder {
  id: string;
  name: string;
  path: string;
  media_type: 'bd' | 'comic' | 'manga' | 'mixed';
  default_metadata_provider: string;
  default_naming_template: string;
  default_monitor_policy: MonitorPolicy;
  default_monitor_specials: boolean;
  default_monitor_omnibuses: boolean;
  accessible: boolean;
  free_space_bytes: number;
  created_at: string;
  updated_at: string;
}

export interface DirectoryEntry {
  name: string;
  path: string;
}

export interface FilesystemBrowseResult {
  path: string;
  parent?: string;
  free_space_bytes: number;
  allowed_roots?: string[];
  directories: DirectoryEntry[];
}

export type ProviderAuthType = 'none' | 'api_key' | 'basic';

export interface MetadataProviderConfig {
  id: string;
  display_name: string;
  enabled: boolean;
  base_url: string;
  username?: string;
  has_api_key: boolean;
  auth_type?: ProviderAuthType;
  requires_auth?: boolean;
  rate_limit_rpm: number;
  default_language_iso?: string;
  updated_at: string;
}

export interface SeriesSearchResult {
  provider: string;
  external_id: string;
  external_url: string;
  title: string;
  publisher: string;
  start_year: number;
  issue_count: number;
  synopsis: string;
  cover_url: string;
  media_type: string;
}

export interface ExternalID {
  provider: string;
  external_id: string;
  external_url: string;
}

export interface BookFile {
  id: string;
  series_id: string;
  issue_id?: string;
  relative_path: string;
  format: string;
  size_bytes: number;
  page_count?: number;
  is_hardlinked: boolean;
  created_at: string;
}

export interface Issue {
  id: string;
  series_id: string;
  number: string;
  sort_order: number;
  issue_type: 'volume' | 'issue' | 'special' | 'omnibus' | 'oneshot';
  title: string;
  summary?: string;
  external_url?: string;
  release_date: string;
  isbn: string;
  writers: string;
  artists: string;
  inkers?: string;
  colorists?: string;
  letterers?: string;
  cover_artists?: string;
  editors?: string;
  translators?: string;
  imprint?: string;
  genres?: string;
  tags?: string;
  age_rating?: string;
  characters?: string;
  teams?: string;
  locations?: string;
  story_arc?: string;
  story_arc_number?: string;
  community_rating?: number;
  cover_url: string;
  monitored: boolean;
  status: 'wanted' | 'downloading' | 'downloaded' | 'unmonitored';
  enriched_at?: string;
  file?: BookFile;
  files?: BookFile[];
}

export interface Series {
  id: string;
  root_folder_id: string;
  root_folder_name: string;
  root_folder_path: string;
  folder_name: string;
  title: string;
  provider_title?: string;
  custom_title?: string;
  sort_title: string;
  media_type: 'bd' | 'comic' | 'manga';
  primary_metadata_provider: string;
  status: 'continuing' | 'ended' | 'hiatus';
  publisher: string;
  imprint?: string;
  start_year: number;
  synopsis: string;
  cover_url: string;
  language_iso?: string;
  effective_language_iso?: string;
  provider_default_language_iso?: string;
  genres?: string;
  tags?: string;
  age_rating?: string;
  series_group?: string;
  community_rating?: number;
  monitored: boolean;
  monitor_policy: MonitorPolicy;
  monitor_specials: boolean;
  monitor_omnibuses: boolean;
  monitor_policy_inherited: boolean;
  have_count: number;
  total_count: number;
  unmatched_file_count?: number;
  is_one_shot?: boolean;
  search_aliases?: string[];
  external_ids: ExternalID[];
  created_at: string;
  updated_at: string;
}

export interface SeriesDetail extends Series {
  root_folder_monitor_policy: MonitorPolicy;
  root_folder_monitor_specials: boolean;
  root_folder_monitor_omnibuses: boolean;
  tracked_file_count?: number;
  tracked_file_bytes?: number;
  issues: Issue[];
  unmatched_files?: BookFile[];
}

export interface MatchBookFileResult {
  book_file: BookFile;
  issue: Issue;
  replaced_count: number;
  renamed?: boolean;
  comicinfo_synced?: boolean;
  warnings?: string[];
}

export interface UnmatchBookFileResult {
  book_file: BookFile;
  issue?: Issue;
}

export interface ScanResult {
  series_scanned: number;
  files_found: number;
  files_matched: number;
}

export interface DiscoveredFolder {
  folder_name: string;
  parsed_title: string;
  parsed_year: number;
  file_count: number;
  detected_comicvine_id?: string;
}

export interface FileManagementSettings {
  series_folder_template: string;
  file_naming_template: string;
  oneshot_naming_template?: string;
  use_hardlinks: boolean;
  auto_convert_mode: 'none' | 'cbr_to_cbz' | 'cbr_pdf_to_cbz';
  embed_comicinfo: boolean;
  auto_sync_comicinfo: boolean;
  embed_comicinfo_pages?: boolean;
  recycle_bin_enabled?: boolean;
  recycle_bin_path?: string;
  recycle_bin_cleanup_days?: number;
  updated_at: string;
}

export interface RecycleBinStats {
  enabled: boolean;
  path: string;
  cleanup_days: number;
  file_count: number;
  total_bytes: number;
}

export interface EmptyRecycleBinResult {
  removed_files: number;
  freed_bytes: number;
}

export interface ComicPageInfo {
  image: number;
  type?: string;
  double_page?: boolean;
  image_size?: number;
  image_width?: number;
  image_height?: number;
}

export interface ComicInfo {
  title?: string;
  series?: string;
  number?: string;
  count?: number;
  volume?: number;
  summary?: string;
  notes?: string;
  year?: number;
  month?: number;
  day?: number;
  writer?: string;
  penciller?: string;
  inker?: string;
  colorist?: string;
  letterer?: string;
  cover_artist?: string;
  editor?: string;
  translator?: string;
  publisher?: string;
  imprint?: string;
  genre?: string;
  tags?: string;
  web?: string;
  page_count?: number;
  language_iso?: string;
  format?: string;
  black_and_white?: string;
  manga?: string;
  characters?: string;
  teams?: string;
  locations?: string;
  story_arc?: string;
  story_arc_number?: string;
  series_group?: string;
  age_rating?: string;
  pages?: { pages: ComicPageInfo[] };
  community_rating?: number;
  gtin?: string;
}

export interface IssueComicInfoPreview {
  comicinfo: ComicInfo;
  xml: string;
  using_series_synopsis: boolean;
  include_pages: boolean;
  has_cbz_file: boolean;
  synced: boolean;
}

export interface RenamePreviewItem {
  book_file_id: string;
  issue_id: string;
  issue_number: string;
  current_path: string;
  new_path: string;
  format: string;
  needs_rename: boolean;
  needs_conversion: boolean;
  comicinfo_synced: boolean;
}

export interface BatchOpResult {
  processed: number;
  skipped: number;
  errors?: string[];
}

export interface ReadingListSummary {
  id: string;
  name: string;
  description: string;
  total_count: number;
  owned_count: number;
  created_at: string;
}

export interface ReadingListEntry {
  id: string;
  position: number;
  series_name: string;
  issue_number: string;
  volume: string;
  year: number;
  matched_series_id?: string;
  matched_issue_id?: string;
  status: 'owned' | 'wanted' | 'unmatched';
}

export interface ReadingListDetail extends ReadingListSummary {
  entries: ReadingListEntry[];
}

export interface ProwlarrConfig {
  enabled: boolean;
  url: string;
  has_api_key: boolean;
  categories: string;
  updated_at: string;
}

export interface GetComicsConfig {
  enabled: boolean;
  base_url: string;
  download_dir: string;
  remove_completed: boolean;
  pixeldrain_enabled: boolean;
  speed_limit_kbps: number;
  max_concurrent: number;
  max_retries?: number;
  updated_at: string;
}

export interface EMuleConfig {
  enabled: boolean;
  client_id: string;
  search_type: 'all' | 'global' | 'kad' | 'local';
  file_type: '' | 'archive' | 'text';
  search_timeout_seconds: number;
  min_complete_sources: number;
  allowed_extensions: string;
  include_in_auto_search: boolean;
  updated_at: string;
}

export interface IndexerInfo {
  id: string;
  name: string;
  protocol: 'torznab' | 'newznab';
  url: string;
  has_api_key: boolean;
  categories: string;
  enabled: boolean;
  prowlarr_id: number;
  created_at: string;
}

export interface SearchQueryInfo {
  query: string;
  reason: string;
}

export interface ReleaseItem {
  guid: string;
  title: string;
  indexer: string;
  protocol: 'torrent' | 'usenet' | 'ddl' | 'ed2k';
  download_url: string;
  info_url?: string;
  size_bytes: number;
  seeders: number;
  peers: number;
  grabs?: number;
  indexer_flags?: string[];
  publish_date: string;
  matches_target: boolean;
  match_kind?: 'exact' | 'title' | 'pack' | '';
  matched_query?: string;
  parsed: {
    issue_number: string;
    issue_type: string;
    format: string;
    language: string;
    year: number;
    score: number;
    is_pack?: boolean;
    pack_start?: number;
    pack_end?: number;
    pack_label?: string;
  };
}

export interface DownloadClientInfo {
  id: string;
  name: string;
  client_type: 'qbittorrent' | 'sabnzbd' | 'nzbget' | 'amule';
  url: string;
  username: string;
  has_secret: boolean;
  category: string;
  post_import_category: string;
  remove_completed: boolean;
  post_import_action?: 'clear_completed' | 'delete' | 'keep' | '';
  priority: number;
  enabled: boolean;
  created_at: string;
}

export interface QueueItem {
  id: string;
  client_id: string;
  client_name: string;
  client_type: string;
  title: string;
  status: string;
  progress_pct: number;
  size_bytes: number;
  speed_bytes: number;
  eta_seconds?: number;
  save_path?: string;
  category: string;
  error_message?: string;
  retry_count?: number;
  max_retries?: number;
  next_retry_at?: string;
  added_at?: string;
  local_path?: string;
  import_state?:
    | 'importing'
    | 'downloading'
    | 'stalled'
    | 'pending_import'
    | 'partial'
    | 'needs_manual_import'
    | 'imported';
  import_detail?: string;
  file_count?: number;
}

export interface QueueWatcherStatus {
  state: 'idle' | 'active' | 'cooldown';
  poll_interval_ms: number;
  active_count: number;
  stalled_count: number;
  updated_at?: string;
}

export interface QueueSnapshot {
  items: QueueItem[];
  watcher: QueueWatcherStatus;
}

export interface ImportFileCandidate {
  path: string;
  relative_name: string;
  format: string;
  size_bytes: number;
  series_id?: string;
  issue_id?: string;
  already_on_disk: boolean;
  already_imported?: boolean;
  importing?: boolean;
  alt_format_skipped: boolean;
  default_selected: boolean;
  note?: string;
}

export interface ImportInspection {
  title: string;
  local_path: string;
  files: ImportFileCandidate[];
}

export interface ManualImportItem {
  path: string;
  series_id: string;
  issue_id: string;
  replace_existing?: boolean;
}

export interface ManualImportResult {
  imported: number;
  skipped: number;
  errors?: string[];
  post_import_action?: string;
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    ...init,
    headers: {
      'Content-Type': 'application/json',
      'X-Guttarr-Request': '1',
      ...(init?.headers ?? {}),
    },
  });

  if (!res.ok) {
    let message = `HTTP ${res.status}`;
    try {
      const body = (await res.json()) as { detail?: string; title?: string };
      message = body.detail || body.title || message;
    } catch {
      // Ignore non-JSON error responses.
    }
    throw new Error(message);
  }

  if (res.status === 204) {
    return undefined as T;
  }

  return (await res.json()) as T;
}

export const api = {
  getAuthStatus: () => request<AuthStatus>('/api/v1/auth/status'),
  setupAdmin: (username: string, password: string) =>
    request<{ user: User }>('/api/v1/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  login: (username: string, password: string, remember_me: boolean) =>
    request<{ user: User }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password, remember_me }),
    }),
  logout: () => request<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),
  changePassword: (current_password: string, new_password: string) =>
    request<{ ok: boolean }>('/api/v1/auth/password', {
      method: 'POST',
      body: JSON.stringify({ current_password, new_password }),
    }),
  unlinkOIDC: () => request<{ ok: boolean }>('/api/v1/auth/oidc/unlink', { method: 'POST' }),
  listSessions: () =>
    request<{ current_session_id?: string; sessions: SessionInfo[] }>('/api/v1/auth/sessions'),
  revokeSession: (id: string) =>
    request<void>(`/api/v1/auth/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listAPIKeys: () => request<{ keys: APIKeyInfo[] }>('/api/v1/auth/api-keys'),
  createAPIKey: (name: string) =>
    request<{ key: APIKeyInfo; raw_key: string }>('/api/v1/auth/api-keys', {
      method: 'POST',
      body: JSON.stringify({ name }),
    }),
  deleteAPIKey: (id: string) =>
    request<void>(`/api/v1/auth/api-keys/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getOIDCConfig: () =>
    request<{ config: OIDCConfig; redirect_uri: string }>('/api/v1/auth/oidc/config'),
  updateOIDCConfig: (cfg: Omit<OIDCConfig, 'has_secret'>) =>
    request<{ config: OIDCConfig; redirect_uri: string }>('/api/v1/auth/oidc/config', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),
  testOIDC: (issuer_url: string) =>
    request<{ issuer: string; authorization_endpoint: string; token_endpoint: string }>(
      '/api/v1/auth/oidc/test',
      {
        method: 'POST',
        body: JSON.stringify({ issuer_url }),
      },
    ),
  listRootFolders: () => request<{ root_folders: RootFolder[] }>('/api/v1/root-folders'),
  createRootFolder: (payload: {
    name: string;
    path: string;
    media_type: RootFolder['media_type'];
    default_metadata_provider: string;
    default_naming_template: string;
    default_monitor_policy?: MonitorPolicy;
    default_monitor_specials?: boolean;
    default_monitor_omnibuses?: boolean;
  }) =>
    request<RootFolder>('/api/v1/root-folders', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateRootFolder: (
    id: string,
    payload: {
      name: string;
      path: string;
      media_type: RootFolder['media_type'];
      default_metadata_provider: string;
      default_naming_template: string;
      default_monitor_policy?: MonitorPolicy;
      default_monitor_specials?: boolean;
      default_monitor_omnibuses?: boolean;
    },
  ) =>
    request<RootFolder>(`/api/v1/root-folders/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteRootFolder: (id: string) =>
    request<void>(`/api/v1/root-folders/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  browseFilesystem: (path?: string, includeHidden = false) => {
    const qs = new URLSearchParams();
    if (path) {
      qs.set('path', path);
    }
    if (includeHidden) {
      qs.set('include_hidden', 'true');
    }
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<FilesystemBrowseResult>(`/api/v1/filesystem/browse${suffix}`);
  },

  // Phase 2: Providers & Library
  listProviders: () => request<{ providers: MetadataProviderConfig[] }>('/api/v1/providers'),
  updateProvider: (
    id: string,
    payload: {
      enabled: boolean;
      base_url?: string;
      username?: string;
      api_key?: string;
      rate_limit_rpm?: number;
      default_language_iso?: string;
    },
  ) =>
    request<MetadataProviderConfig>(`/api/v1/providers/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  testProvider: (id: string) =>
    request<{ ok: boolean; latency_ms: number; message: string }>(
      `/api/v1/providers/${encodeURIComponent(id)}/test`,
      { method: 'POST' },
    ),
  searchMetadata: (query: string, provider = 'all') =>
    request<{ results: SeriesSearchResult[] }>(
      `/api/v1/metadata/search?query=${encodeURIComponent(query)}&provider=${encodeURIComponent(provider)}`,
    ),
  listSeries: (params?: { root_folder_id?: string; media_type?: string; query?: string }) => {
    const qs = new URLSearchParams();
    if (params?.root_folder_id && params.root_folder_id !== 'all') {
      qs.set('root_folder_id', params.root_folder_id);
    }
    if (params?.media_type && params.media_type !== 'all') {
      qs.set('media_type', params.media_type);
    }
    if (params?.query) {
      qs.set('query', params.query);
    }
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<{ series: Series[] }>(`/api/v1/series${suffix}`);
  },
  addSeries: (payload: {
    root_folder_id: string;
    folder_name?: string;
    custom_title?: string;
    provider: string;
    external_id: string;
    media_type?: string;
    monitor_strategy?: string;
    monitor_policy?: MonitorPolicy | 'inherit';
    monitor_specials?: boolean;
    monitor_omnibuses?: boolean;
  }) =>
    request<SeriesDetail>('/api/v1/series', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getSeries: (id: string) => request<SeriesDetail>(`/api/v1/series/${encodeURIComponent(id)}`),
  setSeriesMonitored: (id: string, monitored: boolean) =>
    request<SeriesDetail>(`/api/v1/series/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ monitored }),
    }),
  updateSeriesMonitoring: (
    id: string,
    payload: {
      monitored?: boolean;
      inherit?: boolean;
      monitor_policy?: MonitorPolicy | 'inherit';
      monitor_specials?: boolean;
      monitor_omnibuses?: boolean;
      apply_to_existing?: boolean;
      language_iso?: string;
      search_aliases?: string[];
      custom_title?: string;
    },
  ) =>
    request<SeriesDetail>(`/api/v1/series/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteSeries: (id: string, deleteFiles = false) => {
    const qs = deleteFiles ? '?delete_files=true' : '';
    return request<void>(`/api/v1/series/${encodeURIComponent(id)}${qs}`, { method: 'DELETE' });
  },
  refreshSeries: (id: string) =>
    request<SeriesDetail>(`/api/v1/series/${encodeURIComponent(id)}/refresh`, { method: 'POST' }),
  scanSeries: (id: string) =>
    request<ScanResult>(`/api/v1/series/${encodeURIComponent(id)}/scan`, { method: 'POST' }),
  scanLibrary: () => request<ScanResult>('/api/v1/library/scan', { method: 'POST' }),
  discoverRootFolder: (rootFolderId: string) =>
    request<{ folders: DiscoveredFolder[] }>(
      `/api/v1/root-folders/${encodeURIComponent(rootFolderId)}/discover`,
    ),
  setIssueMonitored: (id: string, monitored: boolean) =>
    request<Issue>(`/api/v1/issues/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ monitored }),
    }),
  updateIssue: (
    id: string,
    patch: { monitored?: boolean; issue_type?: Issue['issue_type'] },
  ) =>
    request<Issue>(`/api/v1/issues/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    }),
  refreshIssue: (id: string) =>
    request<Issue>(`/api/v1/issues/${encodeURIComponent(id)}/refresh`, {
      method: 'POST',
    }),
  bulkMonitorIssues: (issue_ids: string[], monitored: boolean) =>
    request<{ updated: number }>('/api/v1/issues/bulk-monitor', {
      method: 'POST',
      body: JSON.stringify({ issue_ids, monitored }),
    }),
  deleteIssueFile: (id: string) =>
    request<Issue>(`/api/v1/issues/${encodeURIComponent(id)}/file`, {
      method: 'DELETE',
    }),
  bulkDeleteIssueFiles: (issue_ids: string[]) =>
    request<{ deleted: number; skipped: number; errors?: string[] }>('/api/v1/issues/delete-files', {
      method: 'POST',
      body: JSON.stringify({ issue_ids }),
    }),
  matchBookFile: (
    bookFileId: string,
    payload: { issue_id: string; replace_existing?: boolean; rename_and_sync?: boolean },
  ) =>
    request<MatchBookFileResult>(`/api/v1/book-files/${encodeURIComponent(bookFileId)}/match`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  unmatchBookFile: (bookFileId: string) =>
    request<UnmatchBookFileResult>(`/api/v1/book-files/${encodeURIComponent(bookFileId)}/unmatch`, {
      method: 'POST',
    }),
  deleteUnmatchedBookFile: (bookFileId: string) =>
    request<{ deleted: boolean }>(`/api/v1/book-files/${encodeURIComponent(bookFileId)}`, {
      method: 'DELETE',
    }),
  bulkDeleteUnmatchedBookFiles: (book_file_ids: string[]) =>
    request<{ deleted: number; skipped: number; errors?: string[] }>('/api/v1/book-files/delete', {
      method: 'POST',
      body: JSON.stringify({ book_file_ids }),
    }),
  getBulkLibraryStatus: () =>
    request<{ statuses: SeriesBulkStatus[]; active_bulk_job_id?: string }>('/api/v1/bulk/library-status'),
  previewBulkAction: (payload: BulkPreviewRequest) =>
    request<BulkPreviewResponse>('/api/v1/bulk/preview', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  runBulkAction: (payload: BulkRunRequest) =>
    request<BulkRunResponse>('/api/v1/bulk/run', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  listJobs: () => request<{ jobs: BackgroundJob[] }>('/api/v1/jobs'),
  cancelJob: (id: string) =>
    request<{ cancelled: boolean }>(`/api/v1/jobs/${encodeURIComponent(id)}/cancel`, {
      method: 'POST',
    }),
  previewIssueComicInfo: (id: string, includePages?: boolean) => {
    const qs = includePages === undefined ? '' : `?include_pages=${includePages ? 'true' : 'false'}`;
    return request<IssueComicInfoPreview>(
      `/api/v1/issues/${encodeURIComponent(id)}/comicinfo${qs}`,
    );
  },

  // Phase 3: File Management, Tagging, Conversion & Reading Lists
  getFileSettings: () => request<FileManagementSettings>('/api/v1/settings/file-management'),
  updateFileSettings: (cfg: Omit<FileManagementSettings, 'updated_at'>) =>
    request<FileManagementSettings>('/api/v1/settings/file-management', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),
  getRecycleBinStats: () =>
    request<RecycleBinStats>('/api/v1/settings/file-management/recycle-bin'),
  emptyRecycleBin: () =>
    request<EmptyRecycleBinResult>('/api/v1/settings/file-management/recycle-bin/empty', {
      method: 'POST',
    }),
  previewSeriesRename: (seriesId: string) =>
    request<{ items: RenamePreviewItem[] }>(
      `/api/v1/series/${encodeURIComponent(seriesId)}/rename-preview`,
    ),
  applySeriesRename: (seriesId: string) =>
    request<BatchOpResult>(`/api/v1/series/${encodeURIComponent(seriesId)}/rename`, {
      method: 'POST',
    }),
  renameSeriesFolder: (seriesId: string) =>
    request<{ renamed: boolean; folder_name: string }>(
      `/api/v1/series/${encodeURIComponent(seriesId)}/rename-folder`,
      {
        method: 'POST',
      },
    ),
  syncSeriesMetadata: (seriesId: string) =>
    request<BatchOpResult>(`/api/v1/series/${encodeURIComponent(seriesId)}/sync-metadata`, {
      method: 'POST',
    }),
  convertSeriesFiles: (seriesId: string) =>
    request<BatchOpResult>(`/api/v1/series/${encodeURIComponent(seriesId)}/convert`, {
      method: 'POST',
    }),
  listReadingLists: () =>
    request<{ reading_lists: ReadingListSummary[] }>('/api/v1/reading-lists'),
  importReadingList: (xml: string, description = '') =>
    request<ReadingListDetail>('/api/v1/reading-lists/import', {
      method: 'POST',
      body: JSON.stringify({ xml, description }),
    }),
  getReadingList: (id: string) =>
    request<ReadingListDetail>(`/api/v1/reading-lists/${encodeURIComponent(id)}`),
  deleteReadingList: (id: string) =>
    request<void>(`/api/v1/reading-lists/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  // Phase 4: Indexers, Downloaders, Releases & Queue
  getProwlarrConfig: () => request<ProwlarrConfig>('/api/v1/settings/prowlarr'),
  updateProwlarrConfig: (payload: {
    enabled: boolean;
    url: string;
    api_key?: string;
    categories?: string;
  }) =>
    request<ProwlarrConfig>('/api/v1/settings/prowlarr', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  testProwlarr: () =>
    request<{ ok: boolean; message: string }>('/api/v1/settings/prowlarr/test', { method: 'POST' }),
  syncProwlarr: () =>
    request<{ ok: boolean; count: number; message: string }>('/api/v1/settings/prowlarr/sync', {
      method: 'POST',
    }),
  getGetComicsConfig: () => request<GetComicsConfig>('/api/v1/settings/getcomics'),
  updateGetComicsConfig: (payload: {
    enabled: boolean;
    base_url?: string;
    download_dir?: string;
    remove_completed?: boolean;
    pixeldrain_enabled?: boolean;
    speed_limit_kbps?: number;
    max_concurrent?: number;
    max_retries?: number;
  }) =>
    request<GetComicsConfig>('/api/v1/settings/getcomics', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  testGetComics: () =>
    request<{ ok: boolean; message: string }>('/api/v1/settings/getcomics/test', { method: 'POST' }),
  getEMuleConfig: () => request<EMuleConfig>('/api/v1/settings/emule'),
  updateEMuleConfig: (payload: {
    enabled: boolean;
    client_id?: string;
    search_type?: 'all' | 'global' | 'kad' | 'local';
    file_type?: '' | 'archive' | 'text';
    search_timeout_seconds?: number;
    min_complete_sources?: number;
    allowed_extensions?: string;
    include_in_auto_search?: boolean;
  }) =>
    request<EMuleConfig>('/api/v1/settings/emule', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  testEMule: () =>
    request<{ ok: boolean; message: string }>('/api/v1/settings/emule/test', { method: 'POST' }),
  listIndexers: () => request<{ indexers: IndexerInfo[] }>('/api/v1/indexers'),
  createIndexer: (payload: {
    name: string;
    protocol: 'torznab' | 'newznab';
    url: string;
    api_key?: string;
    categories?: string;
  }) =>
    request<IndexerInfo>('/api/v1/indexers', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteIndexer: (id: string) =>
    request<void>(`/api/v1/indexers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  searchReleases: (
    query: string,
    opts?:
      | string
      | {
          seriesId?: string;
          issueId?: string;
          issueNumber?: string;
          smart?: boolean;
        },
  ) => {
    const qs = new URLSearchParams();
    if (query) qs.set('query', query);
    if (typeof opts === 'string') {
      if (opts) qs.set('issue_number', opts);
    } else if (opts) {
      if (opts.seriesId) qs.set('series_id', opts.seriesId);
      if (opts.issueId) qs.set('issue_id', opts.issueId);
      if (opts.issueNumber) qs.set('issue_number', opts.issueNumber);
      if (opts.smart) qs.set('smart', 'true');
    }
    return request<{ releases: ReleaseItem[]; queries?: SearchQueryInfo[] }>(
      `/api/v1/releases/search?${qs.toString()}`,
    );
  },
  grabRelease: (payload: {
    series_id?: string;
    issue_id?: string;
    guid?: string;
    title: string;
    indexer?: string;
    protocol: 'torrent' | 'usenet' | 'ddl' | 'ed2k';
    download_url: string;
    size_bytes?: number;
  }) =>
    request<{ ok: boolean; message: string }>('/api/v1/releases/grab', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  cancelDirectDownload: (id: string) =>
    request<{ ok: boolean; message: string }>(
      `/api/v1/queue/direct/${encodeURIComponent(id)}/cancel`,
      { method: 'POST' },
    ),
  retryDirectDownload: (id: string) =>
    request<{ ok: boolean; message: string }>(
      `/api/v1/queue/direct/${encodeURIComponent(id)}/retry`,
      { method: 'POST' },
    ),
  removeDirectDownload: (id: string, deleteFiles = false) =>
    request<void>(
      `/api/v1/queue/direct/${encodeURIComponent(id)}${deleteFiles ? '?delete_files=true' : ''}`,
      { method: 'DELETE' },
    ),
  listDownloadClients: () => request<{ clients: DownloadClientInfo[] }>('/api/v1/download-clients'),
  createDownloadClient: (payload: {
    name: string;
    client_type: 'qbittorrent' | 'sabnzbd' | 'nzbget' | 'amule';
    url: string;
    username?: string;
    password?: string;
    api_key?: string;
    category?: string;
    post_import_category?: string;
    remove_completed?: boolean;
    post_import_action?: 'clear_completed' | 'delete' | 'keep' | '';
    priority?: number;
    enabled: boolean;
  }) =>
    request<DownloadClientInfo>('/api/v1/download-clients', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateDownloadClient: (
    id: string,
    payload: {
      name: string;
      url: string;
      username?: string;
      password?: string;
      api_key?: string;
      category?: string;
      post_import_category?: string;
      remove_completed?: boolean;
      post_import_action?: 'clear_completed' | 'delete' | 'keep' | '';
      priority?: number;
      enabled: boolean;
    },
  ) =>
    request<DownloadClientInfo>(`/api/v1/download-clients/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteDownloadClient: (id: string) =>
    request<void>(`/api/v1/download-clients/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  testDownloadClient: (id: string) =>
    request<{ ok: boolean; message: string }>(
      `/api/v1/download-clients/${encodeURIComponent(id)}/test`,
      { method: 'POST' },
    ),
  listQueue: () => request<{ items: QueueItem[]; watcher?: QueueWatcherStatus }>('/api/v1/queue'),
  inspectDownload: (payload: { client_id?: string; title?: string; save_path: string }) =>
    request<ImportInspection>('/api/v1/import/inspect', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  executeManualImport: (payload: {
    release_title?: string;
    client_id?: string;
    download_id?: string;
    apply_post_import?: boolean;
    items: ManualImportItem[];
  }) =>
    request<ManualImportResult>('/api/v1/import/manual', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // Phase 5: Calendar, Automation & Notifications
  listCalendar: (start: string, end: string) =>
    request<{ items: CalendarItem[] }>(
      `/api/v1/calendar?start=${encodeURIComponent(start)}&end=${encodeURIComponent(end)}`,
    ),
  listWanted: (params?: {
    release_filter?: 'released' | 'upcoming' | 'all';
    root_folder_id?: string;
    media_type?: string;
    issue_type?: string;
    search?: string;
    sort?: 'release_date_desc' | 'release_date_asc' | 'series_asc';
  }) => {
    const qs = new URLSearchParams();
    if (params?.release_filter) qs.set('release_filter', params.release_filter);
    if (params?.root_folder_id && params.root_folder_id !== 'all') {
      qs.set('root_folder_id', params.root_folder_id);
    }
    if (params?.media_type && params.media_type !== 'all') qs.set('media_type', params.media_type);
    if (params?.issue_type && params.issue_type !== 'all') qs.set('issue_type', params.issue_type);
    if (params?.search) qs.set('search', params.search);
    if (params?.sort) qs.set('sort', params.sort);
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<WantedListResponse>(`/api/v1/wanted${suffix}`);
  },
  listTasks: () => request<{ items: ScheduledTask[] }>('/api/v1/automation/tasks'),
  updateTask: (id: string, payload: { enabled: boolean; interval_minutes: number }) =>
    request<ScheduledTask>(`/api/v1/automation/tasks/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  runTaskNow: (id: string) =>
    request<ScheduledTask>(`/api/v1/automation/tasks/${encodeURIComponent(id)}/run`, {
      method: 'POST',
    }),
  getRSSSettings: () => request<RSSSyncSettings>('/api/v1/automation/rss/settings'),
  updateRSSSettings: (payload: { pack_policy: RSSPackPolicy; min_seeders: number }) =>
    request<RSSSyncSettings>('/api/v1/automation/rss/settings', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  previewRSSSync: (payload?: { pack_policy?: RSSPackPolicy; min_seeders?: number }) =>
    request<RSSSyncResult>('/api/v1/automation/rss/preview', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    }),
  listPathMappings: () => request<{ items: RemotePathMapping[] }>('/api/v1/automation/mappings'),
  createPathMapping: (payload: { client_id: string; remote_path: string; local_path: string }) =>
    request<RemotePathMapping>('/api/v1/automation/mappings', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deletePathMapping: (id: string) =>
    request<void>(`/api/v1/automation/mappings/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listNotifications: () => request<{ items: NotificationChannel[] }>('/api/v1/notifications'),
  createNotification: (payload: NotificationChannelInput) =>
    request<NotificationChannel>('/api/v1/notifications', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateNotification: (id: string, payload: NotificationChannelInput) =>
    request<NotificationChannel>(`/api/v1/notifications/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteNotification: (id: string) =>
    request<void>(`/api/v1/notifications/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  testNotification: (id: string) =>
    request<{ ok: boolean; message: string }>(
      `/api/v1/notifications/${encodeURIComponent(id)}/test`,
      { method: 'POST' },
    ),
};

export interface CalendarItem {
  issue_id: string;
  series_id: string;
  series_title: string;
  issue_number: string;
  issue_title: string;
  release_date: string;
  status: string;
  monitored: boolean;
  has_file: boolean;
}

export interface WantedIssue {
  issue_id: string;
  series_id: string;
  series_title: string;
  media_type: 'bd' | 'comic' | 'manga' | string;
  root_folder_id: string;
  root_folder_name: string;
  issue_number: string;
  sort_order: number;
  issue_title: string;
  issue_type: 'volume' | 'issue' | 'special' | 'omnibus' | 'oneshot' | string;
  release_date: string;
  status: string;
  upcoming: boolean;
}

export interface WantedCounts {
  released: number;
  upcoming: number;
  total: number;
  series_count: number;
}

export interface WantedListResponse {
  items: WantedIssue[];
  counts: WantedCounts;
}

export interface ScheduledTask {
  id: string;
  name: string;
  description: string;
  enabled: boolean;
  interval_minutes: number;
  last_run_at?: string;
  last_status: string;
  last_message: string;
}

export type RSSPackPolicy = 'skip' | 'majority' | 'any_wanted';

export interface RSSSyncSettings {
  pack_policy: RSSPackPolicy;
  min_seeders: number;
  updated_at?: string;
}

export interface RSSSyncItemDecision {
  guid: string;
  title: string;
  indexer: string;
  protocol: string;
  download_url: string;
  size_bytes: number;
  seeders: number;
  publish_date: string;
  parsed: ReleaseItem['parsed'];
  series_id?: string;
  series_title?: string;
  series_language?: string;
  issue_id?: string;
  target_label?: string;
  decision: 'grab' | 'skip' | 'unmatched';
  reason: string;
  grabbed?: boolean;
}

export interface RSSSyncResult {
  dry_run: boolean;
  settings: RSSSyncSettings;
  scanned_count: number;
  grab_count: number;
  skipped_count: number;
  unmatched_count: number;
  items: RSSSyncItemDecision[];
}

export interface RemotePathMapping {
  id: string;
  client_id: string;
  client_name: string;
  remote_path: string;
  local_path: string;
  created_at: string;
}

export type NotificationCoverStyle = 'thumbnail' | 'large' | 'none';

export interface NotificationChannelInput {
  name: string;
  provider: 'discord' | 'gotify' | 'webhook';
  url: string;
  token?: string;
  username?: string;
  avatar_url?: string;
  cover_style?: NotificationCoverStyle;
  on_grab: boolean;
  on_import: boolean;
  on_new_issue: boolean;
  on_error: boolean;
  enabled: boolean;
}

export interface NotificationChannel {
  id: string;
  name: string;
  provider: 'discord' | 'gotify' | 'webhook';
  url: string;
  has_token: boolean;
  username: string;
  avatar_url: string;
  cover_style: NotificationCoverStyle;
  on_grab: boolean;
  on_import: boolean;
  on_new_issue: boolean;
  on_error: boolean;
  enabled: boolean;
  created_at: string;
}

const MANGADEX_COVER_RE =
  /^https:\/\/uploads\.mangadex\.org\/covers\/([0-9a-fA-F-]{36})\/([a-zA-Z0-9._-]+)$/;

/**
 * Resolves a cover URL for browser <img> rendering.
 * MangaDex blocks direct browser hotlinking on uploads.mangadex.org, so those URLs
 * are transparently routed through Guttarr's authenticated cover proxy.
 */
export function resolveCoverURL(raw?: string | null): string {
  const url = (raw ?? '').trim();
  if (!url) return '';
  const m = MANGADEX_COVER_RE.exec(url);
  if (m) {
    return `/api/v1/metadata/cover/mangadex/${encodeURIComponent(m[1])}/${encodeURIComponent(m[2])}`;
  }
  return url;
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const exp = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / 1024 ** exp;
  return `${val.toFixed(val >= 100 ? 0 : 1)} ${units[exp]}`;
}

export type BulkAction =
  | 'refresh_series'
  | 'refresh_books'
  | 'sync_comicinfo'
  | 'rename'
  | 'convert';

export interface BulkOptions {
  only_monitored?: boolean;
  only_downloaded?: boolean;
  skip_mode?: 'never' | '30d' | 'force';
  exclude_extras?: boolean;
  sync_comicinfo_after?: boolean;
  max_items?: number;
  skip_up_to_date?: boolean;
  rename_folders?: boolean;
  rename_files?: boolean;
  convert_cbr?: boolean;
  convert_pdf?: boolean;
  embed_comicinfo_after?: boolean;
}

export interface SeriesBulkStatus {
  series_id: string;
  unenriched_count: number;
  outdated_comicinfo_count: number;
  needs_rename_count: number;
  folder_needs_rename: boolean;
  convertible_count: number;
}

export interface BulkPreviewRequest {
  action: BulkAction;
  series_ids?: string[];
  issue_ids?: string[];
  options: BulkOptions;
}

export interface BulkRunRequest extends BulkPreviewRequest {
  excluded_keys?: string[];
}

export interface BulkPreviewItem {
  key: string;
  kind: 'series' | 'issue' | 'file' | 'folder';
  series_id: string;
  issue_id?: string;
  book_file_id?: string;
  label: string;
  detail: string;
  provider?: string;
  skip_reason?: string;
}

export interface BulkPreviewGroup {
  series_id: string;
  series_title: string;
  provider: string;
  eligible_count: number;
  skipped_count: number;
  items: BulkPreviewItem[];
}

export interface ProviderLoadEstimate {
  provider: string;
  display_name: string;
  requests: number;
  rate_limit_rpm: number;
  estimated_seconds: number;
}

export interface BulkPreviewResponse {
  action: BulkAction;
  groups: BulkPreviewGroup[];
  total_eligible: number;
  total_skipped: number;
  provider_load: ProviderLoadEstimate[];
  total_estimated_seconds: number;
  active_bulk_job_id?: string;
}

export interface BulkRunResponse {
  job_id: string;
  action: BulkAction;
  total: number;
  skipped: number;
}

export interface BackgroundJob {
  id: string;
  kind: string;
  label: string;
  status: 'running' | 'completed' | 'failed' | 'cancelled';
  current: number;
  total: number;
  processed: number;
  skipped: number;
  error_count: number;
  errors?: string[];
  cancellable: boolean;
  message: string;
  started_at: string;
  finished_at?: string;
}
