import { useCallback, useEffect, useState } from 'react';
import {
  api,
  formatBytes,
  type DownloadClientInfo,
  type RemotePathMapping,
  type RSSPackPolicy,
  type RSSSyncResult,
  type ScheduledTask,
} from '../lib/api';

interface Props {
  isAdmin: boolean;
}

const PACK_POLICY_OPTIONS: Array<{
  value: RSSPackPolicy;
  title: string;
  badge?: string;
  description: string;
}> = [
  {
    value: 'skip',
    title: 'Ignore packs — single issues only',
    badge: 'Default',
    description:
      'Safest option: avoids downloading large multi-volume packs for a single missing issue.',
  },
  {
    value: 'majority',
    title: 'Grab if ≥ 50% of pack issues are wanted',
    description:
      'Auto-grabs packs only when at least half of their covered volumes are monitored & missing.',
  },
  {
    value: 'any_wanted',
    title: 'Grab if at least 1 wanted issue is covered',
    description:
      'Auto-import skips already-owned files and imports only the missing issue(s) from the pack.',
  },
];

function packPolicyLabel(policy: RSSPackPolicy): string {
  switch (policy) {
    case 'majority':
      return '≥50% wanted';
    case 'any_wanted':
      return 'Any wanted';
    default:
      return 'Ignore packs';
  }
}

