import { useCallback, useEffect, useState } from 'react';
import { api, type RootFolder, type Series } from '../lib/api';

interface LibraryViewProps {
  isAdmin: boolean;
  onSelectSeries: (seriesId: string) => void;
  onAddSeries: () => void;
  onImportExisting: () => void;
}

export function LibraryView({ isAdmin, onSelectSeries, onAddSeries, onImportExisting }: LibraryViewProps) {
  const [series, setSeries] = useState<Series[]>([]);
  const [rootFolders, setRootFolders] = useState<RootFolder[]>([]);
  const [rootFilter, setRootFilter] = useState('all');
  const [mediaType, setMediaType] = useState('all');
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(true);
  const [scanning, setScanning] = useState(false);
  const [scanMsg, setScanMsg] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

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

  useEffect(() => {
    void loadData();
  }, [loadData]);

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
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Disk scan failed');
    } finally {
      setScanning(false);
    }
  }

  const totalHave = series.reduce((acc, s) => acc + s.have_count, 0);
  const totalIssues = series.reduce((acc, s) => acc + s.total_count, 0);

  return (
    <div className="max-w-6xl space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Library</h1>
          <p className="mt-1 text-xs text-zinc-400">
            {series.length} series · {totalHave} / {totalIssues} issues on disk
          </p>
        </div>
        {isAdmin && (
          <div className="flex flex-wrap items-center gap-2">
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

      {scanMsg && (
        <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-300">
          {scanMsg}
        </div>
      )}
      {error && (
        <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {/* Filters */}
      <div className="flex flex-wrap items-center gap-2.5 border-b border-zinc-800 pb-3">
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
        <div className="flex items-center rounded-lg border border-zinc-700 bg-zinc-900 p-0.5 text-xs">
          {(['all', 'bd', 'comic', 'manga'] as const).map((t) => (
            <button
              key={t}
              type="button"
              onClick={() => setMediaType(t)}
              className={`cursor-pointer rounded-md px-2.5 py-1 uppercase transition ${
                mediaType === t ? 'bg-amber-500 font-semibold text-zinc-950' : 'text-zinc-400 hover:text-white'
              }`}
            >
              {t}
            </button>
          ))}
        </div>
      </div>

      {loading ? (
        <p className="text-sm text-zinc-500">Loading series…</p>
      ) : series.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 p-10 text-center space-y-2">
          <p className="text-sm font-medium text-zinc-300">No series in your library yet</p>
          <p className="text-xs text-zinc-500">
            Search Bedetheque or Comic Vine to add your first BD, Comic, or Manga series.
          </p>
          {isAdmin && (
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
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
          {series.map((s) => {
            const pct = s.total_count > 0 ? Math.round((s.have_count / s.total_count) * 100) : 0;
            const complete = s.total_count > 0 && s.have_count >= s.total_count;
            return (
              <button
                key={s.id}
                type="button"
                onClick={() => onSelectSeries(s.id)}
                className="group flex cursor-pointer flex-col overflow-hidden rounded-xl border border-zinc-800 bg-zinc-900/80 text-left transition hover:border-amber-500/70"
              >
                <div className="relative flex h-44 w-full flex-col justify-between bg-zinc-800/80 p-3">
                  {s.cover_url && (
                    <img
                      src={s.cover_url}
                      alt={s.title}
                      className="absolute inset-0 h-full w-full object-cover opacity-55 transition group-hover:opacity-75"
                    />
                  )}
                  <div className="relative z-10 flex items-center justify-between text-[10px]">
                    <span className="rounded bg-zinc-950/80 px-1.5 py-0.5 font-mono uppercase text-amber-400">
                      {s.media_type}
                    </span>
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
                </div>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
