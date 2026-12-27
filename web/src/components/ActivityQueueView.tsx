import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, formatBytes, type QueueItem } from '../lib/api';
import { ReleaseSearchModal } from './ReleaseSearchModal';

export function ActivityQueueView() {
  const [items, setItems] = useState<QueueItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [adhocQuery, setAdhocQuery] = useState('');
  const [modalQuery, setModalQuery] = useState<string | null>(null);

  const loadQueue = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listQueue();
      setItems(res.items);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadQueue();
  }, [loadQueue]);

  function handleAdhocSearch(e: FormEvent) {
    e.preventDefault();
    if (adhocQuery.trim()) {
      setModalQuery(adhocQuery.trim());
    }
  }

  return (
    <div className="max-w-5xl space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Activity &amp; Queue</h1>
          <p className="mt-1 text-xs text-zinc-400">
            Manual release search and unified download queue across qBittorrent, SABnzbd &amp;
            NZBGet.
          </p>
        </div>
        <button
          type="button"
          onClick={() => void loadQueue()}
          className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
        >
          Refresh Queue
        </button>
      </div>

      {/* Ad-hoc release search */}
      <form onSubmit={handleAdhocSearch} className="flex gap-2">
        <input
          type="search"
          value={adhocQuery}
          onChange={(e) => setAdhocQuery(e.target.value)}
          placeholder="Search releases manually across Prowlarr & indexers (e.g. Alix 45)..."
          className="flex-1 rounded-xl border border-zinc-700 bg-zinc-900 px-3.5 py-2 text-xs text-white focus:border-amber-500 focus:outline-none"
        />
        <button
          type="submit"
          className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
        >
          🔍 Search Releases
        </button>
      </form>

      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
        {loading ? (
          <p className="p-6 text-center text-xs text-zinc-500">Querying download clients…</p>
        ) : items.length === 0 ? (
          <p className="p-8 text-center text-xs text-zinc-500">
            Download queue is empty (no active downloads in category guttarr).
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 text-zinc-400">
                <tr>
                  <th className="px-4 py-2.5">Title</th>
                  <th className="px-3 py-2.5">Client</th>
                  <th className="px-3 py-2.5">Size</th>
                  <th className="px-3 py-2.5">Progress</th>
                  <th className="px-3 py-2.5">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {items.map((it) => (
                  <tr key={`${it.client_id}-${it.id}`}>
                    <td className="px-4 py-2.5 font-mono text-zinc-200">{it.title}</td>
                    <td className="px-3 py-2.5 font-mono text-zinc-400">{it.client_name}</td>
                    <td className="px-3 py-2.5 font-mono text-zinc-400">
                      {formatBytes(it.size_bytes)}
                    </td>
                    <td className="w-40 px-3 py-2.5">
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                        <div
                          className={`h-full ${it.progress_pct >= 100 ? 'bg-emerald-400' : 'bg-amber-500'}`}
                          style={{ width: `${Math.min(100, Math.round(it.progress_pct))}%` }}
                        />
                      </div>
                      <div className="mt-0.5 font-mono text-[10px] text-zinc-400">
                        {Math.round(it.progress_pct)}%
                        {it.speed_bytes > 0 ? ` · ${formatBytes(it.speed_bytes)}/s` : ''}
                      </div>
                    </td>
                    <td className="px-3 py-2.5 capitalize text-zinc-300">{it.status}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {modalQuery && (
        <ReleaseSearchModal
          initialQuery={modalQuery}
          onClose={() => setModalQuery(null)}
          onGrabbed={() => void loadQueue()}
        />
      )}
    </div>
  );
}
