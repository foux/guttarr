import { useEffect, useState, type FormEvent } from 'react';
import {
  api,
  type MetadataProviderConfig,
  type MonitorPolicy,
  type RootFolder,
  type SeriesSearchResult,
} from '../lib/api';
import { describeMonitoringPolicy, formatMonitoringPolicy } from '../lib/monitoring';
import {
  DEFAULT_SERIES_FOLDER_TEMPLATE,
  formatSeriesFolderPreview,
  suggestCleanSeriesTitle,
} from '../lib/naming';
import { MonitoringPolicyFields } from './MonitoringPolicyFields';

interface AddSeriesViewProps {
  onAdded: (seriesId: string) => void;
}

export function AddSeriesView({ onAdded }: AddSeriesViewProps) {
  const [query, setQuery] = useState('');
  const [provider, setProvider] = useState('all');
  const [providers, setProviders] = useState<MetadataProviderConfig[]>([]);
  const [providersLoaded, setProvidersLoaded] = useState(false);
  const [results, setResults] = useState<SeriesSearchResult[]>([]);
  const [rootFolders, setRootFolders] = useState<RootFolder[]>([]);
  const [seriesFolderTemplate, setSeriesFolderTemplate] = useState(DEFAULT_SERIES_FOLDER_TEMPLATE);
  const [searching, setSearching] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [selected, setSelected] = useState<SeriesSearchResult | null>(null);
  const [rootFolderID, setRootFolderID] = useState('');
  const [customTitle, setCustomTitle] = useState('');
  const [folderName, setFolderName] = useState('');
  const [folderNameCustomized, setFolderNameCustomized] = useState(false);
  const [inheritPolicy, setInheritPolicy] = useState(true);
  const [monitorPolicy, setMonitorPolicy] = useState<MonitorPolicy>('main_only');
  const [monitorSpecials, setMonitorSpecials] = useState(false);
  const [monitorOmnibuses, setMonitorOmnibuses] = useState(false);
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
    api
      .getFileSettings()
      .then((cfg) => {
        if (cfg.series_folder_template?.trim()) {
          setSeriesFolderTemplate(cfg.series_folder_template.trim());
        }
      })
      .catch(() => {});
    api
      .listProviders()
      .then((res) => {
        if (Array.isArray(res?.providers)) {
          setProviders(res.providers);
          setProvidersLoaded(true);
        }
      })
      .catch(() => {});
  }, []);

  useEffect(() => {
    if (selected && !folderNameCustomized) {
      const effectiveTitle = customTitle.trim() || selected.title;
      setFolderName(
        formatSeriesFolderPreview(
          seriesFolderTemplate,
          {
            title: effectiveTitle,
            publisher: selected.publisher,
            start_year: selected.start_year,
          },
          { preserveMissingTokens: true },
        ),
      );
    }
  }, [selected, customTitle, seriesFolderTemplate, folderNameCustomized]);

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

  const selectedRootFolder = rootFolders.find((rf) => rf.id === rootFolderID);

  function syncDraftFromRootFolder(rf: RootFolder | undefined) {
    if (!rf) return;
    setMonitorPolicy(rf.default_monitor_policy || 'main_only');
    setMonitorSpecials(Boolean(rf.default_monitor_specials));
    setMonitorOmnibuses(Boolean(rf.default_monitor_omnibuses));
  }

  function openAddModal(r: SeriesSearchResult) {
    setSelected(r);
    setCustomTitle('');
    setFolderName(
      formatSeriesFolderPreview(seriesFolderTemplate, r, { preserveMissingTokens: true }),
    );
    setFolderNameCustomized(false);
    setInheritPolicy(true);
    syncDraftFromRootFolder(selectedRootFolder);
    setError(null);
  }

  function handleRootFolderChange(nextID: string) {
    setRootFolderID(nextID);
    if (inheritPolicy) {
      syncDraftFromRootFolder(rootFolders.find((rf) => rf.id === nextID));
    }
  }

  async function handleAdd(e: FormEvent) {
    e.preventDefault();
    if (!selected || !rootFolderID) return;
    setAdding(true);
    setError(null);
    try {
      const customFolderName =
        folderNameCustomized && folderName.trim() !== '' ? folderName.trim() : undefined;
      const trimmedCustomTitle = customTitle.trim() !== '' ? customTitle.trim() : undefined;
      const payload = inheritPolicy
        ? {
            root_folder_id: rootFolderID,
            ...(customFolderName ? { folder_name: customFolderName } : {}),
            ...(trimmedCustomTitle ? { custom_title: trimmedCustomTitle } : {}),
            provider: selected.provider,
            external_id: selected.external_id,
            monitor_policy: 'inherit' as const,
          }
        : {
            root_folder_id: rootFolderID,
            ...(customFolderName ? { folder_name: customFolderName } : {}),
            ...(trimmedCustomTitle ? { custom_title: trimmedCustomTitle } : {}),
            provider: selected.provider,
            external_id: selected.external_id,
            monitor_policy: monitorPolicy,
            monitor_specials: monitorPolicy === 'none' ? false : monitorSpecials,
            monitor_omnibuses: monitorPolicy === 'none' ? false : monitorOmnibuses,
          };
      const created = await api.addSeries(payload);
      setSelected(null);
      onAdded(created.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to add series');
    } finally {
      setAdding(false);
    }
  }

  const enabledProviders = providers.filter((p) => p.enabled);

  return (
    <div className="w-full space-y-5">
      <div>
        <h1 className="text-xl font-bold tracking-tight text-white">Add Series</h1>
        <p className="mt-1 text-xs text-zinc-400">
          Search across enabled metadata providers and bind the series to a Root Folder.
        </p>
      </div>

      {providersLoaded && enabledProviders.length === 0 && (
        <div
          role="status"
          className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-300"
        >
          No metadata providers are currently enabled. Enable at least one provider in Settings →
          Metadata Providers to search for series.
        </div>
      )}

      <form onSubmit={handleSearch} className="flex flex-wrap gap-2">
        <select
          aria-label="Metadata provider"
          value={provider}
          onChange={(e) => setProvider(e.target.value)}
          disabled={providersLoaded && enabledProviders.length === 0}
          className="rounded-xl border border-zinc-700 bg-zinc-900 px-3 py-2 text-xs font-medium text-white disabled:opacity-50"
        >
          <option value="all">All Enabled Providers</option>
          {enabledProviders.map((p) => (
            <option key={p.id} value={p.id}>
              {p.display_name}
            </option>
          ))}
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
          disabled={searching || (providersLoaded && enabledProviders.length === 0)}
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
                <label htmlFor="add-rf" className="mb-1 block font-medium text-zinc-400">
                  Root Folder
                </label>
                <select
                  id="add-rf"
                  required
                  value={rootFolderID}
                  onChange={(e) => handleRootFolderChange(e.target.value)}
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
                <div className="mb-1 flex items-center justify-between gap-2">
                  <label htmlFor="add-custom-title" className="block font-medium text-zinc-400">
                    Custom Title <span className="font-normal text-zinc-500">(optional)</span>
                  </label>
                  <div className="flex items-center gap-2">
                    {selected &&
                      suggestCleanSeriesTitle(selected.title) !== selected.title &&
                      customTitle.trim() !== suggestCleanSeriesTitle(selected.title) && (
                        <button
                          type="button"
                          onClick={() => setCustomTitle(suggestCleanSeriesTitle(selected.title))}
                          className="cursor-pointer text-[11px] font-medium text-amber-400 hover:text-amber-300"
                        >
                          ✨ Suggest clean
                        </button>
                      )}
                    {customTitle.trim() !== '' && (
                      <button
                        type="button"
                        onClick={() => setCustomTitle('')}
                        className="cursor-pointer text-[11px] font-medium text-zinc-400 hover:text-white"
                      >
                        Reset
                      </button>
                    )}
                  </div>
                </div>
                <input
                  id="add-custom-title"
                  type="text"
                  maxLength={200}
                  value={customTitle}
                  placeholder={selected.title}
                  onChange={(e) => setCustomTitle(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white focus:border-amber-500 focus:outline-none"
                />
                <p className="mt-1 text-[11px] text-zinc-500">
                  Leave empty to use provider title. Drives Guttarr display, folder/file naming, and
                  ComicInfo.xml <code className="text-zinc-300">&lt;Series&gt;</code>.
                </p>
              </div>

              <div>
                <div className="mb-1 flex items-center justify-between gap-2">
                  <label htmlFor="add-folder-name" className="block font-medium text-zinc-400">
                    Series Folder Name
                  </label>
                  {folderNameCustomized && (
                    <button
                      type="button"
                      onClick={() => {
                        setFolderNameCustomized(false);
                        if (selected) {
                          setFolderName(
                            formatSeriesFolderPreview(
                              seriesFolderTemplate,
                              {
                                title: customTitle.trim() || selected.title,
                                publisher: selected.publisher,
                                start_year: selected.start_year,
                              },
                              { preserveMissingTokens: true },
                            ),
                          );
                        }
                      }}
                      className="cursor-pointer text-[11px] font-medium text-amber-400 hover:text-amber-300"
                    >
                      Reset to template
                    </button>
                  )}
                </div>
                <input
                  id="add-folder-name"
                  type="text"
                  value={folderName}
                  placeholder={
                    selected
                      ? formatSeriesFolderPreview(
                          seriesFolderTemplate,
                          {
                            title: customTitle.trim() || selected.title,
                            publisher: selected.publisher,
                            start_year: selected.start_year,
                          },
                          { preserveMissingTokens: true },
                        )
                      : ''
                  }
                  onChange={(e) => {
                    const nextVal = e.target.value;
                    setFolderName(nextVal);
                    setFolderNameCustomized(nextVal.trim() !== '');
                  }}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-sm text-white"
                />
                <p className="mt-1 text-[11px] text-zinc-500">
                  {folderNameCustomized ? (
                    'Custom folder override.'
                  ) : (() => {
                    const pendingTokens: string[] = [];
                    if (!selected.publisher?.trim() && seriesFolderTemplate.includes('{Publisher}')) {
                      pendingTokens.push('{Publisher}');
                    }
                    if (!(selected.start_year > 0) && seriesFolderTemplate.includes('{Year}')) {
                      pendingTokens.push('{Year}');
                    }
                    return (
                      <>
                        Auto-formatted from template{' '}
                        <code className="text-zinc-300">{seriesFolderTemplate}</code>
                        {pendingTokens.length > 0
                          ? ` — ${pendingTokens.join(' & ')} will be resolved from ${selected.provider} on add.`
                          : ' — edit to override.'}
                      </>
                    );
                  })()}
                </p>
              </div>

              <div className="space-y-3 rounded-xl border border-zinc-800 bg-zinc-950/60 p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-white">Monitoring Rules</span>
                  <span
                    className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                      inheritPolicy
                        ? 'border border-sky-500/30 bg-sky-500/15 text-sky-300'
                        : 'border border-amber-500/30 bg-amber-500/15 text-amber-300'
                    }`}
                  >
                    {inheritPolicy ? 'Inherited from Root Folder' : 'Custom override'}
                  </span>
                </div>

                <label className="flex cursor-pointer items-center gap-2 rounded-lg border border-zinc-700/80 bg-zinc-900/70 px-3 py-2 text-xs text-zinc-200">
                  <input
                    type="checkbox"
                    checked={inheritPolicy}
                    onChange={(e) => {
                      const nextInherit = e.target.checked;
                      setInheritPolicy(nextInherit);
                      if (!nextInherit) {
                        syncDraftFromRootFolder(selectedRootFolder);
                      }
                    }}
                    className="h-4 w-4 accent-amber-500"
                  />
                  <span>
                    Use Root Folder default (
                    <strong className="text-white">
                      {formatMonitoringPolicy(
                        selectedRootFolder?.default_monitor_policy || 'main_only',
                        Boolean(selectedRootFolder?.default_monitor_specials),
                        Boolean(selectedRootFolder?.default_monitor_omnibuses),
                      )}
                    </strong>
                    )
                  </span>
                </label>

                {inheritPolicy ? (
                  <p className="rounded-lg border border-amber-500/20 bg-amber-500/8 px-3 py-2 text-[11px] leading-relaxed text-zinc-300">
                    {describeMonitoringPolicy(
                      selectedRootFolder?.default_monitor_policy || 'main_only',
                      Boolean(selectedRootFolder?.default_monitor_specials),
                      Boolean(selectedRootFolder?.default_monitor_omnibuses),
                    )}
                  </p>
                ) : (
                  <MonitoringPolicyFields
                    idPrefix="add-mon"
                    policy={monitorPolicy}
                    specials={monitorSpecials}
                    omnibuses={monitorOmnibuses}
                    onChange={(next) => {
                      setMonitorPolicy(next.policy);
                      setMonitorSpecials(next.specials);
                      setMonitorOmnibuses(next.omnibuses);
                    }}
                  />
                )}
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
