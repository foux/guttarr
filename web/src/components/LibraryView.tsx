import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import {
  api,
  resolveCoverURL,
  type BackgroundJob,
  type BulkAction,
  type RootFolder,
  type Series,
  type SeriesBulkStatus,
} from '../lib/api';
import { routeToPath } from '../lib/router';
import { BulkActionModal } from './BulkActionModal';

interface LibraryViewProps {
  isAdmin: boolean;
  onSelectSeries: (seriesId: string) => void;
  onAddSeries: () => void;
  onImportExisting: () => void;
}

type ViewMode = 'posters' | 'table' | 'compact';
type SortKey = 'title' | 'year' | 'missing' | 'progress';
type SortDir = 'asc' | 'desc';

type StateFilter =
  | 'all'
  | 'missing'
  | 'monitored'
  | 'continuing'
  | 'ended'
  | 'has_files'
  | 'has_unmatched'
  | 'needs_comicinfo'
  | 'needs_rename'
  | 'needs_convert'
  | 'unenriched';

const VIEW_MODE_KEY = 'guttarr.library.viewMode';
const SORT_KEY = 'guttarr.library.sort';
const FILTERS_KEY = 'guttarr.library.filters';

const VALID_MEDIA_TYPES = new Set(['all', 'bd', 'comic', 'manga']);
const ADMIN_STATE_FILTERS = new Set<StateFilter>([
  'needs_comicinfo',
  'needs_rename',
  'needs_convert',
  'unenriched',
]);
const VALID_STATE_FILTERS = new Set<StateFilter>([
  'all',
  'missing',
  'monitored',
  'continuing',
  'ended',
  'has_files',
  'has_unmatched',
  'needs_comicinfo',
  'needs_rename',
  'needs_convert',
  'unenriched',
]);

interface SavedFilters {
  rootFilter: string;
  mediaType: string;
  providerFilter: string;
  stateFilter: StateFilter;
}

function loadSavedFilters(isAdmin: boolean): SavedFilters {
  const defaults: SavedFilters = {
    rootFilter: 'all',
    mediaType: 'all',
    providerFilter: 'all',
    stateFilter: 'all',
  };
  try {
    const raw = localStorage.getItem(FILTERS_KEY);
    if (!raw) return defaults;
    const parsed = JSON.parse(raw) as Partial<Record<keyof SavedFilters, unknown>>;
    const rootFilter =
      typeof parsed.rootFilter === 'string' && parsed.rootFilter.trim() !== ''
        ? parsed.rootFilter
        : 'all';
    const mediaType =
      typeof parsed.mediaType === 'string' && VALID_MEDIA_TYPES.has(parsed.mediaType)
        ? parsed.mediaType
        : 'all';
    const providerFilter =
      typeof parsed.providerFilter === 'string' && parsed.providerFilter.trim() !== ''
        ? parsed.providerFilter
        : 'all';
    const rawState = parsed.stateFilter as StateFilter;
    const stateFilter =
      typeof parsed.stateFilter === 'string' &&
      VALID_STATE_FILTERS.has(rawState) &&
      (isAdmin || !ADMIN_STATE_FILTERS.has(rawState))
        ? rawState
        : 'all';
    return { rootFilter, mediaType, providerFilter, stateFilter };
  } catch {
    return defaults;
  }
}

const STATE_LABELS: Record<Exclude<StateFilter, 'all'>, string> = {
  missing: 'Missing issues',
  monitored: 'Monitored only',
  continuing: 'Continuing',
  ended: 'Ended',
  has_files: 'Has files',
  has_unmatched: 'Has unmatched files',
  needs_comicinfo: 'Outdated ComicInfo',
  needs_rename: 'Needs rename',
  needs_convert: 'Has CBR/PDF',
  unenriched: 'Unenriched books',
};

function loadSavedViewMode(): ViewMode {
  try {
    const v = localStorage.getItem(VIEW_MODE_KEY);
    if (v === 'posters' || v === 'table' || v === 'compact') return v;
  } catch {
    // Ignore storage errors.
  }
  return 'posters';
}

function loadSavedSort(): { key: SortKey; dir: SortDir } {
  try {
    const raw = localStorage.getItem(SORT_KEY);
    if (raw) {
      const [k, d] = raw.split(':');
      if (
        (k === 'title' || k === 'year' || k === 'missing' || k === 'progress') &&
        (d === 'asc' || d === 'desc')
      ) {
        return { key: k, dir: d };
      }
    }
  } catch {
    // Ignore storage errors.
  }
  return { key: 'title', dir: 'asc' };
}

function mediaBadgeClass(mediaType: string): string {
  switch (mediaType) {
    case 'manga':
      return 'bg-purple-500/15 text-purple-300';
    case 'comic':
      return 'bg-sky-500/15 text-sky-300';
    default:
      return 'bg-amber-500/15 text-amber-300';
  }
}

