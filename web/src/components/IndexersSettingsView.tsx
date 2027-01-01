import { useCallback, useEffect, useState, type FormEvent } from 'react';
import {
  api,
  type GetComicsConfig,
  type IndexerInfo,
  type ProwlarrConfig,
} from '../lib/api';
import { FolderBrowserModal } from './FolderBrowserModal';

interface IndexersSettingsViewProps {
  isAdmin: boolean;
}

function formatSpeedSummary(kbps: number): string {
  if (kbps <= 0) return 'Unlimited';
  if (kbps >= 1024) return `${(kbps / 1024).toFixed(1)} MB/s`;
  return `${kbps} KB/s`;
}

export function IndexersSettingsView({ isAdmin }: IndexersSettingsViewProps) {
  const [prowlarr, setProwlarr] = useState<ProwlarrConfig | null>(null);
  const [prowlarrModalOpen, setProwlarrModalOpen] = useState(false);
  const [prowlarrDraft, setProwlarrDraft] = useState<ProwlarrConfig | null>(null);
  const [prowlarrKey, setProwlarrKey] = useState('');
  const [prowlarrMsg, setProwlarrMsg] = useState<string | null>(null);
  const [prowlarrErr, setProwlarrErr] = useState<string | null>(null);

  const [getcomics, setGetcomics] = useState<GetComicsConfig | null>(null);
  const [gcModalOpen, setGcModalOpen] = useState(false);
  const [gcDraft, setGcDraft] = useState<GetComicsConfig | null>(null);
  const [gcLoadErr, setGcLoadErr] = useState<string | null>(null);
  const [gcMsg, setGcMsg] = useState<string | null>(null);
  const [gcErr, setGcErr] = useState<string | null>(null);
  const [gcTesting, setGcTesting] = useState(false);
  const [gcBrowseOpen, setGcBrowseOpen] = useState(false);

  const [indexers, setIndexers] = useState<IndexerInfo[]>([]);
  const [showAdd, setShowAdd] = useState(false);
  const [name, setName] = useState('');
  const [protocol, setProtocol] = useState<'torznab' | 'newznab'>('torznab');
  const [url, setUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [categories, setCategories] = useState('7030,7020');

  const loadGetComics = useCallback(async () => {
    setGcLoadErr(null);
    try {
      const gcCfg = await api.getGetComicsConfig();
      setGetcomics(gcCfg);
    } catch (err) {
      setGetcomics(null);
      setGcLoadErr(err instanceof Error ? err.message : 'Failed to load GetComics settings');
    }
  }, []);

  const loadAll = useCallback(async () => {
    const [pCfg, ixRes] = await Promise.all([api.getProwlarrConfig(), api.listIndexers()]);
    setProwlarr(pCfg);
    setIndexers(ixRes.indexers);
    await loadGetComics();
  }, [loadGetComics]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  function openProwlarrModal() {
    if (!prowlarr) return;
    setProwlarrDraft({ ...prowlarr });
    setProwlarrKey('');
    setProwlarrErr(null);
    setProwlarrMsg(null);
    setProwlarrModalOpen(true);
  }

  async function persistProwlarr(cfg: ProwlarrConfig, key: string) {
    const updated = await api.updateProwlarrConfig({
      enabled: cfg.enabled,
      url: cfg.url,
      api_key: key || undefined,
      categories: cfg.categories,
    });
    setProwlarr(updated);
    setProwlarrDraft(updated);
    setProwlarrKey('');
    return updated;
  }

  async function handleSaveProwlarr(e: FormEvent) {
    e.preventDefault();
    if (!prowlarrDraft) return;
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      await persistProwlarr(prowlarrDraft, prowlarrKey);
      setProwlarrMsg('Prowlarr settings saved.');
      setProwlarrModalOpen(false);
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleTestProwlarr() {
    const target = prowlarrDraft ?? prowlarr;
    if (!target) return;
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      await persistProwlarr(target, prowlarrKey);
      const res = await api.testProwlarr();
      setProwlarrMsg(`Connected: ${res.message}`);
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Connection failed');
    }
  }

  async function handleSyncProwlarr() {
    const target = prowlarrModalOpen && prowlarrDraft ? prowlarrDraft : prowlarr;
    if (!target) return;
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      if (prowlarrModalOpen) {
        await persistProwlarr(target, prowlarrKey);
      }
      const res = await api.syncProwlarr();
      setProwlarrMsg(`Synced ${res.count} enabled indexer(s) from Prowlarr.`);
      await loadAll();
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Sync failed');
    }
  }

  function openGetComicsModal() {
    if (!getcomics) return;
    setGcDraft({ ...getcomics });
    setGcErr(null);
    setGcMsg(null);
    setGcModalOpen(true);
  }

  async function persistGetComics(cfg: GetComicsConfig) {
    const updated = await api.updateGetComicsConfig({
      enabled: cfg.enabled,
      base_url: cfg.base_url,
      download_dir: cfg.download_dir,
      remove_completed: cfg.remove_completed,
      pixeldrain_enabled: cfg.pixeldrain_enabled,
      speed_limit_kbps: cfg.speed_limit_kbps,
      max_concurrent: cfg.max_concurrent,
      max_retries: cfg.max_retries ?? 3,
    });
    setGetcomics(updated);
    setGcDraft(updated);
    return updated;
  }

  async function handleQuickToggleGetComics(nextEnabled: boolean) {
    if (!getcomics || !isAdmin) return;
    setGcMsg(null);
    setGcErr(null);
    try {
      await persistGetComics({ ...getcomics, enabled: nextEnabled });
      setGcMsg(nextEnabled ? 'GetComics enabled.' : 'GetComics disabled.');
    } catch (err) {
      setGcErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleSaveGetComics(e: FormEvent) {
    e.preventDefault();
    if (!gcDraft) return;
    setGcMsg(null);
    setGcErr(null);
    try {
      await persistGetComics(gcDraft);
      setGcMsg('GetComics settings saved.');
      setGcModalOpen(false);
    } catch (err) {
      setGcErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleTestGetComics() {
    const target = gcDraft ?? getcomics;
    if (!target) return;
    setGcMsg(null);
    setGcErr(null);
    setGcTesting(true);
    try {
      await persistGetComics(target);
      const res = await api.testGetComics();
      setGcMsg(`Connected: ${res.message}`);
    } catch (err) {
      setGcErr(err instanceof Error ? err.message : 'Connection failed');
    } finally {
      setGcTesting(false);
    }
  }

  async function handleCreateIndexer(e: FormEvent) {
    e.preventDefault();
    await api.createIndexer({ name, protocol, url, api_key: apiKey, categories });
    setName('');
    setUrl('');
    setApiKey('');
    setShowAdd(false);
    await loadAll();
  }

  async function handleDeleteIndexer(id: string) {
    await api.deleteIndexer(id);
    await loadAll();
  }

  const prowlarrCount = indexers.filter((ix) => ix.prowlarr_id > 0).length;

  return (
    <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-sm font-semibold text-white">Search Sources &amp; Indexers</h2>
          <p className="mt-1 text-xs text-zinc-400">
            Prowlarr integration, optional direct download sources, and manual Torznab / Newznab
            indexers.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={() => setShowAdd(true)}
            className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-semibold text-zinc-200 hover:bg-zinc-700"
          >
            + Manual Indexer
          </button>
        )}
      </div>

      {/* Built-in Sources List (Prowlarr + GetComics) */}
      <div className="divide-y divide-zinc-800 overflow-hidden rounded-xl border border-zinc-800 bg-zinc-950/50">
        {prowlarr && (
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-semibold text-white">Prowlarr</span>
                <span
                  className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${
                    prowlarr.enabled
                      ? 'bg-emerald-500/15 text-emerald-300'
                      : 'bg-zinc-800 text-zinc-400'
                  }`}
                >
                  {prowlarr.enabled ? 'Enabled' : 'Disabled'}
                </span>
                {prowlarrCount > 0 && (
                  <span className="rounded-full border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[10.5px] text-zinc-300">
                    {prowlarrCount} synced indexer(s)
                  </span>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-x-2 text-xs text-zinc-400">
                <code className="truncate font-mono text-zinc-300">{prowlarr.url}</code>
                <span className="text-zinc-600">·</span>
                <span>
                  Categories: <code className="font-mono text-zinc-300">{prowlarr.categories}</code>
                </span>
              </div>
              {prowlarrMsg && !prowlarrModalOpen && (
                <p className="text-xs font-medium text-emerald-400">{prowlarrMsg}</p>
              )}
              {prowlarrErr && !prowlarrModalOpen && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {prowlarrErr}
                </p>
              )}
            </div>
            {isAdmin && (
              <div className="flex shrink-0 items-center gap-2">
                <button
                  type="button"
                  onClick={() => void handleSyncProwlarr()}
                  className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1.5 text-xs font-medium text-zinc-300 hover:bg-zinc-800 hover:text-white"
                >
                  Sync
                </button>
                <button
                  type="button"
                  aria-label="Configure Prowlarr"
                  onClick={openProwlarrModal}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Configure
                </button>
              </div>
            )}
          </div>
        )}

        {gcLoadErr && !getcomics && (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-3 bg-red-500/10 px-4 py-3 text-xs text-red-200"
          >
            <div>
              <p className="font-semibold text-red-100">Failed to load GetComics settings</p>
              <p className="mt-0.5 text-red-200/80">{gcLoadErr}</p>
            </div>
            <button
              type="button"
              onClick={() => void loadGetComics()}
              className="cursor-pointer rounded-lg border border-red-400/40 bg-red-500/20 px-3 py-1.5 text-xs font-semibold text-red-100 hover:bg-red-500/30"
            >
              Retry
            </button>
          </div>
        )}

        {getcomics && (
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-semibold text-white">GetComics</span>
                <span className="rounded-full border border-teal-500/35 bg-teal-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-teal-300">
                  Direct / DDL
                </span>
                <span
                  className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${
                    getcomics.enabled
                      ? 'bg-emerald-500/15 text-emerald-300'
                      : 'bg-zinc-800 text-zinc-400'
                  }`}
                >
                  {getcomics.enabled ? 'Enabled' : 'Disabled'}
                </span>
              </div>
              <div className="text-xs text-zinc-400">
                {getcomics.enabled ? (
                  <span>
                    {getcomics.max_concurrent} concurrent ·{' '}
                    {formatSpeedSummary(getcomics.speed_limit_kbps)} · Pixeldrain{' '}
                    {getcomics.pixeldrain_enabled ? 'ON' : 'OFF'} ·{' '}
                    {getcomics.remove_completed ? 'Remove after import' : 'Keep files'}
                  </span>
                ) : (
                  <span>
                    Optional US comics direct download source with built-in downloader.
                  </span>
                )}
              </div>
              {gcMsg && !gcModalOpen && (
                <p className="text-xs font-medium text-emerald-400">{gcMsg}</p>
              )}
              {gcErr && !gcModalOpen && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {gcErr}
                </p>
              )}
            </div>
            {isAdmin && (
              <div className="flex shrink-0 items-center gap-3">
                <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs">
                  <input
                    type="checkbox"
                    aria-label="Enable GetComics"
                    checked={getcomics.enabled}
                    onChange={(e) => void handleQuickToggleGetComics(e.target.checked)}
                    className="h-4 w-4 accent-amber-500"
                  />
                </label>
                <button
                  type="button"
                  aria-label="Configure GetComics"
                  onClick={openGetComicsModal}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Configure
                </button>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Active Indexers */}
      {indexers.length > 0 && (
        <div className="space-y-2">
          <div className="text-xs font-medium text-zinc-400">
            Active Indexers ({indexers.length})
          </div>
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            {indexers.map((ix) => (
              <div
                key={ix.id}
                className="flex items-center justify-between rounded-xl border border-zinc-800 bg-zinc-950/50 px-3.5 py-2.5 text-xs"
              >
                <div className="min-w-0 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-semibold text-white">{ix.name}</span>
                    <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[10px] uppercase text-amber-400">
                      {ix.protocol}
                    </span>
                    {ix.prowlarr_id > 0 && (
                      <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[10px] text-zinc-400">
                        Prowlarr
                      </span>
                    )}
                  </div>
                  <div className="truncate font-mono text-[11px] text-zinc-500">{ix.url}</div>
                </div>
                {isAdmin && (
                  <button
                    type="button"
                    onClick={() => void handleDeleteIndexer(ix.id)}
                    className="ml-3 shrink-0 cursor-pointer text-red-400 hover:underline"
                  >
                    Delete
                  </button>
                )}
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Prowlarr Configure Modal */}
      {prowlarrModalOpen && prowlarrDraft && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) setProwlarrModalOpen(false);
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Configure Prowlarr"
            className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">Configure Prowlarr</h3>
              <button
                type="button"
                onClick={() => setProwlarrModalOpen(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleSaveProwlarr} className="space-y-3 text-xs">
              <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-200">
                <input
                  type="checkbox"
                  checked={prowlarrDraft.enabled}
                  onChange={(e) =>
                    setProwlarrDraft({ ...prowlarrDraft, enabled: e.target.checked })
                  }
                  className="h-4 w-4 accent-amber-500"
                />
                <span className="font-medium">Enabled</span>
              </label>

              <div>
                <label className="mb-1 block text-zinc-400">Prowlarr URL</label>
                <input
                  type="url"
                  value={prowlarrDraft.url}
                  onChange={(e) => setProwlarrDraft({ ...prowlarrDraft, url: e.target.value })}
                  placeholder="http://prowlarr:9696"
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              <div>
                <label className="mb-1 block text-zinc-400">
                  API Key {prowlarrDraft.has_api_key ? '(stored — leave blank to keep)' : ''}
                </label>
                <input
                  type="password"
                  value={prowlarrKey}
                  onChange={(e) => setProwlarrKey(e.target.value)}
                  placeholder={prowlarrDraft.has_api_key ? '••••••••••••••••' : 'Prowlarr API Key'}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              <div>
                <label className="mb-1 block text-zinc-400">Categories (Comics / Ebooks)</label>
                <input
                  type="text"
                  value={prowlarrDraft.categories}
                  onChange={(e) =>
                    setProwlarrDraft({ ...prowlarrDraft, categories: e.target.value })
                  }
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              {prowlarrMsg && <p className="text-xs font-medium text-emerald-400">{prowlarrMsg}</p>}
              {prowlarrErr && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {prowlarrErr}
                </p>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 pt-3">
                <div className="flex flex-wrap gap-2">
                  <button
                    type="button"
                    onClick={() => void handleTestProwlarr()}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Test Connection
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleSyncProwlarr()}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Sync Indexers
                  </button>
                </div>
                <button
                  type="submit"
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                >
                  Save Prowlarr
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* GetComics Configure Modal */}
      {gcModalOpen && gcDraft && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) setGcModalOpen(false);
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Configure GetComics"
            className="max-h-[90vh] w-full max-w-xl space-y-4 overflow-y-auto rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <h3 className="text-base font-semibold text-white">Configure GetComics</h3>
                <span className="rounded-full border border-teal-500/35 bg-teal-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-teal-300">
                  Direct / DDL
                </span>
              </div>
              <button
                type="button"
                onClick={() => setGcModalOpen(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleSaveGetComics} className="space-y-4 text-xs">
              <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-200">
                <input
                  type="checkbox"
                  aria-label="Enable GetComics Direct Download"
                  checked={gcDraft.enabled}
                  onChange={(e) => setGcDraft({ ...gcDraft, enabled: e.target.checked })}
                  className="h-4 w-4 accent-amber-500"
                />
                <span className="font-medium">Enabled</span>
              </label>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-zinc-400">Base URL</label>
                  <input
                    type="url"
                    aria-label="GetComics Base URL"
                    value={gcDraft.base_url}
                    onChange={(e) => setGcDraft({ ...gcDraft, base_url: e.target.value })}
                    placeholder="https://getcomics.org"
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-zinc-400">Max Concurrent Downloads</label>
                  <select
                    aria-label="Max Concurrent Direct Downloads"
                    value={gcDraft.max_concurrent}
                    onChange={(e) =>
                      setGcDraft({ ...gcDraft, max_concurrent: Number(e.target.value) || 1 })
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
                  >
                    <option value={1}>1 (Recommended)</option>
                    <option value={2}>2 simultaneous</option>
                    <option value={3}>3 simultaneous</option>
                    <option value={4}>4 simultaneous</option>
                  </select>
                </div>
              </div>

              <div>
                <label className="mb-1 block text-zinc-400">Download Directory (optional)</label>
                <div className="flex gap-1.5">
                  <input
                    type="text"
                    aria-label="GetComics Download Directory"
                    value={gcDraft.download_dir}
                    onChange={(e) => setGcDraft({ ...gcDraft, download_dir: e.target.value })}
                    placeholder="(default: <data_dir>/downloads/direct)"
                    className="min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <button
                    type="button"
                    onClick={() => setGcBrowseOpen(true)}
                    className="shrink-0 cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Browse…
                  </button>
                </div>
                <p className="mt-1 text-[11px] text-zinc-500">
                  Pick a folder on your media volume to avoid cross-filesystem copies.
                </p>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-zinc-400">Speed Limit (KB/s)</label>
                  <input
                    type="number"
                    min={0}
                    step={1}
                    aria-label="Direct Download Speed Limit (KB/s)"
                    value={gcDraft.speed_limit_kbps}
                    onChange={(e) => {
                      const raw = e.target.value.trim();
                      if (raw === '') {
                        setGcDraft({ ...gcDraft, speed_limit_kbps: 0 });
                        return;
                      }
                      const parsed = Number(raw);
                      setGcDraft({
                        ...gcDraft,
                        speed_limit_kbps:
                          Number.isFinite(parsed) && parsed >= 0 ? Math.floor(parsed) : 0,
                      });
                    }}
                    placeholder="0 (unlimited)"
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <div className="mt-1.5 flex flex-wrap gap-1.5">
                    {[
                      { label: 'Unlimited', value: 0 },
                      { label: '1 MB/s', value: 1024 },
                      { label: '5 MB/s', value: 5120 },
                      { label: '10 MB/s', value: 10240 },
                    ].map((preset) => (
                      <button
                        key={preset.value}
                        type="button"
                        onClick={() => setGcDraft({ ...gcDraft, speed_limit_kbps: preset.value })}
                        className={`cursor-pointer rounded-md border px-2 py-0.5 text-[10.5px] transition-colors ${
                          gcDraft.speed_limit_kbps === preset.value
                            ? 'border-amber-500/60 bg-amber-500/15 text-amber-300'
                            : 'border-zinc-800 bg-zinc-950 text-zinc-400 hover:border-amber-500/50 hover:text-amber-300'
                        }`}
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                </div>

                <div>
                  <label className="mb-1 block text-zinc-400">Max Automatic Retries</label>
                  <input
                    type="number"
                    min={0}
                    max={10}
                    step={1}
                    aria-label="Max Automatic Retries"
                    value={gcDraft.max_retries ?? 3}
                    onChange={(e) => {
                      const raw = e.target.value.trim();
                      if (raw === '') {
                        setGcDraft({ ...gcDraft, max_retries: 0 });
                        return;
                      }
                      const parsed = Number(raw);
                      const clamped =
                        Number.isFinite(parsed) && parsed >= 0
                          ? Math.min(10, Math.floor(parsed))
                          : 0;
                      setGcDraft({ ...gcDraft, max_retries: clamped });
                    }}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <div className="mt-1.5 flex flex-wrap gap-1.5">
                    {[
                      { label: 'Disabled (0)', value: 0 },
                      { label: '3 (Default)', value: 3 },
                      { label: '5', value: 5 },
                    ].map((preset) => (
                      <button
                        key={preset.value}
                        type="button"
                        onClick={() => setGcDraft({ ...gcDraft, max_retries: preset.value })}
                        className={`cursor-pointer rounded-md border px-2 py-0.5 text-[10.5px] transition-colors ${
                          (gcDraft.max_retries ?? 3) === preset.value
                            ? 'border-amber-500/60 bg-amber-500/15 text-amber-300'
                            : 'border-zinc-800 bg-zinc-950 text-zinc-400 hover:border-amber-500/50 hover:text-amber-300'
                        }`}
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                </div>
              </div>

              <div className="space-y-2">
                <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5">
                  <input
                    type="checkbox"
                    aria-label="Use Pixeldrain fallback"
                    checked={gcDraft.pixeldrain_enabled}
                    onChange={(e) =>
                      setGcDraft({ ...gcDraft, pixeldrain_enabled: e.target.checked })
                    }
                    className="mt-0.5 accent-amber-500"
                  />
                  <span>
                    <span className="font-medium text-zinc-100">Use Pixeldrain fallback</span>
                    <span className="mt-0.5 block text-[11px] text-zinc-400">
                      Fall back to the Pixeldrain mirror via Pixeldrain&apos;s official public API
                      when the primary GetComics link fails.
                    </span>
                  </span>
                </label>

                <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5">
                  <input
                    type="checkbox"
                    aria-label="Remove completed direct downloads after import"
                    checked={gcDraft.remove_completed}
                    onChange={(e) =>
                      setGcDraft({ ...gcDraft, remove_completed: e.target.checked })
                    }
                    className="mt-0.5 accent-amber-500"
                  />
                  <span>
                    <span className="font-medium text-zinc-100">
                      Remove completed downloads after import
                    </span>
                    <span className="mt-0.5 block text-[11px] text-zinc-400">
                      Deletes the temporary direct-download folder from disk and clears the queue
                      entry once every matched file has been imported.
                    </span>
                  </span>
                </label>
              </div>

              {gcMsg && <p className="text-xs font-medium text-emerald-400">{gcMsg}</p>}
              {gcErr && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {gcErr}
                </p>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  disabled={gcTesting}
                  onClick={() => void handleTestGetComics()}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
                >
                  {gcTesting ? 'Testing…' : 'Test GetComics'}
                </button>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setGcModalOpen(false)}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-zinc-300"
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                  >
                    Save GetComics
                  </button>
                </div>
              </div>
            </form>
          </div>
        </div>
      )}

      {gcBrowseOpen && gcDraft && (
        <FolderBrowserModal
          initialPath={gcDraft.download_dir}
          title="Select Direct Download Directory"
          confirmLabel="Use This Folder"
          onSelect={(selected) => {
            setGcDraft({ ...gcDraft, download_dir: selected });
            setGcBrowseOpen(false);
          }}
          onClose={() => setGcBrowseOpen(false)}
        />
      )}

      {/* Add Manual Indexer Modal */}
      {showAdd && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) setShowAdd(false);
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Add Manual Indexer"
            className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">Add Manual Indexer</h3>
              <button
                type="button"
                onClick={() => setShowAdd(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>
            <form onSubmit={handleCreateIndexer} className="space-y-3 text-xs">
              <input
                type="text"
                required
                placeholder="Indexer Name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
              />
              <select
                value={protocol}
                onChange={(e) => setProtocol(e.target.value as 'torznab' | 'newznab')}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
              >
                <option value="torznab">Torznab (Torrent)</option>
                <option value="newznab">Newznab (Usenet)</option>
              </select>
              <input
                type="url"
                required
                placeholder="https://indexer.example/api"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
              <input
                type="password"
                placeholder="API Key"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
              <input
                type="text"
                placeholder="Categories (7030,7020)"
                value={categories}
                onChange={(e) => setCategories(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => setShowAdd(false)}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-zinc-300"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 font-semibold text-zinc-950"
                >
                  Add Indexer
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </section>
  );
}
