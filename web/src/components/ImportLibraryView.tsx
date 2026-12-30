import { useCallback, useEffect, useState, type FormEvent } from 'react';
import {
  api,
  type DiscoveredFolder,
  type MetadataProviderConfig,
  type RootFolder,
  type SeriesSearchResult,
} from '../lib/api';
import { formatMonitoringPolicy, policyBadgeClass } from '../lib/monitoring';

interface ImportLibraryViewProps {
  onImported: (seriesId: string) => void;
}

export function ImportLibraryView({ onImported }: ImportLibraryViewProps) {
  const [rootFolders, setRootFolders] = useState<RootFolder[]>([]);
  const [providers, setProviders] = useState<MetadataProviderConfig[]>([]);
  const [selectedRootID, setSelectedRootID] = useState('');
  const [folders, setFolders] = useState<DiscoveredFolder[]>([]);
  const [filterText, setFilterText] = useState('');
  const [loading, setLoading] = useState(false);
  const [importingFolder, setImportingFolder] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [successMsg, setSuccessMsg] = useState<string | null>(null);

  // Match modal state
  const [matchingFolder, setMatchingFolder] = useState<DiscoveredFolder | null>(null);
  const [searchQuery, setSearchQuery] = useState('');
  const [searchProvider, setSearchProvider] = useState('all');
  const [searchResults, setSearchResults] = useState<SeriesSearchResult[]>([]);
  const [searching, setSearching] = useState(false);
  const [modalError, setModalError] = useState<string | null>(null);

  useEffect(() => {
    api
      .listRootFolders()
      .then((res) => {
        setRootFolders(res.root_folders);
        if (res.root_folders.length > 0) {
          setSelectedRootID(res.root_folders[0].id);
        }
      })
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : 'Failed to load root folders');
      });
    api
      .listProviders()
      .then((res) => setProviders(res.providers ?? []))
      .catch(() => {});
  }, []);

  const discover = useCallback(async (rfId: string) => {
    if (!rfId) return;
    setLoading(true);
    setError(null);
    try {
      const res = await api.discoverRootFolder(rfId);
      setFolders(res.folders);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to scan root folder');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (selectedRootID) {
      void discover(selectedRootID);
    }
  }, [selectedRootID, discover]);

  const currentRoot = rootFolders.find((rf) => rf.id === selectedRootID);

  async function importMatch(folderName: string, provider: string, externalId: string) {
    setImportingFolder(folderName);
    setError(null);
    setSuccessMsg(null);
    try {
      const created = await api.addSeries({
        root_folder_id: selectedRootID,
        folder_name: folderName,
        provider,
        external_id: externalId,
        monitor_policy: 'inherit',
      });
      setMatchingFolder(null);
      setModalError(null);
      setSuccessMsg(
        `Imported "${created.title}" (${created.have_count}/${created.total_count} files matched on disk).`,
      );
      setFolders((prev) => prev.filter((f) => f.folder_name !== folderName));
      return created.id;
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Import failed';
      setError(msg);
      setModalError(msg);
      return null;
    } finally {
      setImportingFolder(null);
    }
  }

  async function runMatchSearch(query: string, provider: string) {
    if (!query.trim()) return;
    setSearching(true);
    setModalError(null);
    try {
      const res = await api.searchMetadata(query.trim(), provider);
      setSearchResults(res.results);
    } catch (err) {
      setModalError(err instanceof Error ? err.message : 'Provider search failed');
    } finally {
      setSearching(false);
    }
  }

  function openMatcher(folder: DiscoveredFolder) {
    const candidate = currentRoot?.default_metadata_provider || '';
    const isEnabled =
      candidate !== '' &&
      (providers.length === 0 || providers.some((p) => p.id === candidate && p.enabled));
    const defaultProv = isEnabled ? candidate : 'all';
    setMatchingFolder(folder);
    setSearchQuery(folder.parsed_title);
    setSearchProvider(defaultProv);
    setSearchResults([]);
    setModalError(null);
    void runMatchSearch(folder.parsed_title, defaultProv);
  }

  function handleSearchSubmit(e: FormEvent) {
    e.preventDefault();
    void runMatchSearch(searchQuery, searchProvider);
  }

  const visibleFolders = folders.filter((f) =>
    f.folder_name.toLowerCase().includes(filterText.toLowerCase()),
  );

  return (
    <div className="w-full space-y-5">
      <div>
        <h1 className="text-xl font-bold tracking-tight text-white">Import Existing Library</h1>
        <p className="mt-1 text-xs text-zinc-400">
          Discover unmapped series folders inside your Root Folders, match them to Bedetheque or
          Comic Vine, and automatically index existing CBZ/CBR/PDF files.
        </p>
      </div>

      <div className="flex flex-wrap items-center gap-2.5">
        <select
          aria-label="Root Folder to scan"
          value={selectedRootID}
          onChange={(e) => setSelectedRootID(e.target.value)}
          className="rounded-xl border border-zinc-700 bg-zinc-900 px-3 py-2 text-xs font-medium text-white"
        >
          {rootFolders.map((rf) => (
            <option key={rf.id} value={rf.id}>
              {rf.name} ({rf.path})
            </option>
          ))}
        </select>
        <input
          type="search"
          value={filterText}
          onChange={(e) => setFilterText(e.target.value)}
          placeholder="Filter discovered folders..."
          className="min-w-[180px] flex-1 rounded-xl border border-zinc-700 bg-zinc-900 px-3 py-2 text-xs text-white focus:border-amber-500 focus:outline-none"
        />
        <button
          type="button"
          onClick={() => void discover(selectedRootID)}
          className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
        >
          Rescan Folder
        </button>
      </div>

      {currentRoot && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-zinc-400">
          <span>Imported series will inherit Root Folder monitoring policy:</span>
          <span
            className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${policyBadgeClass(
              currentRoot.default_monitor_policy || 'main_only',
            )}`}
          >
            ★{' '}
            {formatMonitoringPolicy(
              currentRoot.default_monitor_policy || 'main_only',
              Boolean(currentRoot.default_monitor_specials),
              Boolean(currentRoot.default_monitor_omnibuses),
            )}
          </span>
        </div>
      )}

      {successMsg && (
        <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-300">
          {successMsg}
        </div>
      )}
      {error && (
        <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {loading ? (
        <p className="text-sm text-zinc-500">Scanning disk for unmapped folders…</p>
      ) : visibleFolders.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 p-10 text-center text-xs text-zinc-400">
          All folders in this Root Folder are already imported (or no subfolders were found).
        </div>
      ) : (
        <div className="space-y-2.5">
          <div className="text-xs text-zinc-400">
            {visibleFolders.length} unmapped folder{visibleFolders.length > 1 ? 's' : ''} found on
            disk
          </div>
          {visibleFolders.map((f) => (
            <div
              key={f.folder_name}
              className="flex flex-col justify-between gap-3 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-4 sm:flex-row sm:items-center"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-mono text-sm font-semibold text-white">{f.folder_name}</span>
                  <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-xs text-zinc-300">
                    {f.file_count} files
                  </span>
                  {f.detected_comicvine_id && (
                    <span className="rounded-full bg-amber-500/15 px-2 py-0.5 font-mono text-xs text-amber-300">
                      Mylar cvinfo #{f.detected_comicvine_id}
                    </span>
                  )}
                </div>
                <div className="text-xs text-zinc-500">
                  Detected title: <span className="text-zinc-300">{f.parsed_title}</span>
                  {f.parsed_year > 0 ? ` (${f.parsed_year})` : ''}
                </div>
              </div>

              <div className="flex shrink-0 flex-wrap items-center gap-2">
                {f.detected_comicvine_id && (
                  <button
                    type="button"
                    disabled={importingFolder === f.folder_name}
                    onClick={async () => {
                      const id = await importMatch(
                        f.folder_name,
                        'comicvine',
                        f.detected_comicvine_id!,
                      );
                      if (id) onImported(id);
                    }}
                    className="cursor-pointer rounded-xl border border-amber-500/40 bg-amber-500/10 px-3 py-1.5 text-xs font-medium text-amber-300 hover:bg-amber-500/20 disabled:opacity-50"
                  >
                    Quick Import (CV)
                  </button>
                )}
                <button
                  type="button"
                  disabled={importingFolder === f.folder_name}
                  onClick={() => openMatcher(f)}
                  className="cursor-pointer rounded-xl bg-amber-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                >
                  Match &amp; Import
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Match & Import Modal */}
      {matchingFolder && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
          <div
            role="dialog"
            aria-modal="true"
            className="flex max-h-[85vh] w-full max-w-2xl flex-col space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-base font-semibold text-white">
                  Match &ldquo;{matchingFolder.folder_name}&rdquo;
                </h2>
                <p className="text-xs text-zinc-400">
                  {matchingFolder.file_count} files on disk will be matched automatically after
                  import.
                </p>
              </div>
              <button
                type="button"
                onClick={() => setMatchingFolder(null)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleSearchSubmit} className="flex flex-wrap gap-2">
              <select
                value={searchProvider}
                onChange={(e) => setSearchProvider(e.target.value)}
                className="rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-white"
              >
                <option value="all">All Enabled</option>
                {providers
                  .filter((p) => p.enabled)
                  .map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.display_name}
                    </option>
                  ))}
              </select>
              <input
                type="search"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                className="min-w-[160px] flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-1.5 text-xs text-white"
              />
              <button
                type="submit"
                disabled={searching}
                className="cursor-pointer rounded-lg bg-zinc-800 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-zinc-700"
              >
                {searching ? 'Searching…' : 'Search'}
              </button>
            </form>

            {modalError && (
              <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
                {modalError}
              </div>
            )}

            <div className="flex-1 space-y-2 overflow-y-auto pr-1">
              {searchResults.map((r) => (
                <div
                  key={`${r.provider}-${r.external_id}`}
                  className="flex items-center justify-between gap-3 rounded-xl border border-zinc-800 bg-zinc-950/70 p-3 text-xs"
                >
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold text-white">{r.title}</span>
                      <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-amber-400">
                        {r.provider} #{r.external_id}
                      </span>
                      {r.start_year > 0 && <span className="text-zinc-500">{r.start_year}</span>}
                    </div>
                    {r.publisher && <div className="text-zinc-400">{r.publisher}</div>}
                  </div>
                  <button
                    type="button"
                    disabled={importingFolder === matchingFolder.folder_name}
                    onClick={() => void importMatch(matchingFolder.folder_name, r.provider, r.external_id)}
                    className="shrink-0 cursor-pointer rounded-lg bg-amber-500 px-3 py-1.5 font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                  >
                    Import
                  </button>
                </div>
              ))}
              {!searching && searchResults.length === 0 && (
                <p className="py-4 text-center text-xs text-zinc-500">
                  No results yet. Try adjusting the search term or switching provider.
                </p>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