function renderSyncBadges(st?: SeriesBulkStatus) {
  if (!st) return null;
  const hasAny =
    st.unenriched_count > 0 ||
    st.outdated_comicinfo_count > 0 ||
    st.needs_rename_count > 0 ||
    st.convertible_count > 0;
  if (!hasAny) {
    return <span className="font-mono text-[10px] text-zinc-500">All synced ✓</span>;
  }
  return (
    <>
      {st.unenriched_count > 0 && (
        <span
          title="Books on disk not enriched"
          className="rounded-full bg-sky-500/15 px-1.5 py-0.5 font-mono text-[10px] text-sky-300"
        >
          📖 {st.unenriched_count}
        </span>
      )}
      {st.outdated_comicinfo_count > 0 && (
        <span
          title="Outdated ComicInfo.xml"
          className="rounded-full bg-emerald-500/15 px-1.5 py-0.5 font-mono text-[10px] text-emerald-300"
        >
          🏷️ {st.outdated_comicinfo_count}
        </span>
      )}
      {st.needs_rename_count > 0 && (
        <span
          title="Pending file/folder renames"
          className="rounded-full bg-amber-500/15 px-1.5 py-0.5 font-mono text-[10px] text-amber-300"
        >
          ✏️ {st.needs_rename_count}
        </span>
      )}
      {st.convertible_count > 0 && (
        <span
          title="CBR/PDF convertible to CBZ"
          className="rounded-full bg-purple-500/15 px-1.5 py-0.5 font-mono text-[10px] text-purple-300"
        >
          📦 {st.convertible_count}
        </span>
      )}
    </>
  );
}

