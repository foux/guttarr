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

export function IndexersSettingsView({ isAdmin }: IndexersSettingsViewProps) {
  const [prowlarr, setProwlarr] = useState<ProwlarrConfig | null>(null);
  const [prowlarrKey, setProwlarrKey] = useState('');
  const [prowlarrMsg, setProwlarrMsg] = useState<string | null>(null);
  const [prowlarrErr, setProwlarrErr] = useState<string | null>(null);

  const [getcomics, setGetcomics] = useState<GetComicsConfig | null>(null);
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

  async function handleSaveProwlarr(e: FormEvent) {
    e.preventDefault();
    if (!prowlarr) return;
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      const updated = await api.updateProwlarrConfig({
        enabled: prowlarr.enabled,
        url: prowlarr.url,
        api_key: prowlarrKey || undefined,
        categories: prowlarr.categories,
      });
      setProwlarr(updated);
      setProwlarrKey('');
      setProwlarrMsg('Prowlarr settings saved.');
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function persistProwlarrIfNeeded() {
    if (!prowlarr) return;
    const updated = await api.updateProwlarrConfig({
      enabled: prowlarr.enabled,
      url: prowlarr.url,
      api_key: prowlarrKey || undefined,
      categories: prowlarr.categories,
    });
    setProwlarr(updated);
    setProwlarrKey('');
  }

  async function handleTestProwlarr() {
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      await persistProwlarrIfNeeded();
      const res = await api.testProwlarr();
      setProwlarrMsg(`Connected: ${res.message}`);
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Connection failed');
    }
  }

  async function handleSyncProwlarr() {
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      await persistProwlarrIfNeeded();
      const res = await api.syncProwlarr();
      setProwlarrMsg(`Synced ${res.count} enabled indexer(s) from Prowlarr.`);
      await loadAll();
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Sync failed');
    }
  }

  async function handleSaveGetComics(e: FormEvent) {
    e.preventDefault();
    if (!getcomics) return;
    setGcMsg(null);
    setGcErr(null);
    try {
      const updated = await api.updateGetComicsConfig({
        enabled: getcomics.enabled,
        base_url: getcomics.base_url,
        download_dir: getcomics.download_dir,
        remove_completed: getcomics.remove_completed,
        pixeldrain_enabled: getcomics.pixeldrain_enabled,
        speed_limit_kbps: getcomics.speed_limit_kbps,
        max_concurrent: getcomics.max_concurrent,
        max_retries: getcomics.max_retries ?? 3,
      });
      setGetcomics(updated);
      setGcMsg('GetComics settings saved.');
    } catch (err) {
      setGcErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleTestGetComics() {
    if (!getcomics) return;
    setGcMsg(null);
    setGcErr(null);
    setGcTesting(true);
    try {
      const updated = await api.updateGetComicsConfig({
        enabled: getcomics.enabled,
        base_url: getcomics.base_url,
        download_dir: getcomics.download_dir,
        remove_completed: getcomics.remove_completed,
        pixeldrain_enabled: getcomics.pixeldrain_enabled,
        speed_limit_kbps: getcomics.speed_limit_kbps,
        max_concurrent: getcomics.max_concurrent,
        max_retries: getcomics.max_retries ?? 3,
      });
      setGetcomics(updated);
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

  return (
    <div className="w-full space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">
            Indexers &amp; Download Sources
          </h1>
          <p className="mt-1 text-xs text-zinc-400">
            Connect to Prowlarr (e.g. <code className="font-mono">http://prowlarr:9696</code>),
            add manual Torznab / Newznab indexers, or enable optional direct download sources.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={() => setShowAdd(true)}
            className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
          >
            + Add Manual Indexer
          </button>
        )}
      </div>

      {prowlarr && (
        <form
          onSubmit={handleSaveProwlarr}
          className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5"
        >
          <div className="flex items-center justify-between">
            <div>
              <h2 className="text-sm font-semibold text-white">Prowlarr Integration</h2>
              <p className="text-xs text-zinc-400">
                Unified search across all your Prowlarr comic &amp; ebook indexers.
              </p>
            </div>
            <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
              <input
                type="checkbox"
                disabled={!isAdmin}
                checked={prowlarr.enabled}
                onChange={(e) => setProwlarr({ ...prowlarr, enabled: e.target.checked })}
                className="accent-amber-500"
              />
              <span className="text-zinc-200">Enabled</span>
            </label>
          </div>

          <div className="grid grid-cols-1 gap-3 text-xs sm:grid-cols-3">
            <div>
              <label className="mb-1 block text-zinc-400">Prowlarr URL</label>
              <input
                type="url"
                disabled={!isAdmin}
                value={prowlarr.url}
                onChange={(e) => setProwlarr({ ...prowlarr, url: e.target.value })}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
            </div>
            <div>
              <label className="mb-1 block text-zinc-400">
                API Key {prowlarr.has_api_key ? '(stored)' : ''}
              </label>
              <input
                type="password"
                disabled={!isAdmin}
                value={prowlarrKey}
                onChange={(e) => setProwlarrKey(e.target.value)}
                placeholder={prowlarr.has_api_key ? '••••••••••••••••' : 'Prowlarr API Key'}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
            </div>
            <div>
              <label className="mb-1 block text-zinc-400">Categories (Comics / Ebooks)</label>
              <input
                type="text"
                disabled={!isAdmin}
                value={prowlarr.categories}
                onChange={(e) => setProwlarr({ ...prowlarr, categories: e.target.value })}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
            </div>
          </div>

          {prowlarrMsg && <p className="text-xs font-medium text-emerald-400">{prowlarrMsg}</p>}
          {prowlarrErr && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {prowlarrErr}
            </p>
          )}

          {isAdmin && (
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
          )}
        </form>
      )}

      {gcLoadErr && !getcomics && (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-red-500/35 bg-red-500/10 p-4 text-xs text-red-200"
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
        <form
          onSubmit={handleSaveGetComics}
          className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5"
        >
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold text-white">
                  GetComics — Direct Download Source
                </h2>
                <span className="rounded-full border border-teal-500/35 bg-teal-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-teal-300">
                  Direct / DDL
                </span>
              </div>
              <p className="mt-1 text-xs text-zinc-400">
                Optional US comics direct download source (off by default). Guttarr resolves the
                main GetComics link (with optional Pixeldrain fallback), downloads the archive
                itself, and runs the normal import pipeline.
              </p>
            </div>
            <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
              <input
                type="checkbox"
                aria-label="Enable GetComics"
                disabled={!isAdmin}
                checked={getcomics.enabled}
                onChange={(e) => setGetcomics({ ...getcomics, enabled: e.target.checked })}
                className="accent-amber-500"
              />
              <span className="text-zinc-200">Enabled</span>
            </label>
          </div>

          <div className="grid grid-cols-1 gap-3 text-xs sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-zinc-400">Base URL</label>
              <input
                type="url"
                aria-label="GetComics Base URL"
                disabled={!isAdmin}
                value={getcomics.base_url}
                onChange={(e) => setGetcomics({ ...getcomics, base_url: e.target.value })}
                placeholder="https://getcomics.org"
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
            </div>
            <div>
              <label className="mb-1 block text-zinc-400">Download Directory (optional)</label>
              <div className="flex gap-1.5">
                <input
                  type="text"
                  aria-label="GetComics Download Directory"
                  disabled={!isAdmin}
                  value={getcomics.download_dir}
                  onChange={(e) => setGetcomics({ ...getcomics, download_dir: e.target.value })}
                  placeholder="(default: <data_dir>/downloads/direct)"
                  className="min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
                {isAdmin && (
                  <button
                    type="button"
                    onClick={() => setGcBrowseOpen(true)}
                    className="shrink-0 cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Browse…
                  </button>
                )}
              </div>
              <p className="mt-1 text-[11px] text-zinc-500">
                Pick a folder on your media volume to avoid cross-filesystem copies.
              </p>
            </div>
            <div>
              <label className="mb-1 block text-zinc-400">Max Concurrent Downloads</label>
              <select
                aria-label="Max Concurrent Direct Downloads"
                disabled={!isAdmin}
                value={getcomics.max_concurrent}
                onChange={(e) =>
                  setGetcomics({ ...getcomics, max_concurrent: Number(e.target.value) || 1 })
                }
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
              >
                <option value={1}>1 (Recommended)</option>
                <option value={2}>2 simultaneous</option>
                <option value={3}>3 simultaneous</option>
                <option value={4}>4 simultaneous</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-zinc-400">Speed Limit (KB/s)</label>
              <input
                type="number"
                min={0}
                step={1}
                aria-label="Direct Download Speed Limit (KB/s)"
                disabled={!isAdmin}
                value={getcomics.speed_limit_kbps}
                onChange={(e) => {
                  const raw = e.target.value.trim();
                  if (raw === '') {
                    setGetcomics({ ...getcomics, speed_limit_kbps: 0 });
                    return;
                  }
                  const parsed = Number(raw);
                  setGetcomics({
                    ...getcomics,
                    speed_limit_kbps:
                      Number.isFinite(parsed) && parsed >= 0 ? Math.floor(parsed) : 0,
                  });
                }}
                placeholder="0 (unlimited)"
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                {getcomics.speed_limit_kbps <= 0
                  ? '0 = Unlimited'
                  : getcomics.speed_limit_kbps >= 1024
                    ? `Capped at ${(getcomics.speed_limit_kbps / 1024).toFixed(1)} MB/s (${getcomics.speed_limit_kbps} KB/s) per active download`
                    : `Capped at ${getcomics.speed_limit_kbps} KB/s per active download`}
              </p>
              {isAdmin && (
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
                      onClick={() =>
                        setGetcomics({ ...getcomics, speed_limit_kbps: preset.value })
                      }
                      className={`cursor-pointer rounded-md border px-2 py-0.5 text-[10.5px] transition-colors ${
                        getcomics.speed_limit_kbps === preset.value
                          ? 'border-amber-500/60 bg-amber-500/15 text-amber-300'
                          : 'border-zinc-800 bg-zinc-950 text-zinc-400 hover:border-amber-500/50 hover:text-amber-300'
                      }`}
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              )}
            </div>
            <div>
              <label className="mb-1 block text-zinc-400">Max Automatic Retries</label>
              <input
                type="number"
                min={0}
                max={10}
                step={1}
                aria-label="Max Automatic Retries"
                disabled={!isAdmin}
                value={getcomics.max_retries ?? 3}
                onChange={(e) => {
                  const raw = e.target.value.trim();
                  if (raw === '') {
                    setGetcomics({ ...getcomics, max_retries: 0 });
                    return;
                  }
                  const parsed = Number(raw);
                  const clamped =
                    Number.isFinite(parsed) && parsed >= 0
                      ? Math.min(10, Math.floor(parsed))
                      : 0;
                  setGetcomics({ ...getcomics, max_retries: clamped });
                }}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
              <p className="mt-1 text-[11px] text-zinc-500">
                {(getcomics.max_retries ?? 3) === 0
                  ? 'Automatic retries disabled — failed direct downloads require manual Retry.'
                  : `Retries transient failures (network, timeout, HTTP 5xx, 429) up to ${getcomics.max_retries ?? 3} time(s) with backoff (30s → 2m → 5m).`}
              </p>
              {isAdmin && (
                <div className="mt-1.5 flex flex-wrap gap-1.5">
                  {[
                    { label: 'Disabled (0)', value: 0 },
                    { label: '3 (Default)', value: 3 },
                    { label: '5', value: 5 },
                  ].map((preset) => (
                    <button
                      key={preset.value}
                      type="button"
                      onClick={() => setGetcomics({ ...getcomics, max_retries: preset.value })}
                      className={`cursor-pointer rounded-md border px-2 py-0.5 text-[10.5px] transition-colors ${
                        (getcomics.max_retries ?? 3) === preset.value
                          ? 'border-amber-500/60 bg-amber-500/15 text-amber-300'
                          : 'border-zinc-800 bg-zinc-950 text-zinc-400 hover:border-amber-500/50 hover:text-amber-300'
                      }`}
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              )}
            </div>
          </div>

          <div className="space-y-2.5 text-xs">
            <div className="rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5">
              <label className="flex cursor-pointer items-start gap-2.5">
                <input
                  type="checkbox"
                  aria-label="Use Pixeldrain fallback"
                  disabled={!isAdmin}
                  checked={getcomics.pixeldrain_enabled}
                  onChange={(e) =>
                    setGetcomics({ ...getcomics, pixeldrain_enabled: e.target.checked })
                  }
                  className="mt-0.5 accent-amber-500"
                />
                <span>
                  <span className="font-medium text-zinc-100">Use Pixeldrain fallback</span>
                  <span className="mt-0.5 block text-[11px] text-zinc-400">
                    When the primary GetComics link is missing or fails, fall back to the
                    Pixeldrain mirror via Pixeldrain&apos;s official public API.
                  </span>
                </span>
              </label>
            </div>

            <div className="rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5">
              <label className="flex cursor-pointer items-start gap-2.5">
                <input
                  type="checkbox"
                  aria-label="Remove completed direct downloads after import"
                  disabled={!isAdmin}
                  checked={getcomics.remove_completed}
                  onChange={(e) =>
                    setGetcomics({ ...getcomics, remove_completed: e.target.checked })
                  }
                  className="mt-0.5 accent-amber-500"
                />
                <span>
                  <span className="font-medium text-zinc-100">
                    Remove completed downloads after import
                  </span>
                  <span className="mt-0.5 block text-[11px] text-zinc-400">
                    Matches Usenet behavior: deletes the temporary direct-download folder from disk
                    and clears the queue entry once every matched file has been imported.
                  </span>
                </span>
              </label>
            </div>
          </div>

          {gcMsg && <p className="text-xs font-medium text-emerald-400">{gcMsg}</p>}
          {gcErr && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {gcErr}
            </p>
          )}

          {isAdmin && (
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 pt-3">
              <button
                type="button"
                disabled={gcTesting}
                onClick={() => void handleTestGetComics()}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
              >
                {gcTesting ? 'Testing…' : 'Test GetComics'}
              </button>
              <button
                type="submit"
                className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
              >
                Save GetComics
              </button>
            </div>
          )}
        </form>
      )}

      {gcBrowseOpen && getcomics && (
        <FolderBrowserModal
          initialPath={getcomics.download_dir}
          title="Select Direct Download Directory"
          confirmLabel="Use This Folder"
          onSelect={(selected) => {
            setGetcomics({ ...getcomics, download_dir: selected });
            setGcBrowseOpen(false);
          }}
          onClose={() => setGcBrowseOpen(false)}
        />
      )}

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        {indexers.map((ix) => (
          <div
            key={ix.id}
            className="flex items-center justify-between rounded-2xl border border-zinc-800 bg-zinc-900/70 p-4 text-xs"
          >
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-semibold text-white">{ix.name}</span>
                <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono uppercase text-amber-400">
                  {ix.protocol}
                </span>
                {ix.prowlarr_id > 0 && (
                  <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-zinc-400">
                    Prowlarr
                  </span>
                )}
              </div>
              <div className="truncate font-mono text-zinc-500">{ix.url}</div>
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

      {showAdd && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
          <div role="dialog" aria-modal="true" className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6">
            <div className="flex items-center justify-between">
              <h2 className="text-base font-semibold text-white">Add Manual Indexer</h2>
              <button type="button" onClick={() => setShowAdd(false)} className="cursor-pointer text-xs text-zinc-400">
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
                <button type="button" onClick={() => setShowAdd(false)} className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-zinc-300">
                  Cancel
                </button>
                <button type="submit" className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 font-semibold text-zinc-950">
                  Add Indexer
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
