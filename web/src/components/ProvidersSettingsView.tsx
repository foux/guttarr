import { useCallback, useEffect, useState } from 'react';
import { api, type MetadataProviderConfig } from '../lib/api';

interface ProvidersSettingsViewProps {
  isAdmin: boolean;
}

export function ProvidersSettingsView({ isAdmin }: ProvidersSettingsViewProps) {
  const [providers, setProviders] = useState<MetadataProviderConfig[]>([]);
  const [apiKeys, setApiKeys] = useState<Record<string, string>>({});
  const [feedback, setFeedback] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [loading, setLoading] = useState(true);

  const loadProviders = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listProviders();
      setProviders(res.providers);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadProviders();
  }, [loadProviders]);

  function updateLocal(id: string, patch: Partial<MetadataProviderConfig>) {
    setProviders((prev) => prev.map((p) => (p.id === id ? { ...p, ...patch } : p)));
  }

  async function handleSave(p: MetadataProviderConfig) {
    try {
      const updated = await api.updateProvider(p.id, {
        enabled: p.enabled,
        base_url: p.base_url,
        api_key: apiKeys[p.id] || undefined,
        rate_limit_rpm: p.rate_limit_rpm,
        default_language_iso: p.default_language_iso,
      });
      setProviders((prev) => prev.map((x) => (x.id === p.id ? updated : x)));
      setApiKeys((prev) => ({ ...prev, [p.id]: '' }));
      setFeedback((prev) => ({ ...prev, [p.id]: { ok: true, text: 'Saved.' } }));
    } catch (err) {
      setFeedback((prev) => ({
        ...prev,
        [p.id]: { ok: false, text: err instanceof Error ? err.message : 'Save failed' },
      }));
    }
  }

  async function handleTest(id: string) {
    try {
      const res = await api.testProvider(id);
      setFeedback((prev) => ({
        ...prev,
        [id]: { ok: true, text: `${res.message} (${res.latency_ms}ms)` },
      }));
    } catch (err) {
      setFeedback((prev) => ({
        ...prev,
        [id]: { ok: false, text: err instanceof Error ? err.message : 'Connection failed' },
      }));
    }
  }

  if (loading) return <p className="text-sm text-zinc-500">Loading metadata providers…</p>;

  return (
    <div className="max-w-4xl space-y-5">
      <div>
        <h1 className="text-xl font-bold tracking-tight text-white">Metadata Providers</h1>
        <p className="mt-1 text-xs text-zinc-400">
          Configure scrapers and API clients. Each series binds to a primary metadata provider and
          can link secondary external IDs.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        {providers.map((p) => (
          <div key={p.id} className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-sm font-semibold text-white">{p.display_name}</h2>
                <p className="font-mono text-xs text-zinc-500">{p.id}</p>
              </div>
              <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs">
                <input
                  type="checkbox"
                  disabled={!isAdmin}
                  checked={p.enabled}
                  onChange={(e) => updateLocal(p.id, { enabled: e.target.checked })}
                  className="accent-amber-500"
                />
                <span className="text-zinc-200">Enabled</span>
              </label>
            </div>

            <div className="space-y-2.5 text-xs">
              <div>
                <label className="mb-1 block text-zinc-400">Base URL</label>
                <input
                  type="url"
                  disabled={!isAdmin}
                  value={p.base_url}
                  onChange={(e) => updateLocal(p.id, { base_url: e.target.value })}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-1.5 font-mono text-white"
                />
              </div>

              {p.id === 'comicvine' && (
                <div>
                  <label className="mb-1 block text-zinc-400">
                    API Key {p.has_api_key ? '(stored — leave blank to keep)' : ''}
                  </label>
                  <input
                    type="password"
                    disabled={!isAdmin}
                    value={apiKeys[p.id] ?? ''}
                    onChange={(e) => setApiKeys((prev) => ({ ...prev, [p.id]: e.target.value }))}
                    placeholder={p.has_api_key ? '••••••••••••••••' : 'Enter Comic Vine API key'}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-1.5 font-mono text-white"
                  />
                </div>
              )}

              <div>
                <label className="mb-1 block text-zinc-400">Rate Limit (requests / min)</label>
                <input
                  type="number"
                  min={1}
                  disabled={!isAdmin}
                  value={p.rate_limit_rpm}
                  onChange={(e) => updateLocal(p.id, { rate_limit_rpm: Number(e.target.value) })}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-1.5 font-mono text-white"
                />
              </div>

              <div>
                <label
                  htmlFor={`prov-lang-${p.id}`}
                  className="mb-1 block text-zinc-400"
                >
                  Default Language (ISO 639-1)
                </label>
                <input
                  id={`prov-lang-${p.id}`}
                  aria-label={`${p.display_name} default language`}
                  type="text"
                  maxLength={5}
                  disabled={!isAdmin}
                  value={p.default_language_iso ?? ''}
                  placeholder={p.id === 'bedetheque' ? 'fr' : 'en'}
                  onChange={(e) =>
                    updateLocal(p.id, { default_language_iso: e.target.value.toLowerCase() })
                  }
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-1.5 font-mono text-white"
                />
                <p className="mt-1 text-[11px] text-zinc-500">
                  Written as <code>&lt;LanguageISO&gt;</code> in ComicInfo.xml when a series has no
                  override.
                </p>
              </div>
            </div>

            {feedback[p.id] && (
              <p
                className={`text-xs font-medium ${
                  feedback[p.id].ok ? 'text-emerald-400' : 'text-red-400'
                }`}
              >
                {feedback[p.id].text}
              </p>
            )}

            {isAdmin && (
              <div className="flex items-center justify-between border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  onClick={() => void handleTest(p.id)}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Test Connection
                </button>
                <button
                  type="button"
                  onClick={() => void handleSave(p)}
                  className="cursor-pointer rounded-lg bg-amber-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                >
                  Save
                </button>
              </div>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}