export function LibraryView({
  isAdmin,
  onSelectSeries,
  onAddSeries,
  onImportExisting,
}: LibraryViewProps) {
  const [initialFilters] = useState<SavedFilters>(() => loadSavedFilters(isAdmin));
  const [series, setSeries] = useState<Series[]>([]);
  const [rootFolders, setRootFolders] = useState<RootFolder[]>([]);
  const [rootFilter, setRootFilter] = useState(initialFilters.rootFilter);
  const [mediaType, setMediaType] = useState(initialFilters.mediaType);
  const [providerFilter, setProviderFilter] = useState(initialFilters.providerFilter);
  const [stateFilter, setStateFilter] = useState<StateFilter>(initialFilters.stateFilter);
  const [query, setQuery] = useState('');
  const [viewMode, setViewMode] = useState<ViewMode>(loadSavedViewMode);
  const [sort, setSort] = useState<{ key: SortKey; dir: SortDir }>(loadSavedSort);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [loading, setLoading] = useState(true);
  const [scanning, setScanning] = useState(false);
  const [scanMsg, setScanMsg] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  // Bulk select state
  const [bulkMode, setBulkMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [bulkStatuses, setBulkStatuses] = useState<Record<string, SeriesBulkStatus>>({});
  const [activeBulkJob, setActiveBulkJob] = useState<BackgroundJob | null>(null);
  const [activeModalAction, setActiveModalAction] = useState<BulkAction | null>(null);

  const filterAnchorRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!filtersOpen) return;
    const onPointerDown = (ev: globalThis.MouseEvent) => {
      if (filterAnchorRef.current && !filterAnchorRef.current.contains(ev.target as Node)) {
        setFiltersOpen(false);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setFiltersOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [filtersOpen]);

  const loadData = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [sRes, rfRes] = await Promise.all([
        api.listSeries({ root_folder_id: rootFilter, media_type: mediaType, query }),
        api.listRootFolders(),
      ]);
      setSeries(sRes.series);
      setRootFolders(rfRes.root_folders);
      if (
        rootFilter !== 'all' &&
        !rfRes.root_folders.some((rf) => rf.id === rootFilter)
      ) {
        setRootFilter('all');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load library');
    } finally {
      setLoading(false);
    }
  }, [rootFilter, mediaType, query]);

  const loadBulkStatus = useCallback(async () => {
    if (!isAdmin) return;
    try {
      const res = await api.getBulkLibraryStatus();
      const map: Record<string, SeriesBulkStatus> = {};
      for (const st of res.statuses) {
        map[st.series_id] = st;
      }
      setBulkStatuses(map);
    } catch {
      // Non-fatal: badges simply stay hidden if status endpoint fails.
    }
  }, [isAdmin]);

  useEffect(() => {
    try {
      const payload: SavedFilters = {
        rootFilter,
        mediaType,
        providerFilter,
        stateFilter,
      };
      localStorage.setItem(FILTERS_KEY, JSON.stringify(payload));
    } catch {
      // Ignore storage errors.
    }
  }, [rootFilter, mediaType, providerFilter, stateFilter]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  useEffect(() => {
    const needsBulkData =
      bulkMode ||
      stateFilter === 'needs_comicinfo' ||
      stateFilter === 'needs_rename' ||
      stateFilter === 'needs_convert' ||
      stateFilter === 'unenriched';
    if (needsBulkData) {
      void loadBulkStatus();
    }
  }, [bulkMode, stateFilter, loadBulkStatus]);

  useEffect(() => {
    const onJobUpdate = (ev: Event) => {
      const job = (ev as CustomEvent<BackgroundJob>).detail;
      if (!job || !job.kind.startsWith('bulk-')) return;
      if (job.status === 'running') {
        setActiveBulkJob(job);
      } else {
        setActiveBulkJob((cur) => (cur?.id === job.id ? null : cur));
        void loadData();
        void loadBulkStatus();
      }
    };
    window.addEventListener('guttarr:job-update', onJobUpdate);
    return () => window.removeEventListener('guttarr:job-update', onJobUpdate);
  }, [loadData, loadBulkStatus]);

  function handleChangeViewMode(next: ViewMode) {
    setViewMode(next);
    try {
      localStorage.setItem(VIEW_MODE_KEY, next);
    } catch {
      // Ignore storage errors.
    }
  }

  function handleChangeSort(key: SortKey, dir: SortDir) {
    setSort({ key, dir });
    try {
      localStorage.setItem(SORT_KEY, `${key}:${dir}`);
    } catch {
      // Ignore storage errors.
    }
  }

  function handleColumnSort(key: SortKey) {
    if (sort.key === key) {
      handleChangeSort(key, sort.dir === 'asc' ? 'desc' : 'asc');
    } else {
      handleChangeSort(key, key === 'title' ? 'asc' : 'desc');
    }
  }

  function resetFilters() {
    setRootFilter('all');
    setMediaType('all');
    setProviderFilter('all');
    setStateFilter('all');
  }

  const visibleSeries = useMemo(() => {
    const filtered = series.filter((s) => {
      if (providerFilter !== 'all' && s.primary_metadata_provider !== providerFilter) {
        return false;
      }
      const st = bulkStatuses[s.id];
      switch (stateFilter) {
        case 'missing':
          return s.total_count > s.have_count;
        case 'monitored':
          return s.monitored;
        case 'continuing':
          return s.status === 'continuing';
        case 'ended':
          return s.status === 'ended';
        case 'has_files':
          return s.have_count > 0;
        case 'has_unmatched':
          return (s.unmatched_file_count ?? 0) > 0;
        case 'needs_comicinfo':
          return Boolean(st && st.outdated_comicinfo_count > 0);
        case 'needs_rename':
          return Boolean(st && st.needs_rename_count > 0);
        case 'needs_convert':
          return Boolean(st && st.convertible_count > 0);
        case 'unenriched':
          return Boolean(st && st.unenriched_count > 0);
        default:
          return true;
      }
    });

    const dir = sort.dir === 'asc' ? 1 : -1;
    return [...filtered].sort((a, b) => {
      switch (sort.key) {
        case 'year': {
          const diff = (a.start_year || 0) - (b.start_year || 0);
          if (diff !== 0) return diff * dir;
          return a.title.localeCompare(b.title);
        }
        case 'missing': {
          const ma = Math.max(0, a.total_count - a.have_count);
          const mb = Math.max(0, b.total_count - b.have_count);
          if (ma !== mb) return (ma - mb) * dir;
          return a.title.localeCompare(b.title);
        }
        case 'progress': {
          const pa = a.total_count > 0 ? a.have_count / a.total_count : 0;
          const pb = b.total_count > 0 ? b.have_count / b.total_count : 0;
          if (pa !== pb) return (pa - pb) * dir;
          return a.title.localeCompare(b.title);
        }
        case 'title':
        default:
          return (a.sort_title || a.title).localeCompare(b.sort_title || b.title) * dir;
      }
    });
  }, [series, providerFilter, stateFilter, bulkStatuses, sort]);

  const activeFilterChips = useMemo(() => {
    const chips: Array<{ key: string; label: string; clear: () => void }> = [];
    if (mediaType !== 'all') {
      chips.push({
        key: 'media',
        label: `Media: ${mediaType.toUpperCase()}`,
        clear: () => setMediaType('all'),
      });
    }
    if (rootFilter !== 'all') {
      const rfName = rootFolders.find((rf) => rf.id === rootFilter)?.name || rootFilter;
      chips.push({
        key: 'root',
        label: `Root: ${rfName}`,
        clear: () => setRootFilter('all'),
      });
    }
    if (providerFilter !== 'all') {
      chips.push({
        key: 'provider',
        label: `Provider: ${providerFilter}`,
        clear: () => setProviderFilter('all'),
      });
    }
    if (stateFilter !== 'all') {
      chips.push({
        key: 'state',
        label: `State: ${STATE_LABELS[stateFilter]}`,
        clear: () => setStateFilter('all'),
      });
    }
    return chips;
  }, [mediaType, rootFilter, rootFolders, providerFilter, stateFilter]);

  async function handleScanAll() {
    setScanning(true);
    setScanMsg(null);
    setError(null);
    try {
      const res = await api.scanLibrary();
      setScanMsg(
        `Scanned ${res.series_scanned} series: ${res.files_found} files found, ${res.files_matched} matched.`,
      );
      await loadData();
      if (bulkMode) await loadBulkStatus();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Disk scan failed');
    } finally {
      setScanning(false);
    }
  }

  function toggleCardSelection(seriesId: string) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(seriesId)) next.delete(seriesId);
      else next.add(seriesId);
      return next;
    });
  }

  function selectAllVisible() {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      for (const s of visibleSeries) next.add(s.id);
      return next;
    });
  }

  function invertVisible() {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      for (const s of visibleSeries) {
        if (next.has(s.id)) next.delete(s.id);
        else next.add(s.id);
      }
      return next;
    });
  }

  function clearSelection() {
    setSelectedIds(new Set());
  }

  function handleSeriesItemClick(e: MouseEvent<HTMLElement>, seriesId: string) {
    if (bulkMode) {
      e.preventDefault();
      toggleCardSelection(seriesId);
      return;
    }
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
      return;
    }
    e.preventDefault();
    onSelectSeries(seriesId);
  }

  const totalHave = visibleSeries.reduce((acc, s) => acc + s.have_count, 0);
  const totalIssues = visibleSeries.reduce((acc, s) => acc + s.total_count, 0);
  const unmatchedSeriesCount = useMemo(
    () => series.filter((s) => (s.unmatched_file_count ?? 0) > 0).length,
    [series],
  );
  const showStickyBar = isAdmin && bulkMode && selectedIds.size > 0;
  const selectedSeriesIdList = useMemo(() => Array.from(selectedIds), [selectedIds]);
  const allVisibleSelected =
    visibleSeries.length > 0 && visibleSeries.every((s) => selectedIds.has(s.id));

  const sortSelectValue = `${sort.key}:${sort.dir}`;

  return (
    <div className={`w-full space-y-5 ${showStickyBar ? 'pb-24' : ''}`}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Library</h1>
          <p className="mt-1 text-xs text-zinc-400">
            {visibleSeries.length} series · {totalHave} / {totalIssues} issues on disk
          </p>
        </div>
        {isAdmin && (
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => {
                setBulkMode((prev) => {
                  const next = !prev;
                  if (!next) setSelectedIds(new Set());
                  return next;
                });
              }}
              className={`cursor-pointer rounded-xl border px-3.5 py-2 text-xs font-semibold transition ${
                bulkMode
                  ? 'border-amber-500/50 bg-amber-500/15 text-amber-300 hover:bg-amber-500/25'
                  : 'border-zinc-700 bg-zinc-800 text-zinc-200 hover:bg-zinc-700'
              }`}
            >
              {bulkMode ? '☑ Exit Bulk Mode' : '☐ Bulk Select'}
            </button>
            <button
              type="button"
              onClick={onImportExisting}
              className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
            >
              Import Existing
            </button>
            <button
              type="button"
              disabled={scanning}
              onClick={() => void handleScanAll()}
              className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
            >
              {scanning ? 'Scanning…' : 'Scan Disk'}
            </button>
            <button
              type="button"
              onClick={onAddSeries}
              className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
            >
              + Add Series
            </button>
          </div>
        )}
      </div>

      {activeBulkJob && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/35 bg-amber-500/10 px-4 py-2.5 text-xs text-amber-200">
          <div className="flex items-center gap-2">
            <span className="inline-block h-2 w-2 animate-pulse rounded-full bg-amber-400" />
            <span className="font-semibold">{activeBulkJob.label}</span>
            <span className="font-mono text-amber-300/90">
              {activeBulkJob.current}/{activeBulkJob.total} · {activeBulkJob.message}
            </span>
          </div>
          {activeBulkJob.cancellable && (
            <button
              type="button"
              onClick={() => void api.cancelJob(activeBulkJob.id)}
              className="cursor-pointer rounded-lg border border-red-500/40 bg-red-500/15 px-2.5 py-1 text-[11px] font-medium text-red-200 hover:bg-red-500/25"
            >
              Cancel Job
            </button>
          )}
        </div>
      )}

      {scanMsg && (
        <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-300">
          {scanMsg}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-red-500/30 bg-red-500/10 px-4 py-2.5 text-xs text-red-300">
          {error}
        </div>
      )}

      {/* Sleek Single-Row Toolbar: Search + Unified Filters Popover + Sort + View Switcher */}
      <div className="space-y-2.5 border-b border-zinc-800 pb-3">
        <div className="flex flex-wrap items-center gap-2">
          <input
            type="search"
            aria-label="Filter series"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Filter series..."
            className="min-w-[180px] flex-1 rounded-xl border border-zinc-700 bg-zinc-900 px-3 py-1.5 text-xs text-white focus:border-amber-500 focus:outline-none"
          />

          {/* Unified Filters Popover */}
          <div ref={filterAnchorRef} className="relative">
            <button
              type="button"
              aria-expanded={filtersOpen}
              aria-haspopup="dialog"
              onClick={() => setFiltersOpen((prev) => !prev)}
              className={`cursor-pointer rounded-xl border px-3 py-1.5 text-xs font-medium transition ${
                activeFilterChips.length > 0 || filtersOpen
                  ? 'border-amber-500/50 bg-amber-500/15 text-amber-200 hover:bg-amber-500/25'
                  : 'border-zinc-700 bg-zinc-900 text-zinc-200 hover:bg-zinc-800'
              }`}
            >
              🎛 Filters{activeFilterChips.length > 0 ? ` (${activeFilterChips.length})` : ''}
            </button>

            {filtersOpen && (
              <div
                role="dialog"
                aria-label="Filter Library"
                className="absolute left-0 top-full z-40 mt-2 w-80 max-w-[calc(100vw-2rem)] space-y-3 rounded-2xl border border-zinc-700 bg-zinc-900 p-4 shadow-2xl sm:left-auto sm:right-0"
              >
                <div className="flex items-center justify-between">
                  <span className="text-xs font-semibold text-white">Filter Library</span>
                  {activeFilterChips.length > 0 && (
                    <button
                      type="button"
                      onClick={resetFilters}
                      className="cursor-pointer text-[11px] text-amber-300 underline hover:text-amber-200"
                    >
                      Reset all
                    </button>
                  )}
                </div>

                <div className="space-y-1">
                  <span className="block text-[10px] font-semibold uppercase tracking-wider text-zinc-400">
                    Media Type
                  </span>
                  <div className="flex items-center rounded-lg border border-zinc-700 bg-zinc-950 p-0.5 text-xs">
                    {(['all', 'bd', 'comic', 'manga'] as const).map((t) => (
                      <button
                        key={t}
                        type="button"
                        onClick={() => setMediaType(t)}
                        className={`flex-1 cursor-pointer rounded-md px-2 py-1 uppercase transition ${
                          mediaType === t
                            ? 'bg-amber-500 font-semibold text-zinc-950'
                            : 'text-zinc-400 hover:text-white'
                        }`}
                      >
                        {t}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="space-y-1">
                  <label
                    htmlFor="lib-filter-rf"
                    className="block text-[10px] font-semibold uppercase tracking-wider text-zinc-400"
                  >
                    Root Folder
                  </label>
                  <select
                    id="lib-filter-rf"
                    aria-label="Filter by Root Folder"
                    value={rootFilter}
                    onChange={(e) => setRootFilter(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-white focus:border-amber-500 focus:outline-none"
                  >
                    <option value="all">All Root Folders</option>
                    {rootFolders.map((rf) => (
                      <option key={rf.id} value={rf.id}>
                        {rf.name}
                      </option>
                    ))}
                  </select>
                </div>

                <div className="space-y-1">
                  <label
                    htmlFor="lib-filter-provider"
                    className="block text-[10px] font-semibold uppercase tracking-wider text-zinc-400"
                  >
                    Metadata Provider
                  </label>
                  <select
                    id="lib-filter-provider"
                    aria-label="Filter by Provider"
                    value={providerFilter}
                    onChange={(e) => setProviderFilter(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-white focus:border-amber-500 focus:outline-none"
                  >
                    <option value="all">All Providers</option>
                    {Array.from(
                      new Set([
                        ...series.map((s) => s.primary_metadata_provider).filter(Boolean),
                        ...(providerFilter !== 'all' ? [providerFilter] : []),
                      ]),
                    )
                      .sort()
                      .map((pid) => (
                        <option key={pid} value={pid}>
                          {pid === 'bedetheque'
                            ? 'Bedetheque'
                            : pid === 'comicvine'
                              ? 'Comic Vine'
                              : pid === 'metron'
                                ? 'Metron'
                                : pid === 'mangadex'
                                  ? 'MangaDex'
                                  : pid}
                        </option>
                      ))}
                  </select>
                </div>

                <div className="space-y-1">
                  <label
                    htmlFor="lib-filter-state"
                    className="block text-[10px] font-semibold uppercase tracking-wider text-zinc-400"
                  >
                    State
                  </label>
                  <select
                    id="lib-filter-state"
                    aria-label="Filter by State"
                    value={stateFilter}
                    onChange={(e) => setStateFilter(e.target.value as StateFilter)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-white focus:border-amber-500 focus:outline-none"
                  >
                    <option value="all">All States</option>
                    <option value="missing">Missing monitored issues</option>
                    <option value="monitored">Monitored only</option>
                    <option value="continuing">Continuing</option>
                    <option value="ended">Ended</option>
                    <option value="has_files">Has files on disk</option>
                    <option value="has_unmatched">Has unmatched files</option>
                    {isAdmin && (
                      <>
                        <option value="needs_comicinfo">Outdated ComicInfo</option>
                        <option value="needs_rename">Needs rename (file/folder)</option>
                        <option value="needs_convert">Has CBR/PDF</option>
                        <option value="unenriched">Has unenriched books</option>
                      </>
                    )}
                  </select>
                </div>
              </div>
            )}
          </div>

          {unmatchedSeriesCount > 0 && (
            <button
              type="button"
              aria-pressed={stateFilter === 'has_unmatched'}
              onClick={() =>
                setStateFilter((prev) => (prev === 'has_unmatched' ? 'all' : 'has_unmatched'))
              }
              className={`cursor-pointer rounded-xl border px-3 py-1.5 text-xs font-medium transition ${
                stateFilter === 'has_unmatched'
                  ? 'border-amber-500 bg-amber-500 font-semibold text-zinc-950'
                  : 'border-amber-500/40 bg-amber-500/10 text-amber-300 hover:bg-amber-500/20'
              }`}
            >
              ⚠ Unmatched ({unmatchedSeriesCount})
            </button>
          )}

          {/* Unified Sort */}
          <select
            aria-label="Sort library"
            value={
              ['title:asc', 'title:desc', 'year:desc', 'year:asc', 'missing:desc', 'progress:desc', 'progress:asc'].includes(
                sortSelectValue,
              )
                ? sortSelectValue
                : 'title:asc'
            }
            onChange={(e) => {
              const [k, d] = e.target.value.split(':') as [SortKey, SortDir];
              handleChangeSort(k, d);
            }}
            className="rounded-xl border border-zinc-700 bg-zinc-900 px-2.5 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none"
          >
            <option value="title:asc">Sort: Title (A–Z)</option>
            <option value="title:desc">Sort: Title (Z–A)</option>
            <option value="year:desc">Sort: Year (Newest)</option>
            <option value="year:asc">Sort: Year (Oldest)</option>
            <option value="missing:desc">Sort: Most Missing</option>
            <option value="progress:desc">Sort: Progress (High → Low)</option>
            <option value="progress:asc">Sort: Progress (Low → High)</option>
          </select>

          {/* View Mode Switcher */}
          <div
            role="group"
            aria-label="Library view mode"
            className="inline-flex items-center rounded-xl border border-zinc-700 bg-zinc-900 p-0.5 text-xs"
          >
            {(
              [
                ['posters', '⊞ Posters'],
                ['table', '☰ Table'],
                ['compact', '≡ Compact'],
              ] as const
            ).map(([mode, label]) => (
              <button
                key={mode}
                type="button"
                aria-pressed={viewMode === mode}
                onClick={() => handleChangeViewMode(mode)}
                className={`cursor-pointer rounded-lg px-2.5 py-1 font-medium transition ${
                  viewMode === mode
                    ? 'bg-amber-500 font-semibold text-zinc-950'
                    : 'text-zinc-400 hover:text-white'
                }`}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        {/* Removable active filter chips */}
        {activeFilterChips.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
            {activeFilterChips.map((chip) => (
              <span
                key={chip.key}
                className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 text-amber-200"
              >
                <span>{chip.label}</span>
                <button
                  type="button"
                  aria-label={`Remove ${chip.label}`}
                  onClick={chip.clear}
                  className="cursor-pointer opacity-75 hover:opacity-100"
                >
                  ✕
                </button>
              </span>
            ))}
            {activeFilterChips.length > 1 && (
              <button
                type="button"
                onClick={resetFilters}
                className="cursor-pointer pl-1 text-zinc-400 underline hover:text-white"
              >
                Clear all
              </button>
            )}
          </div>
        )}

        {isAdmin && bulkMode && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/25 bg-amber-500/5 px-3 py-2 text-xs">
            <div className="flex flex-wrap items-center gap-2.5">
              <span className="font-semibold text-amber-300">
                {selectedIds.size} series selected
              </span>
              <span className="text-zinc-600">·</span>
              <button
                type="button"
                onClick={selectAllVisible}
                className="cursor-pointer text-zinc-300 underline decoration-zinc-600 hover:text-white"
              >
                Select all visible
              </button>
              <button
                type="button"
                onClick={invertVisible}
                className="cursor-pointer text-zinc-300 underline decoration-zinc-600 hover:text-white"
              >
                Invert
              </button>
              <button
                type="button"
                onClick={clearSelection}
                className="cursor-pointer text-zinc-400 underline decoration-zinc-700 hover:text-white"
              >
                Clear
              </button>
            </div>
            <span className="text-[11px] text-zinc-400">
              Click items to include/exclude · refine per book inside the Dry-Run modal
            </span>
          </div>
        )}
      </div>

      {/* Content */}
      {loading ? (
        <p className="text-sm text-zinc-500">Loading series…</p>
      ) : visibleSeries.length === 0 ? (
        <div className="space-y-2 rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 p-10 text-center">
          <p className="text-sm font-medium text-zinc-300">
            {series.length === 0 ? 'No series in your library yet' : 'No series match these filters'}
          </p>
          <p className="text-xs text-zinc-500">
            {series.length === 0
              ? 'Search Bedetheque or Comic Vine to add your first BD, Comic, or Manga series.'
              : 'Adjust or clear the filters above to see more series.'}
          </p>
          {isAdmin && series.length === 0 && (
            <button
              type="button"
              onClick={onAddSeries}
              className="mt-2 cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
            >
              + Add Your First Series
            </button>
          )}
        </div>
      ) : viewMode === 'posters' ? (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-[repeat(auto-fill,minmax(185px,1fr))]">
          {visibleSeries.map((s) => {
            const pct = s.total_count > 0 ? Math.round((s.have_count / s.total_count) * 100) : 0;
            const complete = s.total_count > 0 && s.have_count >= s.total_count;
            const selected = bulkMode && selectedIds.has(s.id);
            const st = bulkStatuses[s.id];

            return (
              <a
                key={s.id}
                href={routeToPath({ section: 'series-detail', seriesId: s.id })}
                onClick={(e) => handleSeriesItemClick(e, s.id)}
                className={`group flex cursor-pointer flex-col overflow-hidden rounded-xl border text-left transition ${
                  selected
                    ? 'border-amber-500 bg-zinc-900 ring-2 ring-amber-500/35'
                    : 'border-zinc-800 bg-zinc-900/80 hover:border-amber-500/70'
                }`}
              >
                <div className="relative flex h-44 w-full flex-col justify-between bg-zinc-800/80 p-3">
                  {s.cover_url && (
                    <img
                      src={resolveCoverURL(s.cover_url)}
                      alt={s.title}
                      className="absolute inset-0 h-full w-full object-cover opacity-55 transition group-hover:opacity-75"
                    />
                  )}
                  <div className="relative z-10 flex items-center justify-between gap-1 text-[10px]">
                    <div className="flex items-center gap-1.5">
                      {bulkMode && (
                        <span
                          aria-hidden="true"
                          className={`flex h-5 w-5 items-center justify-center rounded-md border text-xs font-bold ${
                            selected
                              ? 'border-amber-400 bg-amber-500 text-zinc-950'
                              : 'border-zinc-500 bg-zinc-950/80 text-transparent'
                          }`}
                        >
                          ✓
                        </span>
                      )}
                      <span className="rounded bg-zinc-950/80 px-1.5 py-0.5 font-mono uppercase text-amber-400">
                        {s.media_type}
                      </span>
                      {s.is_one_shot && (
                        <span className="rounded bg-violet-500/85 px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase text-white">
                          One-Shot
                        </span>
                      )}
                    </div>
                    <span className="rounded bg-zinc-950/80 px-1.5 py-0.5 font-mono text-zinc-300">
                      {s.primary_metadata_provider}
                    </span>
                  </div>
                  <div className="relative z-10 rounded bg-zinc-950/75 px-2 py-1 text-sm font-bold leading-tight text-white">
                    {s.title}
                  </div>
                </div>
                <div className="w-full space-y-1.5 p-2.5 text-xs">
                  <div className="truncate text-zinc-400">
                    {s.publisher || s.root_folder_name}
                    {s.start_year > 0 ? ` · ${s.start_year}` : ''}
                  </div>
                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                    <div
                      className={`h-full ${complete ? 'bg-emerald-400' : 'bg-amber-500'}`}
                      style={{ width: `${pct}%` }}
                    />
                  </div>
                  <div className="flex justify-between font-mono text-[11px]">
                    <span className="text-zinc-200">
                      {s.have_count}/{s.total_count}
                    </span>
                    <span className="capitalize text-zinc-500">{s.status}</span>
                  </div>
                  {(s.unmatched_file_count ?? 0) > 0 && (
                    <div className="pt-0.5">
                      <span
                        title={`${s.unmatched_file_count} unmatched file(s) on disk`}
                        className="inline-flex items-center gap-1 rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold text-amber-300"
                      >
                        ⚠ {s.unmatched_file_count} unmatched
                      </span>
                    </div>
                  )}
                  {bulkMode && st && (
                    <div className="flex flex-wrap gap-1 border-t border-zinc-800/80 pt-1.5">
                      {renderSyncBadges(st)}
                    </div>
                  )}
                </div>
              </a>
            );
          })}
        </div>
      ) : viewMode === 'table' ? (
        <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 bg-zinc-900 text-zinc-400">
                <tr>
                  {bulkMode && (
                    <th className="w-10 px-4 py-2.5">
                      <input
                        type="checkbox"
                        aria-label="Select all visible series"
                        checked={allVisibleSelected}
                        onChange={(e) =>
                          e.target.checked ? selectAllVisible() : clearSelection()
                        }
                        className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
                      />
                    </th>
                  )}
                  <th className="px-4 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleColumnSort('title')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Series</span>
                      {sort.key === 'title' && (
                        <span className="text-amber-400">{sort.dir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleColumnSort('year')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Year</span>
                      {sort.key === 'year' && (
                        <span className="text-amber-400">{sort.dir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">Media / Provider</th>
                  <th className="px-3 py-2.5">Root Folder</th>
                  <th className="w-44 px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleColumnSort('progress')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Progress</span>
                      {sort.key === 'progress' && (
                        <span className="text-amber-400">{sort.dir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleColumnSort('missing')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Missing</span>
                      {sort.key === 'missing' && (
                        <span className="text-amber-400">{sort.dir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">Status</th>
                  {bulkMode && <th className="px-4 py-2.5">Sync</th>}
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {visibleSeries.map((s) => {
                  const pct =
                    s.total_count > 0 ? Math.round((s.have_count / s.total_count) * 100) : 0;
                  const complete = s.total_count > 0 && s.have_count >= s.total_count;
                  const missing = Math.max(0, s.total_count - s.have_count);
                  const selected = bulkMode && selectedIds.has(s.id);
                  const st = bulkStatuses[s.id];

                  return (
                    <tr
                      key={s.id}
                      onClick={(e) => handleSeriesItemClick(e, s.id)}
                      className={`cursor-pointer transition ${
                        selected ? 'bg-amber-500/8' : 'hover:bg-zinc-800/35'
                      }`}
                    >
                      {bulkMode && (
                        <td className="px-4 py-2.5" onClick={(e) => e.stopPropagation()}>
                          <input
                            type="checkbox"
                            aria-label={`Select ${s.title}`}
                            checked={selected}
                            onChange={() => toggleCardSelection(s.id)}
                            className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
                          />
                        </td>
                      )}
                      <td className="px-4 py-2.5">
                        <div className="flex items-center gap-3">
                          {s.cover_url ? (
                            <img
                              src={resolveCoverURL(s.cover_url)}
                              alt=""
                              className="h-10 w-7 shrink-0 rounded object-cover"
                            />
                          ) : (
                            <div className="flex h-10 w-7 shrink-0 items-center justify-center rounded bg-zinc-800 font-mono text-[10px] font-bold text-zinc-400">
                              {s.title.slice(0, 2).toUpperCase()}
                            </div>
                          )}
                          <div className="min-w-0">
                            <a
                              href={routeToPath({ section: 'series-detail', seriesId: s.id })}
                              onClick={(e) => handleSeriesItemClick(e, s.id)}
                              className="block truncate font-semibold text-white hover:text-amber-300"
                            >
                              {s.title}
                            </a>
                            <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-zinc-500">
                              <span className="truncate">{s.publisher || '—'}</span>
                              {(s.unmatched_file_count ?? 0) > 0 && (
                                <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-amber-300">
                                  ⚠ {s.unmatched_file_count} unmatched
                                </span>
                              )}
                            </div>
                          </div>
                        </div>
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-zinc-400">
                        {s.start_year > 0 ? s.start_year : '—'}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5">
                        <div className="flex items-center gap-1.5">
                          <span
                            className={`rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase ${mediaBadgeClass(s.media_type)}`}
                          >
                            {s.media_type}
                          </span>
                          {s.is_one_shot && (
                            <span className="rounded bg-violet-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase text-violet-300">
                              One-Shot
                            </span>
                          )}
                          <span className="font-mono text-[11px] text-zinc-500">
                            {s.primary_metadata_provider}
                          </span>
                        </div>
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 text-zinc-400">
                        {s.root_folder_name || '—'}
                      </td>
                      <td className="px-3 py-2.5">
                        <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                          <div
                            className={`h-full ${complete ? 'bg-emerald-400' : 'bg-amber-500'}`}
                            style={{ width: `${pct}%` }}
                          />
                        </div>
                        <div className="mt-1 font-mono text-[10px] text-zinc-400">
                          {s.have_count}/{s.total_count} ({pct}%)
                        </div>
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono">
                        {missing > 0 ? (
                          <span className="rounded-full bg-amber-500/15 px-2 py-0.5 text-[11px] font-medium text-amber-300">
                            {missing}
                          </span>
                        ) : (
                          <span className="text-emerald-400">0</span>
                        )}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 capitalize text-zinc-400">
                        {s.status}
                      </td>
                      {bulkMode && (
                        <td className="px-4 py-2.5">
                          <div className="flex flex-wrap gap-1">{renderSyncBadges(st)}</div>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </div>
      ) : (
        /* Compact List View */
        <div className="divide-y divide-zinc-800 overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
          {visibleSeries.map((s) => {
            const pct = s.total_count > 0 ? Math.round((s.have_count / s.total_count) * 100) : 0;
            const complete = s.total_count > 0 && s.have_count >= s.total_count;
            const selected = bulkMode && selectedIds.has(s.id);
            const st = bulkStatuses[s.id];

            return (
              <a
                key={s.id}
                href={routeToPath({ section: 'series-detail', seriesId: s.id })}
                onClick={(e) => handleSeriesItemClick(e, s.id)}
                className={`grid cursor-pointer grid-cols-[auto_1fr_auto] items-center gap-3 px-4 py-2 text-xs transition sm:grid-cols-[auto_minmax(180px,1.8fr)_minmax(110px,0.9fr)_72px_140px_84px_auto] ${
                  selected ? 'bg-amber-500/8' : 'hover:bg-zinc-800/35'
                }`}
              >
                <div
                  onClick={(e) => {
                    if (bulkMode) {
                      e.preventDefault();
                      e.stopPropagation();
                      toggleCardSelection(s.id);
                    }
                  }}
                >
                  {bulkMode ? (
                    <input
                      type="checkbox"
                      aria-label={`Select ${s.title}`}
                      checked={selected}
                      onChange={() => {}}
                      className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
                    />
                  ) : (
                    <span
                      className={`inline-block h-2 w-2 rounded-full ${complete ? 'bg-emerald-400' : 'bg-amber-500'}`}
                    />
                  )}
                </div>

                <div className="flex min-w-0 items-center gap-2">
                  <span className="truncate font-semibold text-white">{s.title}</span>
                  {s.start_year > 0 && (
                    <span className="hidden font-mono text-[11px] text-zinc-500 sm:inline">
                      ({s.start_year})
                    </span>
                  )}
                  {(s.unmatched_file_count ?? 0) > 0 && (
                    <span
                      title={`${s.unmatched_file_count} unmatched file(s) on disk`}
                      className="shrink-0 rounded-full border border-amber-500/35 bg-amber-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-amber-300"
                    >
                      ⚠ {s.unmatched_file_count} unmatched
                    </span>
                  )}
                </div>

                <div className="hidden truncate text-zinc-400 sm:block">
                  {s.publisher || s.root_folder_name || '—'}
                </div>

                <div className="hidden items-center gap-1.5 sm:flex">
                  <span
                    className={`rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase ${mediaBadgeClass(s.media_type)}`}
                  >
                    {s.media_type}
                  </span>
                  {s.is_one_shot && (
                    <span className="rounded bg-violet-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase text-violet-300">
                      One-Shot
                    </span>
                  )}
                </div>

                <div className="flex items-center gap-2">
                  <div className="hidden h-1.5 flex-1 overflow-hidden rounded-full bg-zinc-800 sm:block">
                    <div
                      className={`h-full ${complete ? 'bg-emerald-400' : 'bg-amber-500'}`}
                      style={{ width: `${pct}%` }}
                    />
                  </div>
                  <span className="whitespace-nowrap font-mono text-[11px] text-zinc-200">
                    {s.have_count}/{s.total_count}
                  </span>
                </div>

                <div className="hidden text-right text-[11px] capitalize text-zinc-500 sm:block">
                  {s.status}
                </div>

                <div className="hidden justify-end gap-1 sm:flex">
                  {bulkMode ? (
                    renderSyncBadges(st)
                  ) : (
                    <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                      {s.primary_metadata_provider}
                    </span>
                  )}
                </div>
              </a>
            );
          })}
        </div>
      )}

      {/* Sticky Bottom Bulk Action Bar */}
      {showStickyBar && (
        <div className="fixed inset-x-0 bottom-0 z-40 border-t border-amber-500/35 bg-zinc-900/95 shadow-2xl backdrop-blur md:left-60">
          <div className="flex w-full flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-8">
            <div className="flex items-center gap-2.5 text-xs">
              <span className="rounded-full bg-amber-500 px-2.5 py-0.5 font-mono font-bold text-zinc-950">
                {selectedIds.size}
              </span>
              <span className="font-medium text-white">series selected</span>
              <button
                type="button"
                onClick={clearSelection}
                className="cursor-pointer text-zinc-400 underline hover:text-white"
              >
                Clear
              </button>
            </div>
            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              <button
                type="button"
                onClick={() => setActiveModalAction('refresh_series')}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 font-medium text-zinc-100 hover:border-amber-500/50 hover:bg-zinc-700"
              >
                ↻ Refresh Series
              </button>
              <button
                type="button"
                onClick={() => setActiveModalAction('refresh_books')}
                className="cursor-pointer rounded-lg border border-sky-500/40 bg-sky-500/15 px-3 py-1.5 font-medium text-sky-200 hover:bg-sky-500/25"
              >
                📖 Refresh Books
              </button>
              <button
                type="button"
                onClick={() => setActiveModalAction('sync_comicinfo')}
                className="cursor-pointer rounded-lg border border-emerald-500/40 bg-emerald-500/15 px-3 py-1.5 font-medium text-emerald-200 hover:bg-emerald-500/25"
              >
                🏷️ Sync ComicInfo
              </button>
              <button
                type="button"
                onClick={() => setActiveModalAction('rename')}
                className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-3 py-1.5 font-medium text-amber-200 hover:bg-amber-500/25"
              >
                ✏️ Rename
              </button>
              <button
                type="button"
                onClick={() => setActiveModalAction('convert')}
                className="cursor-pointer rounded-lg border border-purple-500/40 bg-purple-500/15 px-3 py-1.5 font-medium text-purple-200 hover:bg-purple-500/25"
              >
                📦 Convert to CBZ
              </button>
            </div>
          </div>
        </div>
      )}

      {activeModalAction && (
        <BulkActionModal
          action={activeModalAction}
          seriesIds={selectedSeriesIdList}
          onClose={() => setActiveModalAction(null)}
          onStarted={(res) => {
            setActiveModalAction(null);
            setScanMsg(
              `Started bulk job (${res.total} item(s) queued, ${res.skipped} skipped). Track progress in the bottom-right toast.`,
            );
          }}
        />
      )}
    </div>
  );
}
