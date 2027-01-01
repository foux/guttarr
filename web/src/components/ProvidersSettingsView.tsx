import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, type MetadataProviderConfig } from '../lib/api';
import { LANGUAGE_ISO_OPTIONS } from '../lib/languages';
import { ModalDialog } from './ModalDialog';

interface ProvidersSettingsViewProps {
  isAdmin: boolean;
}

function resolveAuthType(p: MetadataProviderConfig): 'none' | 'api_key' | 'basic' {
  return p.auth_type ?? (p.id === 'comicvine' ? 'api_key' : 'none');
}

function isMissingCredentials(p: MetadataProviderConfig, pendingSecret = ''): boolean {
  const authType = resolveAuthType(p);
  const requiresAuth = p.requires_auth ?? authType !== 'none';
  if (!requiresAuth) return false;
  if (authType === 'basic' && !(p.username ?? '').trim()) return true;
  return !p.has_api_key && !pendingSecret.trim();
}

export function ProvidersSettingsView({ isAdmin }: ProvidersSettingsViewProps) {
  const [providers, setProviders] = useState<MetadataProviderConfig[]>([]);
  const [feedback, setFeedback] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [loading, setLoading] = useState(true);

  const [editing, setEditing] = useState<MetadataProviderConfig | null>(null);
  const [draftSecret, setDraftSecret] = useState('');
  const [pendingIds, setPendingIds] = useState<Record<string, boolean>>({});
  const [modalError, setModalError] = useState<string | null>(null);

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

  function setPending(id: string, active: boolean) {
    setPendingIds((prev) => {
      if (active) return { ...prev, [id]: true };
      const { [id]: _removed, ...rest } = prev;
      return rest;
    });
  }

  function openConfigure(p: MetadataProviderConfig, forceEnabled?: boolean) {
    if (pendingIds[p.id]) return;
    setEditing({ ...p, enabled: forceEnabled ?? p.enabled });
    setDraftSecret('');
    setModalError(null);
  }

  function closeConfigure() {
    if (editing && pendingIds[editing.id]) return;
    setEditing(null);
    setDraftSecret('');
    setModalError(null);
  }

  async function handleQuickToggle(p: MetadataProviderConfig, nextEnabled: boolean) {
    if (!isAdmin || pendingIds[p.id]) return;
    if (nextEnabled && isMissingCredentials(p)) {
      openConfigure(p, true);
      return;
    }
    setPending(p.id, true);
    try {
      const updated = await api.updateProvider(p.id, {
        enabled: nextEnabled,
        base_url: p.base_url,
        username: p.username,
        rate_limit_rpm: p.rate_limit_rpm,
        default_language_iso: p.default_language_iso,
      });
      setProviders((prev) => prev.map((x) => (x.id === p.id ? updated : x)));
      setFeedback((prev) => ({
        ...prev,
        [p.id]: { ok: true, text: nextEnabled ? 'Enabled.' : 'Disabled.' },
      }));
    } catch (err) {
      setFeedback((prev) => ({
        ...prev,
        [p.id]: { ok: false, text: err instanceof Error ? err.message : 'Update failed' },
      }));
    } finally {
      setPending(p.id, false);
    }
  }

  async function handleSaveModal(e: FormEvent) {
    e.preventDefault();
    if (!editing || pendingIds[editing.id]) return;
    setPending(editing.id, true);
    setModalError(null);
    try {
      const updated = await api.updateProvider(editing.id, {
        enabled: editing.enabled,
        base_url: editing.base_url,
        username: editing.username,
        api_key: draftSecret || undefined,
        rate_limit_rpm: editing.rate_limit_rpm,
        default_language_iso: editing.default_language_iso,
      });
      setProviders((prev) => prev.map((x) => (x.id === editing.id ? updated : x)));
      setFeedback((prev) => ({ ...prev, [editing.id]: { ok: true, text: 'Saved.' } }));
      setEditing(null);
      setDraftSecret('');
    } catch (err) {
      setModalError(err instanceof Error ? err.message : 'Save failed');
    } finally {
      setPending(editing.id, false);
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

  if (loading) return <p className="text-xs text-zinc-500">Loading metadata providers…</p>;

  const enabledCount = providers.filter((p) => p.enabled).length;

  return (
    <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
      <div>
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-sm font-semibold text-white">Metadata Providers</h2>
          <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[10.5px] text-zinc-300">
            {enabledCount}/{providers.length} enabled
          </span>
        </div>
        <p className="mt-1 text-xs text-zinc-400">
          Enable scrapers and API clients. Each series binds to a primary provider and can link
          secondary external IDs.
        </p>
      </div>

      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        {providers.map((p) => {
          const authType = resolveAuthType(p);
          const requiresAuth = p.requires_auth ?? authType !== 'none';
          const missingCreds = isMissingCredentials(p);
          const lang = (p.default_language_iso ?? (p.id === 'bedetheque' ? 'fr' : 'en')).toUpperCase();

          return (
            <div
              key={p.id}
              className={`flex flex-col gap-3 rounded-xl border p-4 transition-colors ${
                p.enabled
                  ? 'border-zinc-800 bg-zinc-950/60'
                  : 'border-zinc-800/70 bg-zinc-950/35 opacity-75'
              }`}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <h3 className="text-sm font-semibold text-white">{p.display_name}</h3>
                    <span
                      className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                        p.enabled
                          ? 'bg-emerald-500/15 text-emerald-300'
                          : 'bg-zinc-800 text-zinc-400'
                      }`}
                    >
                      {p.enabled ? 'Enabled' : 'Disabled'}
                    </span>
                    {!requiresAuth ? (
                      <span className="rounded-full bg-zinc-800/90 px-2 py-0.5 text-[10px] text-zinc-400">
                        No credentials
                      </span>
                    ) : missingCreds ? (
                      <span className="rounded-full bg-amber-500/15 px-2 py-0.5 text-[10px] text-amber-300">
                        {authType === 'basic' ? 'Credentials required' : 'API key required'}
                      </span>
                    ) : (
                      <span className="rounded-full bg-sky-500/15 px-2 py-0.5 text-[10px] text-sky-300">
                        {authType === 'basic' ? 'Credentials set' : 'API key set'}
                      </span>
                    )}
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-2 text-xs text-zinc-400">
                    <span>
                      Lang: <strong className="font-mono text-zinc-200">{lang}</strong>
                    </span>
                    <span className="text-zinc-600">·</span>
                    <span>{p.rate_limit_rpm} req/min</span>
                  </div>
                </div>

                <label className="inline-flex shrink-0 cursor-pointer items-center gap-1.5 text-xs">
                  <input
                    type="checkbox"
                    aria-label={`Enable ${p.display_name}`}
                    disabled={!isAdmin || Boolean(pendingIds[p.id])}
                    checked={p.enabled}
                    onChange={(e) => void handleQuickToggle(p, e.target.checked)}
                    className="h-4 w-4 accent-amber-500"
                  />
                </label>
              </div>

              <div className="truncate font-mono text-[11px] text-zinc-500">{p.base_url}</div>

              {p.enabled && missingCreds && (
                <p className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-2.5 py-1.5 text-[11px] text-amber-300">
                  Credentials are required before searching or refreshing metadata with{' '}
                  {p.display_name}.
                </p>
              )}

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
                <div className="mt-auto flex items-center justify-between border-t border-zinc-800/80 pt-2.5">
                  <button
                    type="button"
                    onClick={() => void handleTest(p.id)}
                    className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1 text-xs font-medium text-zinc-300 hover:bg-zinc-800 hover:text-white"
                  >
                    Test
                  </button>
                  <button
                    type="button"
                    aria-label={`Configure ${p.display_name}`}
                    disabled={Boolean(pendingIds[p.id])}
                    onClick={() => openConfigure(p)}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    Configure
                  </button>
                </div>
              )}
            </div>
          );
        })}
      </div>

      <ModalDialog
        open={Boolean(editing)}
        onClose={closeConfigure}
        ariaLabel={editing ? `Configure ${editing.display_name}` : undefined}
        maxWidthClass="max-w-md"
      >
        {editing && (
          <>
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">
                Configure {editing.display_name}
              </h3>
              <button
                type="button"
                onClick={closeConfigure}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            {modalError && (
              <div role="alert" className="rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300">
                {modalError}
              </div>
            )}

            <form onSubmit={handleSaveModal} className="space-y-3 text-xs">
              <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-200">
                <input
                  type="checkbox"
                  checked={editing.enabled}
                  onChange={(e) => setEditing({ ...editing, enabled: e.target.checked })}
                  className="h-4 w-4 accent-amber-500"
                />
                <span className="font-medium">Enabled</span>
              </label>

              <div>
                <label className="mb-1 block text-zinc-400">Base URL</label>
                <input
                  type="url"
                  value={editing.base_url}
                  onChange={(e) => setEditing({ ...editing, base_url: e.target.value })}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              {resolveAuthType(editing) === 'basic' && (
                <>
                  <div>
                    <label htmlFor={`prov-user-${editing.id}`} className="mb-1 block text-zinc-400">
                      Username
                    </label>
                    <input
                      id={`prov-user-${editing.id}`}
                      aria-label={`${editing.display_name} username`}
                      type="text"
                      value={editing.username ?? ''}
                      onChange={(e) => setEditing({ ...editing, username: e.target.value })}
                      placeholder={`Enter ${editing.display_name} username`}
                      className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                    />
                  </div>
                  <div>
                    <label htmlFor={`prov-pass-${editing.id}`} className="mb-1 block text-zinc-400">
                      Password {editing.has_api_key ? '(stored — leave blank to keep)' : ''}
                    </label>
                    <input
                      id={`prov-pass-${editing.id}`}
                      aria-label={`${editing.display_name} password`}
                      type="password"
                      value={draftSecret}
                      onChange={(e) => setDraftSecret(e.target.value)}
                      placeholder={
                        editing.has_api_key
                          ? '••••••••••••••••'
                          : `Enter ${editing.display_name} password`
                      }
                      className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                    />
                  </div>
                </>
              )}

              {resolveAuthType(editing) === 'api_key' && (
                <div>
                  <label htmlFor={`prov-key-${editing.id}`} className="mb-1 block text-zinc-400">
                    API Key {editing.has_api_key ? '(stored — leave blank to keep)' : ''}
                  </label>
                  <input
                    id={`prov-key-${editing.id}`}
                    aria-label={`${editing.display_name} API key`}
                    type="password"
                    value={draftSecret}
                    onChange={(e) => setDraftSecret(e.target.value)}
                    placeholder={
                      editing.has_api_key
                        ? '••••••••••••••••'
                        : `Enter ${editing.display_name} API key`
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                </div>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label htmlFor={`prov-lang-${editing.id}`} className="mb-1 block text-zinc-400">
                    Default Language (ISO 639-1)
                  </label>
                  <select
                    id={`prov-lang-${editing.id}`}
                    aria-label={`${editing.display_name} default language`}
                    value={
                      editing.default_language_iso ?? (editing.id === 'bedetheque' ? 'fr' : 'en')
                    }
                    onChange={(e) =>
                      setEditing({
                        ...editing,
                        default_language_iso: e.target.value.toLowerCase(),
                      })
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  >
                    {LANGUAGE_ISO_OPTIONS.map((opt) => (
                      <option key={opt.code} value={opt.code}>
                        {opt.label}
                      </option>
                    ))}
                    {editing.default_language_iso &&
                      !LANGUAGE_ISO_OPTIONS.some((opt) => opt.code === editing.default_language_iso) && (
                        <option value={editing.default_language_iso}>
                          {editing.default_language_iso}
                        </option>
                      )}
                  </select>
                </div>

                <div>
                  <label className="mb-1 block text-zinc-400">Rate Limit (req / min)</label>
                  <input
                    type="number"
                    min={1}
                    value={editing.rate_limit_rpm}
                    onChange={(e) =>
                      setEditing({ ...editing, rate_limit_rpm: Number(e.target.value) })
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                </div>
              </div>

              <p className="text-[11px] text-zinc-500">
                Written as <code>&lt;LanguageISO&gt;</code> in ComicInfo.xml when a series has no
                override.
              </p>

              {feedback[editing.id] && (
                <p
                  className={`text-xs font-medium ${
                    feedback[editing.id].ok ? 'text-emerald-400' : 'text-red-400'
                  }`}
                >
                  {feedback[editing.id].text}
                </p>
              )}

              <div className="flex items-center justify-between border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  onClick={() => void handleTest(editing.id)}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Test Connection
                </button>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={closeConfigure}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-zinc-300"
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    disabled={Boolean(pendingIds[editing.id])}
                    className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                  >
                    {pendingIds[editing.id] ? 'Saving…' : 'Save'}
                  </button>
                </div>
              </div>
            </form>
          </>
        )}
      </ModalDialog>
    </section>
  );
}
