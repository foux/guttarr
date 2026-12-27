import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, type IndexerInfo, type ProwlarrConfig } from '../lib/api';

interface IndexersSettingsViewProps {
  isAdmin: boolean;
}

export function IndexersSettingsView({ isAdmin }: IndexersSettingsViewProps) {
  const [prowlarr, setProwlarr] = useState<ProwlarrConfig | null>(null);
  const [prowlarrKey, setProwlarrKey] = useState('');
  const [prowlarrMsg, setProwlarrMsg] = useState<string | null>(null);
  const [prowlarrErr, setProwlarrErr] = useState<string | null>(null);

  const [indexers, setIndexers] = useState<IndexerInfo[]>([]);
  const [showAdd, setShowAdd] = useState(false);
  const [name, setName] = useState('');
  const [protocol, setProtocol] = useState<'torznab' | 'newznab'>('torznab');
  const [url, setUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [categories, setCategories] = useState('7030,7020');

  const loadAll = useCallback(async () => {
    const [pCfg, ixRes] = await Promise.all([api.getProwlarrConfig(), api.listIndexers()]);
    setProwlarr(pCfg);
    setIndexers(ixRes.indexers);
  }, []);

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
    <div className="max-w-5xl space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Indexers &amp; Prowlarr</h1>
          <p className="mt-1 text-xs text-zinc-400">
            Connect directly to Prowlarr (e.g. <code className="font-mono">http://prowlarr:9696</code>)
            or add manual Torznab / Newznab indexers.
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
