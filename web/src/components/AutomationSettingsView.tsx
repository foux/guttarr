import { useCallback, useEffect, useState } from 'react';
import {
  api,
  type DownloadClientInfo,
  type RemotePathMapping,
  type ScheduledTask,
} from '../lib/api';

interface Props {
  isAdmin: boolean;
}

export function AutomationSettingsView({ isAdmin }: Props) {
  const [tasks, setTasks] = useState<ScheduledTask[]>([]);
  const [mappings, setMappings] = useState<RemotePathMapping[]>([]);
  const [clients, setClients] = useState<DownloadClientInfo[]>([]);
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
      const [tRes, mRes, cRes] = await Promise.all([
        api.listTasks(),
        api.listPathMappings(),
        api.listDownloadClients(),
      ]);
      setTasks(tRes.items ?? []);
      setMappings(mRes.items ?? []);
      const cList = cRes.clients ?? [];
      setClients(cList);
      if (cList.length > 0 && !clientId) {
        setClientId(cList[0].id);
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

  return (
    <div className="max-w-5xl space-y-6">
      <div>
        <h1 className="text-2xl font-bold tracking-tight text-white">Automation &amp; Scheduled Tasks</h1>
        <p className="mt-1 text-sm text-zinc-400">
          Background jobs for completed download importing, metadata refresh, and automatic wanted searches.
        </p>
      </div>

      {feedback && (
        <div className="rounded-xl border border-emerald-500/40 bg-emerald-500/10 p-3 text-xs text-emerald-300">
          {feedback}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {/* Scheduled Jobs */}
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/60">
        <div className="border-b border-zinc-800 px-5 py-3.5">
          <h2 className="text-sm font-semibold text-white">Scheduled Jobs</h2>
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
                {isAdmin && <th className="px-4 py-2.5 text-right font-medium">Trigger</th>}
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-800/70">
              {tasks.map((t) => (
                <tr key={t.id} className="hover:bg-zinc-800/20">
                  <td className="px-4 py-3">
                    <input
                      type="checkbox"
                      disabled={!isAdmin}
                      checked={t.enabled}
                      onChange={(e) => void handleUpdateTask(t, e.target.checked, t.interval_minutes)}
                      className="h-4 w-4 cursor-pointer accent-amber-500"
                    />
                  </td>
                  <td className="px-4 py-3">
                    <div className="font-semibold text-white">{t.name}</div>
                    <div className="mt-0.5 text-zinc-400">{t.description}</div>
                  </td>
                  <td className="px-4 py-3">
                    <select
                      disabled={!isAdmin}
                      value={t.interval_minutes}
                      onChange={(e) => void handleUpdateTask(t, t.enabled, Number(e.target.value))}
                      className="rounded-lg border border-zinc-700 bg-zinc-950 px-2 py-1 text-xs text-zinc-200"
                    >
                      <option value={2}>Every 2 min</option>
                      <option value={5}>Every 5 min</option>
                      <option value={15}>Every 15 min</option>
                      <option value={60}>Every 1h</option>
                      <option value={360}>Every 6h</option>
                      <option value={720}>Every 12h</option>
                      <option value={1440}>Every 24h</option>
                    </select>
                  </td>
                  <td className="px-4 py-3 font-mono text-zinc-400">
                    {t.last_run_at ? new Date(t.last_run_at).toLocaleString() : 'Never'}
                  </td>
                  <td className="px-4 py-3">
                    <span
                      className={`rounded-full px-2.5 py-0.5 font-mono ${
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
                    <td className="px-4 py-3 text-right">
                      <button
                        type="button"
                        disabled={runningId === t.id}
                        onClick={() => void handleRunNow(t)}
                        className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
                      >
                        {runningId === t.id ? 'Running…' : '▶ Run Now'}
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      {/* Remote Path Mappings */}
      <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/60 p-5">
        <div>
          <h2 className="text-sm font-semibold text-white">Remote Path Mappings</h2>
          <p className="mt-0.5 text-xs text-zinc-400">
            Translate download paths reported by qBittorrent / SABnzbd / NZBGet (e.g.{' '}
            <code className="text-zinc-300">/downloads</code>) to local paths inside the Guttarr container (e.g.{' '}
            <code className="text-zinc-300">/datas/downloads</code>).
          </p>
        </div>

        {mappings.length > 0 && (
          <div className="divide-y divide-zinc-800 rounded-xl border border-zinc-800 bg-zinc-950/60 text-xs">
            {mappings.map((m) => (
              <div key={m.id} className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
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
          <form onSubmit={(e) => void handleAddMapping(e)} className="grid gap-3 sm:grid-cols-4">
            <select
              value={clientId}
              onChange={(e) => setClientId(e.target.value)}
              required
              className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-white"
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
              disabled={clients.length === 0}
              className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
            >
              + Add Mapping
            </button>
          </form>
        )}
      </div>
    </div>
  );
}
