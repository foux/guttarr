import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, type DownloadClientInfo, type RemotePathMapping } from '../lib/api';

interface RemotePathMappingsCardProps {
  isAdmin: boolean;
  clientsVersion?: number;
}

export function RemotePathMappingsCard({
  isAdmin,
  clientsVersion = 0,
}: RemotePathMappingsCardProps) {
  const [mappings, setMappings] = useState<RemotePathMapping[]>([]);
  const [clients, setClients] = useState<DownloadClientInfo[]>([]);
  const [expanded, setExpanded] = useState(false);
  const [initialized, setInitialized] = useState(false);

  const [clientId, setClientId] = useState('');
  const [remotePath, setRemotePath] = useState('');
  const [localPath, setLocalPath] = useState('');
  const [feedback, setFeedback] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setError(null);
    try {
      const [mRes, cRes] = await Promise.all([api.listPathMappings(), api.listDownloadClients()]);
      const nextMappings = mRes.items ?? [];
      const nextClients = cRes.clients ?? [];
      setMappings(nextMappings);
      setClients(nextClients);
      setClientId((prev) =>
        nextClients.some((c) => c.id === prev) ? prev : (nextClients[0]?.id ?? ''),
      );
      if (!initialized) {
        setExpanded(nextMappings.length > 0);
        setInitialized(true);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load remote path mappings');
    }
  }, [initialized]);

  useEffect(() => {
    void load();
  }, [load, clientsVersion]);

  function handleToggleExpand() {
    setExpanded((prev) => {
      const next = !prev;
      if (next) {
        void load();
      }
      return next;
    });
  }

  async function handleAddMapping(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setFeedback(null);
    try {
      await api.createPathMapping({
        client_id: clientId,
        remote_path: remotePath,
        local_path: localPath,
      });
      setRemotePath('');
      setLocalPath('');
      setFeedback('Remote path mapping added.');
      setExpanded(true);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to add mapping');
    }
  }

  async function handleDeleteMapping(id: string) {
    setError(null);
    setFeedback(null);
    try {
      await api.deletePathMapping(id);
      setMappings((prev) => prev.filter((m) => m.id !== id));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete mapping');
    }
  }

  return (
    <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
      <button
        type="button"
        aria-expanded={expanded}
        onClick={handleToggleExpand}
        className="flex w-full cursor-pointer items-start justify-between gap-3 text-left"
      >
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-white">Remote Path Mappings</h2>
            <span className="rounded-full border border-zinc-700 bg-zinc-800 px-2 py-0.5 font-mono text-[10.5px] text-zinc-300">
              {mappings.length} configured
            </span>
          </div>
          <p className="mt-1 text-xs text-zinc-400">
            Only needed if your download client reports different container paths than Guttarr (e.g.{' '}
            <code className="font-mono text-zinc-300">/downloads</code> →{' '}
            <code className="font-mono text-zinc-300">/datas/downloads</code>).
          </p>
        </div>
        <span className="shrink-0 text-xs font-medium text-zinc-400">
          {expanded ? '▾ Collapse' : '▸ Expand'}
        </span>
      </button>

      {expanded && (
        <div className="space-y-3 border-t border-zinc-800 pt-4">
          {feedback && <p className="text-xs font-medium text-emerald-400">{feedback}</p>}
          {error && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {error}
            </p>
          )}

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
                aria-label="Download client"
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
      )}
    </section>
  );
}
