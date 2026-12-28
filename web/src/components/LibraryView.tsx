import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  api,
  type BackgroundJob,
  type BulkAction,
  type RootFolder,
  type Series,
  type SeriesBulkStatus,
} from '../lib/api';
import { BulkActionModal } from './BulkActionModal';

interface LibraryViewProps {
  isAdmin: boolean;
  onSelectSeries: (seriesId: string) => void;
  onAddSeries: () => void;
  onImportExisting: () => void;
}

type StateFilter =
  | 'all'
  | 'has_files'
  | 'needs_comicinfo'
  | 'needs_rename'
  | 'needs_convert'
  | 'unenriched'
  | 'monitored';

export function LibraryView({
  isAdmin,
  onSelectSeries,
  onAddSeries,
  onImportExisting,
}: LibraryViewProps) {
  const [series, setSeries] = useState<Series[]>([]);
  const [rootFolders, setRootFolders] = useState<RootFolder[]>([]);
  const [rootFilter, setRootFilter] = useState('all');
  const [mediaType, setMediaType] = useState('all');
  const [providerFilter, setProviderFilter] = useState('all');
  const [stateFilter, setStateFilter] = useState<StateFilter>('all');
  const [query, setQuery] = useState('');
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
    void loadData();
  }, [loadData]);

  useEffect(() => {
    if (bulkMode || stateFilter !== 'all') {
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

  const visibleSeries = useMemo(() => {
    return series.filter((s) => {
      if (providerFilter !== 'all' && s.primary_metadata_provider !== providerFilter) {
        return false;
      }
      const st = bulkStatuses[s.id];
      switch (stateFilter) {
        case 'has_files':
          return s.have_count > 0;
        case 'monitored':
          return s.monitored;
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
  }, [series, providerFilter, stateFilter, bulkStatuses]);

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

  const totalHave = visibleSeries.reduce((acc, s) => acc + s.have_count, 0);
  const totalIssues = visibleSeries.reduce((acc, s) => acc + s.total_count, 0);
  const showStickyBar = isAdmin && bulkMode && selectedIds.size > 0;
  const selectedSeriesIdList = useMemo(() => Array.from(selectedIds), [selectedIds]);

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
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/35 bg-amber-500/10 px-4 py-2.5 text-xs text-amber-200">
          <div className="flex min-w-0 items-center gap-2.5">
            <span className="h-2.5 w-2.5 shrink-0 animate-pulse rounded-full bg-amber-400" />
            <span className="truncate">
              {activeBulkJob.label} ({activeBulkJob.current}/{activeBulkJob.total}) — single bulk
              job lock active
            </span>
          </div>
          {activeBulkJob.cancellable && (
            <button
              type="button"
              onClick={() => void api.cancelJob(activeBulkJob.id)}
              className="shrink-0 cursor-pointer rounded-lg border border-red-500/40 bg-red-500/15 px-2.5 py-1 text-[11px] font-medium text-red-300 hover:bg-red-500/25"
            >
              Stop Job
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
        <div
          role="alert"
          className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300"
        >
          {error}
        </div>
      )}

      {/* Filters */}
      <div className="space-y-2.5 border-b border-zinc-800 pb-3">
        <div className="flex flex-wrap items-center gap-2.5">
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Filter series..."
            className="min-w-[180px] flex-1 rounded-lg border border-zinc-700 bg-zinc-900 px-3 py-1.5 text-xs text-white focus:border-amber-500 focus:outline-none"
          />
          <select
            aria-label="Filter by Root Folder"
            value={rootFilter}
            onChange={(e) => setRootFilter(e.target.value)}
            className="rounded-lg border border-zinc-700 bg-zinc-900 px-2.5 py-1.5 text-xs text-white"
          >
            <option value="all">All Root Folders</option>
            {rootFolders.map((rf) => (
              <option key={rf.id} value={rf.id}>
                {rf.name}
              </option>
            ))}
          </select>
          <select
            aria-label="Filter by Provider"
            value={providerFilter}
            onChange={(e) => setProviderFilter(e.target.value)}
            className="rounded-lg border border-zinc-700 bg-zinc-900 px-2.5 py-1.5 text-xs text-white"
          >
            <option value="all">All Providers</option>
            <option value="bedetheque">Bedetheque</option>
            <option value="comicvine">Comic Vine</option>
          </select>
          {isAdmin && (
            <select
              aria-label="Filter by Bulk State"
              value={stateFilter}
              onChange={(e) => setStateFilter(e.target.value as StateFilter)}
              className="rounded-lg border border-zinc-700 bg-zinc-900 px-2.5 py-1.5 text-xs text-white"
            >
              <option value="all">All States</option>
              <option value="has_files">Has files on disk</option>
              <option value="needs_comicinfo">Outdated ComicInfo</option>
              <option value="needs_rename">Needs rename (file/folder)</option>
              <option value="needs_convert">Has CBR/PDF</option>
              <option value="unenriched">Has unenriched books</option>
              <option value="monitored">Monitored only</option>
            </select>
          )}
          <div className="flex items-center rounded-lg border border-zinc-700 bg-zinc-900 p-0.5 text-xs">
            {(['all', 'bd', 'comic', 'manga'] as const).map((t) => (
              <button
                key={t}
                type="button"
                onClick={() => setMediaType(t)}
                className={`cursor-pointer rounded-md px-2.5 py-1 uppercase transition ${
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
              Click cards to include/exclude · refine per book inside the Dry-Run modal
            </span>
          </div>
        )}
      </div>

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
      ) : (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-[repeat(auto-fill,minmax(185px,1fr))]">
          {visibleSeries.map((s) => {
            const pct = s.total_count > 0 ? Math.round((s.have_count / s.total_count) * 100) : 0;
            const complete = s.total_count > 0 && s.have_count >= s.total_count;
            const selected = bulkMode && selectedIds.has(s.id);
            const st = bulkStatuses[s.id];

            return (
              <button
                key={s.id}
                type="button"
                onClick={() => (bulkMode ? toggleCardSelection(s.id) : onSelectSeries(s.id))}
                className={`group flex cursor-pointer flex-col overflow-hidden rounded-xl border text-left transition ${
                  selected
                    ? 'border-amber-500 bg-zinc-900 ring-2 ring-amber-500/35'
                    : 'border-zinc-800 bg-zinc-900/80 hover:border-amber-500/70'
                }`}
              >
                <div className="relative flex h-44 w-full flex-col justify-between bg-zinc-800/80 p-3">
                  {s.cover_url && (
                    <img
                      src={s.cover_url}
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
                  {bulkMode && st && (
                    <div className="flex flex-wrap gap-1 border-t border-zinc-800/80 pt-1.5 font-mono text-[10px]">
                      {st.unenriched_count > 0 && (
                        <span
                          title="Books on disk not enriched"
                          className="rounded-full bg-sky-500/15 px-1.5 py-0.5 text-sky-300"
                        >
                          📖 {st.unenriched_count}
                        </span>
                      )}
                      {st.outdated_comicinfo_count > 0 && (
                        <span
                          title="Outdated ComicInfo.xml"
                          className="rounded-full bg-emerald-500/15 px-1.5 py-0.5 text-emerald-300"
                        >
                          🏷️ {st.outdated_comicinfo_count}
                        </span>
                      )}
                      {st.needs_rename_count > 0 && (
                        <span
                          title="Pending file/folder renames"
                          className="rounded-full bg-amber-500/15 px-1.5 py-0.5 text-amber-300"
                        >
                          ✏️ {st.needs_rename_count}
                        </span>
                      )}
                      {st.convertible_count > 0 && (
                        <span
                          title="CBR/PDF convertible to CBZ"
                          className="rounded-full bg-purple-500/15 px-1.5 py-0.5 text-purple-300"
                        >
                          📦 {st.convertible_count}
                        </span>
                      )}
                      {st.unenriched_count === 0 &&
                        st.outdated_comicinfo_count === 0 &&
                        st.needs_rename_count === 0 &&
                        st.convertible_count === 0 && (
                          <span className="text-zinc-500">All synced ✓</span>
                        )}
                    </div>
                  )}
                </div>
              </button>
            );
          })}
        </div>
      )}

      {/* Sticky Bottom Bulk Action Bar */}
      {showStickyBar && (
        <div className="fixed inset-x-0 bottom-0 z-40 border-t border-amber-500/35 bg-zinc-900/95 shadow-2xl backdrop-blur">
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