export function AutomationSettingsView({ isAdmin }: Props) {
  const [tasks, setTasks] = useState<ScheduledTask[]>([]);
  const [mappings, setMappings] = useState<RemotePathMapping[]>([]);
  const [clients, setClients] = useState<DownloadClientInfo[]>([]);
  const [packPolicy, setPackPolicy] = useState<RSSPackPolicy>('skip');
  const [minSeeders, setMinSeeders] = useState<number>(0);
  const [savingRSS, setSavingRSS] = useState(false);

  const [previewOpen, setPreviewOpen] = useState(false);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [previewResult, setPreviewResult] = useState<RSSSyncResult | null>(null);
  const [previewTab, setPreviewTab] = useState<'matched' | 'all'>('matched');

  const [loading, setLoading] = useState(true);
  const [runningId, setRunningId] = useState<string | null>(null);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [clientId, setClientId] = useState('');
  const [remotePath, setRemotePath] = useState('');
  const [localPath, setLocalPath] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [tRes, mRes, cRes, rssRes] = await Promise.all([
        api.listTasks(),
        api.listPathMappings(),
        api.listDownloadClients(),
        api.getRSSSettings(),
      ]);
      setTasks(tRes.items ?? []);
      setMappings(mRes.items ?? []);
      const cList = cRes.clients ?? [];
      setClients(cList);
      if (cList.length > 0 && !clientId) {
        setClientId(cList[0].id);
      }
      if (rssRes) {
        setPackPolicy(rssRes.pack_policy || 'skip');
        setMinSeeders(rssRes.min_seeders ?? 0);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load automation settings');
    } finally {
      setLoading(false);
    }
  }, [clientId]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!previewOpen) return;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setPreviewOpen(false);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [previewOpen]);

  async function handleUpdateTask(task: ScheduledTask, enabled: boolean, intervalMinutes: number) {
    setError(null);
    try {
      const updated = await api.updateTask(task.id, { enabled, interval_minutes: intervalMinutes });
      setTasks((prev) => prev.map((t) => (t.id === task.id ? updated : t)));
      setFeedback(`Updated "${task.name}"`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to update task');
    }
  }

  async function handleRunNow(task: ScheduledTask) {
    setRunningId(task.id);
    setError(null);
    setFeedback(null);
    try {
      const updated = await api.runTaskNow(task.id);
      setTasks((prev) => prev.map((t) => (t.id === task.id ? updated : t)));
      setFeedback(`${task.name}: ${updated.last_message || 'done'}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Task failed');
    } finally {
      setRunningId(null);
    }
  }

  async function handleSaveRSSRules() {
    setSavingRSS(true);
    setError(null);
    setFeedback(null);
    try {
      const saved = await api.updateRSSSettings({
        pack_policy: packPolicy,
        min_seeders: Math.max(0, minSeeders),
      });
      setPackPolicy(saved.pack_policy);
      setMinSeeders(saved.min_seeders);
      setFeedback(
        `Saved RSS Sync rules (${packPolicyLabel(saved.pack_policy)}, min seeders: ${saved.min_seeders}).`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save RSS Sync rules');
    } finally {
      setSavingRSS(false);
    }
  }

  async function handleOpenPreview() {
    setPreviewOpen(true);
    setPreviewLoading(true);
    setPreviewError(null);
    setPreviewTab('matched');
    try {
      const res = await api.previewRSSSync({
        pack_policy: packPolicy,
        min_seeders: Math.max(0, minSeeders),
      });
      setPreviewResult(res);
    } catch (err) {
      setPreviewError(err instanceof Error ? err.message : 'Failed to fetch RSS preview');
    } finally {
      setPreviewLoading(false);
    }
  }

  async function handleRunRSSFromModal() {
    setPreviewOpen(false);
    const rssTask = tasks.find((t) => t.id === 'rss_sync');
    if (rssTask) {
      await handleRunNow(rssTask);
    }
  }

  async function handleAddMapping(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await api.createPathMapping({
        client_id: clientId,
        remote_path: remotePath,
        local_path: localPath,
      });
      setRemotePath('');
      setLocalPath('');
      setFeedback('Remote path mapping added');
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to add mapping');
    }
  }

  async function handleDeleteMapping(id: string) {
    setError(null);
    try {
      await api.deletePathMapping(id);
      setMappings((prev) => prev.filter((m) => m.id !== id));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete mapping');
    }
  }

  if (loading) {
    return <div className="text-sm text-zinc-500">Loading automation settings…</div>;
  }

  const matchedPreviewItems = (previewResult?.items ?? []).filter(
    (it) => it.decision !== 'unmatched',
  );
  const visiblePreviewItems =
    previewTab === 'matched' ? matchedPreviewItems : (previewResult?.items ?? []);

  return (
    <div className="w-full space-y-6">
      <div>
        <h1 className="text-2xl font-bold tracking-tight text-white">
          Automation &amp; Scheduled Tasks
        </h1>
        <p className="mt-1 text-sm text-zinc-400">
          Background jobs for RSS Sync, completed download importing, metadata refresh, and manual
          wanted search.
        </p>
      </div>

      {feedback && (
        <div className="flex items-center justify-between gap-2 rounded-xl border border-emerald-500/40 bg-emerald-500/10 p-3 text-xs text-emerald-300">
          <span>{feedback}</span>
          <button
            type="button"
            onClick={() => setFeedback(null)}
            className="cursor-pointer opacity-70 hover:opacity-100"
          >
            ✕
          </button>
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {/* Scheduled Jobs */}
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/60">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-800 px-5 py-3.5">
          <div>
            <h2 className="text-sm font-semibold text-white">Scheduled Jobs</h2>
            <p className="mt-0.5 text-xs text-zinc-400">
              RSS Sync polls recent indexer feeds automatically; Search Wanted stays available for
              manual backfills.
            </p>
          </div>
          {isAdmin && (
            <button
              type="button"
              onClick={() => void handleOpenPreview()}
              className="cursor-pointer rounded-xl border border-amber-500/40 bg-amber-500/15 px-3.5 py-1.5 text-xs font-medium text-amber-200 hover:bg-amber-500/25"
            >
              👁 Preview RSS Feed (Dry-Run)
            </button>
          )}
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-800 bg-zinc-950/60 text-zinc-400">
              <tr>
                <th className="px-4 py-2.5 font-medium">Enabled</th>
                <th className="px-4 py-2.5 font-medium">Task</th>
                <th className="px-4 py-2.5 font-medium">Interval</th>
                <th className="px-4 py-2.5 font-medium">Last Run</th>
                <th className="px-4 py-2.5 font-medium">Status</th>
                {isAdmin && <th className="px-4 py-2.5 text-right font-medium">Actions</th>}
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-800/70">
              {tasks.map((t) => {
                const isRSS = t.id === 'rss_sync';
                const isSearchWanted = t.id === 'search_wanted';
                return (
                  <tr
                    key={t.id}
                    className={`hover:bg-zinc-800/20 ${isSearchWanted && !t.enabled ? 'opacity-80' : ''}`}
                  >
                    <td className="px-4 py-3">
                      <input
                        type="checkbox"
                        aria-label={`Enable ${t.name}`}
                        disabled={!isAdmin}
                        checked={t.enabled}
                        onChange={(e) =>
                          void handleUpdateTask(t, e.target.checked, t.interval_minutes)
                        }
                        className="h-4 w-4 cursor-pointer accent-amber-500"
                      />
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex flex-wrap items-center gap-2 font-semibold text-white">
                        <span>{t.name}</span>
                        {isRSS && (
                          <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 text-[10px] font-medium text-amber-300">
                            Primary
                          </span>
                        )}
                        {isSearchWanted && (
                          <span className="rounded-full border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[10px] font-medium text-zinc-400">
                            Manual fallback
                          </span>
                        )}
                      </div>
                      <div className="mt-0.5 text-zinc-400">{t.description}</div>
                    </td>
                    <td className="px-4 py-3">
                      <select
                        aria-label={`Interval for ${t.name}`}
                        disabled={!isAdmin}
                        value={t.interval_minutes}
                        onChange={(e) => void handleUpdateTask(t, t.enabled, Number(e.target.value))}
                        className="rounded-lg border border-zinc-700 bg-zinc-950 px-2 py-1 text-xs text-zinc-200"
                      >
                        {!isRSS && <option value={2}>Every 2 min</option>}
                        <option value={5}>{isRSS ? 'Every 5 min (min)' : 'Every 5 min'}</option>
                        <option value={15}>Every 15 min</option>
                        <option value={30}>Every 30 min</option>
                        <option value={60}>Every 1h</option>
                        <option value={360}>Every 6h</option>
                        <option value={720}>Every 12h</option>
                        <option value={1440}>Every 24h</option>
                      </select>
                    </td>
                    <td className="whitespace-nowrap px-4 py-3 font-mono text-zinc-400">
                      {t.last_run_at ? new Date(t.last_run_at).toLocaleString() : 'Never'}
                    </td>
                    <td className="px-4 py-3">
                      <span
                        className={`inline-block rounded-full px-2.5 py-0.5 font-mono ${
                          t.last_status === 'ok'
                            ? 'bg-emerald-500/15 text-emerald-300'
                            : t.last_status === 'error'
                              ? 'bg-red-500/15 text-red-300'
                              : t.last_status === 'running'
                                ? 'bg-sky-500/15 text-sky-300'
                                : 'bg-zinc-800 text-zinc-400'
                        }`}
                      >
                        {t.last_message ? `${t.last_status} · ${t.last_message}` : t.last_status}
                      </span>
                    </td>
                    {isAdmin && (
                      <td className="whitespace-nowrap px-4 py-3 text-right">
                        <div className="inline-flex items-center gap-1.5">
                          {isRSS && (
                            <button
                              type="button"
                              onClick={() => void handleOpenPreview()}
                              className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-2.5 py-1.5 text-xs font-medium text-amber-200 hover:bg-amber-500/25"
                            >
                              👁 Preview
                            </button>
                          )}
                          <button
                            type="button"
                            disabled={runningId === t.id}
                            onClick={() => void handleRunNow(t)}
                            className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
                          >
                            {runningId === t.id ? 'Running…' : '▶ Run Now'}
                          </button>
                        </div>
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>

      {/* Auto-Grab & Pack Rules (RSS Sync & Auto-Search Wanted) */}
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/60">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-800 px-5 py-3.5">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-sm font-semibold text-white">Auto-Grab &amp; Pack Rules</h2>
              <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 text-[10px] font-medium text-amber-300">
                RSS Sync &amp; Auto-Search Wanted
              </span>
            </div>
            <p className="mt-0.5 text-xs text-zinc-400">
              Shared pack policy and seeder filter used by both RSS Sync and Auto-Search Wanted. In
              Auto-Search Wanted, single-issue releases always take priority and packs are only
              grabbed as a fallback (once per pack).
            </p>
          </div>
          {isAdmin && (
            <button
              type="button"
              disabled={savingRSS}
              onClick={() => void handleSaveRSSRules()}
              className="cursor-pointer rounded-xl bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
            >
              {savingRSS ? 'Saving…' : 'Save RSS Rules'}
            </button>
          )}
        </div>

        <div className="grid gap-5 p-5 md:grid-cols-2">
          <div className="space-y-2">
            <div className="text-xs font-semibold text-zinc-200">
              Multi-volume pack policy (e.g. T01–T05)
            </div>
            <div className="space-y-2">
              {PACK_POLICY_OPTIONS.map((opt) => {
                const active = packPolicy === opt.value;
                return (
                  <label
                    key={opt.value}
                    className={`flex cursor-pointer items-start gap-2.5 rounded-xl border p-3 transition ${
                      active
                        ? 'border-amber-500/50 bg-amber-500/10'
                        : 'border-zinc-800 bg-zinc-950/60 hover:border-zinc-700'
                    }`}
                  >
                    <input
                      type="radio"
                      name="rss_pack_policy"
                      disabled={!isAdmin}
                      value={opt.value}
                      checked={active}
                      onChange={() => setPackPolicy(opt.value)}
                      className="mt-0.5 accent-amber-500"
                    />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2 text-xs font-semibold text-white">
                        <span>{opt.title}</span>
                        {opt.badge && (
                          <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[10px] font-medium text-zinc-400">
                            {opt.badge}
                          </span>
                        )}
                      </div>
                      <p className="mt-0.5 text-[11px] text-zinc-400">{opt.description}</p>
                    </div>
                  </label>
                );
              })}
            </div>
          </div>

          <div className="space-y-3">
            <div className="space-y-1.5">
              <label htmlFor="rss-min-seeders" className="block text-xs font-semibold text-zinc-200">
                Minimum seeders (torrents)
              </label>
              <div className="flex flex-wrap items-center gap-2.5">
                <input
                  id="rss-min-seeders"
                  type="number"
                  min={0}
                  max={100}
                  disabled={!isAdmin}
                  value={minSeeders}
                  onChange={(e) => setMinSeeders(Math.max(0, Number(e.target.value) || 0))}
                  className="w-24 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-1.5 font-mono text-xs text-white focus:border-amber-500 focus:outline-none"
                />
                <span className="rounded-full border border-sky-500/30 bg-sky-500/10 px-2.5 py-0.5 text-[11px] text-sky-300">
                  0 = allow brand-new uploads
                </span>
              </div>
              <p className="text-[11px] text-zinc-400">
                Keep at <strong className="text-zinc-200">0</strong> (recommended) so freshly pushed
                RSS releases are grabbed before the tracker updates its seeder count. When multiple
                releases match the same issue, Guttarr prefers better formats (
                <code className="text-amber-300">CBZ &gt; CBR &gt; PDF</code>) and higher seeders.
              </p>
            </div>

            <div className="rounded-xl border border-dashed border-zinc-700 bg-zinc-950/50 p-3 text-[11px] text-zinc-400">
              <strong className="text-zinc-200">Automatic per-series language filter:</strong>{' '}
              Releases with a detected language different from the series&apos;s effective language
              (set in Series Detail or inherited from its metadata provider, e.g.{' '}
              <code className="text-zinc-300">FR</code> vs{' '}
              <code className="text-zinc-300">DE</code>/<code className="text-zinc-300">JA</code>/
              <code className="text-zinc-300">EN</code>) are automatically rejected. Untagged
              releases are allowed.
            </div>
          </div>
        </div>
      </div>

      {/* Remote Path Mappings */}
      <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/60 p-5">
        <div>
          <h2 className="text-sm font-semibold text-white">Remote Path Mappings</h2>
          <p className="mt-0.5 text-xs text-zinc-400">
            Translate download paths reported by qBittorrent / SABnzbd / NZBGet (e.g.{' '}
            <code className="text-zinc-300">/downloads</code>) to local paths inside the Guttarr
            container (e.g. <code className="text-zinc-300">/datas/downloads</code>).
          </p>
        </div>

        {mappings.length > 0 && (
          <div className="divide-y divide-zinc-800 rounded-xl border border-zinc-800 bg-zinc-950/60 text-xs">
            {mappings.map((m) => (
              <div
                key={m.id}
                className="flex flex-wrap items-center justify-between gap-2 px-4 py-3"
              >
                <div className="space-y-0.5">
                  <div className="font-semibold text-white">{m.client_name || m.client_id}</div>
                  <div className="font-mono text-zinc-400">
                    {m.remote_path} <span className="text-amber-400">→</span> {m.local_path}
                  </div>
                </div>
                {isAdmin && (
                  <button
                    type="button"
                    onClick={() => void handleDeleteMapping(m.id)}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-2.5 py-1 text-xs text-red-300 hover:bg-red-500/10"
                  >
                    Delete
                  </button>
                )}
              </div>
            ))}
          </div>
        )}

        {isAdmin && (
          <form onSubmit={handleAddMapping} className="grid gap-3 sm:grid-cols-4">
            <select
              value={clientId}
              onChange={(e) => setClientId(e.target.value)}
              className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-zinc-200"
            >
              {clients.length === 0 && <option value="">No download clients</option>}
              {clients.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name} ({c.client_type})
                </option>
              ))}
            </select>
            <input
              type="text"
              required
              placeholder="Remote path (e.g. /downloads)"
              value={remotePath}
              onChange={(e) => setRemotePath(e.target.value)}
              className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
            />
            <input
              type="text"
              required
              placeholder="Local path (e.g. /datas/downloads)"
              value={localPath}
              onChange={(e) => setLocalPath(e.target.value)}
              className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
            />
            <button
              type="submit"
              disabled={!clientId}
              className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
            >
              + Add Mapping
            </button>
          </form>
        )}
      </div>

      {/* RSS Sync Dry-Run Preview Modal */}
      {previewOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center overflow-hidden overscroll-contain bg-black/75 p-3 sm:p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) setPreviewOpen(false);
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="RSS Sync Preview"
            className="flex max-h-[88vh] w-full max-w-5xl flex-col overflow-hidden rounded-2xl border border-zinc-700 bg-zinc-900 shadow-2xl"
          >
            <div className="flex items-start justify-between gap-3 border-b border-zinc-800 px-5 py-4">
              <div>
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="text-base font-semibold text-white">
                    RSS Sync Preview (Dry-Run)
                  </h2>
                  <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 font-mono text-[11px] text-amber-200">
                    Packs: {packPolicyLabel(packPolicy)} · Min seeders: {minSeeders} · Lang:
                    per-series
                  </span>
                </div>
                <p className="mt-0.5 text-xs text-zinc-400">
                  Live evaluation of recent releases from Prowlarr, enabled indexers &amp; GetComics
                  against monitored wanted issues. Nothing is downloaded in preview mode.
                </p>
              </div>
              <button
                type="button"
                onClick={() => setPreviewOpen(false)}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs text-zinc-300 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <div className="flex-1 space-y-4 overflow-y-auto overscroll-contain p-5">
              {previewLoading ? (
                <div className="py-10 text-center text-xs text-zinc-400">
                  Fetching live RSS feed from Prowlarr &amp; indexers…
                </div>
              ) : previewError ? (
                <div className="rounded-xl border border-red-500/40 bg-red-500/10 p-4 text-xs text-red-300">
                  {previewError}
                </div>
              ) : previewResult ? (
                <>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex flex-wrap items-center gap-2 text-xs">
                      <span className="rounded-full border border-zinc-700 bg-zinc-800 px-2.5 py-0.5 font-mono text-zinc-300">
                        Scanned: {previewResult.scanned_count}
                      </span>
                      <span className="rounded-full border border-emerald-500/35 bg-emerald-500/15 px-2.5 py-0.5 font-mono text-emerald-300">
                        ✓ Would Grab: {previewResult.grab_count}
                      </span>
                      <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 font-mono text-amber-300">
                        ⏭ Skipped: {previewResult.skipped_count}
                      </span>
                      <span className="rounded-full border border-zinc-700 bg-zinc-800 px-2.5 py-0.5 font-mono text-zinc-400">
                        Unmatched: {previewResult.unmatched_count}
                      </span>
                    </div>

                    <div className="inline-flex rounded-xl border border-zinc-800 bg-zinc-950 p-1 text-xs">
                      <button
                        type="button"
                        onClick={() => setPreviewTab('matched')}
                        className={`cursor-pointer rounded-lg px-3 py-1 font-medium ${
                          previewTab === 'matched'
                            ? 'bg-zinc-800 text-white'
                            : 'text-zinc-400 hover:text-zinc-200'
                        }`}
                      >
                        Matched &amp; Decisions ({matchedPreviewItems.length})
                      </button>
                      <button
                        type="button"
                        onClick={() => setPreviewTab('all')}
                        className={`cursor-pointer rounded-lg px-3 py-1 font-medium ${
                          previewTab === 'all'
                            ? 'bg-zinc-800 text-white'
                            : 'text-zinc-400 hover:text-zinc-200'
                        }`}
                      >
                        All RSS Items ({previewResult.items.length})
                      </button>
                    </div>
                  </div>

                  {visiblePreviewItems.length === 0 ? (
                    <div className="rounded-xl border border-zinc-800 bg-zinc-950/60 p-8 text-center text-xs text-zinc-400">
                      {previewResult.scanned_count === 0
                        ? 'No RSS items returned by Prowlarr or enabled indexers.'
                        : 'No items in the current RSS feed matched your monitored library series.'}
                    </div>
                  ) : (
                    <div className="overflow-hidden rounded-xl border border-zinc-800 bg-zinc-950/50">
                      <div className="overflow-x-auto">
                        <table className="w-full text-left text-xs">
                          <thead className="border-b border-zinc-800 bg-zinc-950 text-zinc-400">
                            <tr>
                              <th className="px-3.5 py-2.5 font-medium">RSS Release</th>
                              <th className="px-3 py-2.5 font-medium">Target Match</th>
                              <th className="px-3 py-2.5 font-medium">Quality / Peers</th>
                              <th className="px-3.5 py-2.5 font-medium">Decision</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-zinc-800/70">
                            {visiblePreviewItems.map((it, idx) => (
                              <tr key={`${it.guid || it.title}-${idx}`}>
                                <td className="px-3.5 py-2.5">
                                  <div className="break-words font-mono text-[11px] text-zinc-100">
                                    {it.title}
                                  </div>
                                  <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-zinc-400">
                                    {it.indexer && (
                                      <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-[10px] text-zinc-300">
                                        {it.indexer}
                                      </span>
                                    )}
                                    {it.size_bytes > 0 && (
                                      <span>{formatBytes(it.size_bytes)}</span>
                                    )}
                                    {it.parsed.is_pack && (
                                      <span className="rounded border border-purple-500/35 bg-purple-500/15 px-1.5 py-0.5 text-[10px] font-medium text-purple-300">
                                        PACK
                                      </span>
                                    )}
                                  </div>
                                </td>
                                <td className="px-3 py-2.5">
                                  {it.series_title ? (
                                    <div>
                                      <div className="flex items-center gap-1.5 font-semibold text-white">
                                        <span>{it.series_title}</span>
                                        {it.series_language && (
                                          <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                                            {it.series_language}
                                          </span>
                                        )}
                                      </div>
                                      {it.target_label && (
                                        <div className="text-[11px] text-zinc-400">
                                          {it.target_label}
                                        </div>
                                      )}
                                    </div>
                                  ) : (
                                    <span className="text-zinc-600">—</span>
                                  )}
                                </td>
                                <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px]">
                                  <div>
                                    {it.parsed.format && it.parsed.format !== 'unknown' ? (
                                      <span className="text-amber-300">
                                        {it.parsed.format.toUpperCase()}
                                      </span>
                                    ) : (
                                      <span className="text-zinc-500">—</span>
                                    )}
                                    {it.parsed.language ? ` · ${it.parsed.language}` : ''}
                                  </div>
                                  <div className="mt-0.5 text-zinc-400">
                                    {it.protocol === 'ddl' ? (
                                      <span className="inline-flex items-center rounded-full border border-teal-500/35 bg-teal-500/15 px-2 py-0.5 text-[10px] font-semibold text-teal-300">
                                        DIRECT
                                      </span>
                                    ) : it.protocol === 'usenet' ? (
                                      'Usenet'
                                    ) : (
                                      `${it.seeders} seeders`
                                    )}
                                  </div>
                                </td>
                                <td className="px-3.5 py-2.5">
                                  {it.decision === 'grab' ? (
                                    <span className="inline-flex rounded-full border border-emerald-500/35 bg-emerald-500/15 px-2.5 py-0.5 text-[11px] font-medium text-emerald-300">
                                      ✓ Would Grab
                                    </span>
                                  ) : it.decision === 'skip' ? (
                                    <span className="inline-flex rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-300">
                                      ⏭ Skipped
                                    </span>
                                  ) : (
                                    <span className="inline-flex rounded-full border border-zinc-700 bg-zinc-800 px-2.5 py-0.5 text-[11px] text-zinc-400">
                                      — Unmatched
                                    </span>
                                  )}
                                  <div className="mt-1 text-[11px] text-zinc-400">{it.reason}</div>
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    </div>
                  )}
                </>
              ) : null}
            </div>

            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-zinc-800 bg-zinc-950/60 px-5 py-3">
              <span className="text-xs text-zinc-400">
                {previewResult
                  ? previewResult.grab_count > 0
                    ? `Running RSS Sync now would grab ${previewResult.grab_count} release(s) and wake the live Queue Watcher.`
                    : 'No releases would be grabbed with the current rules.'
                  : ''}
              </span>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setPreviewOpen(false)}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs text-zinc-200 hover:bg-zinc-700"
                >
                  Close
                </button>
                <button
                  type="button"
                  disabled={previewLoading || runningId === 'rss_sync'}
                  onClick={() => void handleRunRSSFromModal()}
                  className="cursor-pointer rounded-lg bg-amber-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                >
                  ⚡ Run RSS Sync Now
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
