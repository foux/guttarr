import { useEffect, useState, type FormEvent } from 'react';
import { api, type RootFolder, type SeriesSearchResult } from '../lib/api';

interface AddSeriesViewProps {
  onAdded: (seriesId: string) => void;
}

export function AddSeriesView({ onAdded }: AddSeriesViewProps) {
  const [query, setQuery] = useState('');
  const [provider, setProvider] = useState('all');
  const [results, setResults] = useState<SeriesSearchResult[]>([]);
  const [rootFolders, setRootFolders] = useState<RootFolder[]>([]);
  const [searching, setSearching] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [selected, setSelected] = useState<SeriesSearchResult | null>(null);
  const [rootFolderID, setRootFolderID] = useState('');
  const [folderName, setFolderName] = useState('');
  const [monitorStrategy, setMonitorStrategy] = useState('all');
  const [adding, setAdding] = useState(false);

  useEffect(() => {
    api
      .listRootFolders()
      .then((res) => {
        setRootFolders(res.root_folders);
        if (res.root_folders.length > 0) {
          setRootFolderID(res.root_folders[0].id);
        }
      })
      .catch(() => {});
  }, []);

  async function handleSearch(e: FormEvent) {
    e.preventDefault();
    if (!query.trim()) return;
    setSearching(true);
    setError(null);
    try {
      const res = await api.searchMetadata(query.trim(), provider);
      setResults(res.results);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Search failed');
    } finally {
      setSearching(false);
    }
  }

  function openAddModal(r: SeriesSearchResult) {
    setSelected(r);
    setFolderName(r.title);
    setError(null);
  }

  async function handleAdd(e: FormEvent) {
    e.preventDefault();
    if (!selected || !rootFolderID) return;
    setAdding(true);
    setError(null);
    try {
      const created = await api.addSeries({
        root_folder_id: rootFolderID,
        folder_name: folderName,
        provider: selected.provider,
        external_id: selected.external_id,
        monitor_strategy: monitorStrategy,
      });
      setSelected(null);
      onAdded(created.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to add series');
    } finally {
      setAdding(false);
    }
  }

  return (
    <div className="max-w-5xl space-y-5">
      <div>
        <h1 className="text-xl font-bold tracking-tight text-white">Add Series</h1>
        <p className="mt-1 text-xs text-zinc-400">
          Search across enabled metadata providers (Bedetheque, Comic Vine) and bind the series to a
          Root Folder.
        </p>
      </div>

      <form onSubmit={handleSearch} className="flex flex-wrap gap-2">
        <select
          aria-label="Metadata provider"
          value={provider}
          onChange={(e) => setProvider(e.target.value)}
          className="rounded-xl border border-zinc-700 bg-zinc-900 px-3 py-2 text-xs font-medium text-white"
        >
          <option value="all">All Enabled Providers</option>
          <option value="bedetheque">Bedetheque</option>
          <option value="comicvine">Comic Vine</option>
        </select>
        <input
          type="search"
          required
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Search series title (e.g. Blacksad, Thorgal, Saga)..."
          className="min-w-[200px] flex-1 rounded-xl border border-zinc-700 bg-zinc-900 px-3.5 py-2 text-sm text-white focus:border-amber-500 focus:outline-none"
        />
        <button
          type="submit"
          disabled={searching}
          className="cursor-pointer rounded-xl bg-amber-500 px-5 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
        >
          {searching ? 'Searching…' : 'Search'}
        </button>
      </form>

      {error && (
        <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      <div className="space-y-3">
        {results.map((r) => (
          <div
            key={`${r.provider}-${r.external_id}`}
            className="flex flex-col justify-between gap-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-4 sm:flex-row sm:items-center"
          >
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold text-white">{r.title}</h2>
                <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-xs text-amber-400">
                  {r.provider} #{r.external_id}
                </span>
                {r.publisher && <span className="text-xs text-zinc-400">{r.publisher}</span>}
                {r.start_year > 0 && <span className="text-xs text-zinc-500">· {r.start_year}</span>}
                {r.issue_count > 0 && (
                  <span className="text-xs text-zinc-500">· {r.issue_count} issues</span>
                )}
              </div>
              {r.synopsis && <p className="line-clamp-2 text-xs text-zinc-400">{r.synopsis}</p>}
            </div>
            <button
              type="button"
              onClick={() => openAddModal(r)}
              className="shrink-0 cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
            >
              + Add to Library
            </button>
          </div>
        ))}
      </div>

      {selected && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
          <div
            role="dialog"
            aria-modal="true"
            className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h2 className="text-base font-semibold text-white">Add &ldquo;{selected.title}&rdquo;</h2>
              <button
                type="button"
                onClick={() => setSelected(null)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>
            <form onSubmit={handleAdd} className="space-y-3 text-xs">
              <div>
                <label className="mb-1 block font-medium text-zinc-400">Root Folder</label>
                <select
                  required
                  value={rootFolderID}
                  onChange={(e) => setRootFolderID(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                >
                  {rootFolders.map((rf) => (
                    <option key={rf.id} value={rf.id}>
                      {rf.name} ({rf.path})
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="mb-1 block font-medium text-zinc-400">Series Folder Name</label>
                <input
                  type="text"
                  required
                  value={folderName}
                  onChange={(e) => setFolderName(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-sm text-white"
                />
              </div>
              <div>
                <label className="mb-1 block font-medium text-zinc-400">Monitoring Strategy</label>
                <select
                  value={monitorStrategy}
                  onChange={(e) => setMonitorStrategy(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                >
                  <option value="all">Monitor All Issues</option>
                  <option value="none">Unmonitored</option>
                </select>
              </div>
              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  onClick={() => setSelected(null)}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={adding || !rootFolderID}
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 disabled:opacity-50"
                >
                  {adding ? 'Adding…' : 'Add to Library'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
