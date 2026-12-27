import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, formatBytes, type ReleaseItem } from '../lib/api';

interface ReleaseSearchModalProps {
  initialQuery: string;
  seriesId?: string;
  issueId?: string;
  issueNumber?: string;
  onClose: () => void;
  onGrabbed?: () => void;
}

export function ReleaseSearchModal({
  initialQuery,
  seriesId,
  issueId,
  issueNumber,
  onClose,
  onGrabbed,
}: ReleaseSearchModalProps) {
  const [query, setQuery] = useState(initialQuery);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [onlyMatching, setOnlyMatching] = useState(Boolean(issueNumber));
  const [loading, setLoading] = useState(false);
  const [grabbing, setGrabbing] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const runSearch = useCallback(async (q: string) => {
    if (!q.trim()) return;
    setLoading(true);
    setError(null);
    try {
      const res = await api.searchReleases(q.trim(), issueNumber);
      setReleases(res.releases);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Release search failed');
    } finally {
      setLoading(false);
    }
  }, [issueNumber]);

  useEffect(() => {
    void runSearch(initialQuery);
  }, [initialQuery, runSearch]);

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    void runSearch(query);
  }

  async function handleGrab(r: ReleaseItem) {
    setGrabbing(r.guid || r.title);
    setError(null);
    setMessage(null);
    try {
      const res = await api.grabRelease({
        series_id: seriesId,
        issue_id: issueId,
        title: r.title,
        indexer: r.indexer,
        protocol: r.protocol,
        download_url: r.download_url,
      });
      setMessage(`${res.message}: ${r.title}`);
      onGrabbed?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to send release to download client');
    } finally {
      setGrabbing(null);
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
      <div
        role="dialog"
        aria-modal="true"
        className="flex max-h-[85vh] w-full max-w-4xl flex-col space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
      >
        <div className="flex items-center justify-between gap-2">
          <div>
            <h2 className="text-base font-semibold text-white">Interactive Release Search</h2>
            <p className="text-xs text-zinc-400">
              Searching across Prowlarr and enabled Torznab / Newznab indexers.
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="cursor-pointer text-xs text-zinc-400 hover:text-white"
          >
            Close ✕
          </button>
        </div>

        <form onSubmit={handleSubmit} className="flex flex-wrap items-center gap-2">
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="min-w-[180px] flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
          />
          {issueNumber && (
            <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-zinc-200">
              <input
                type="checkbox"
                checked={onlyMatching}
                onChange={(e) => setOnlyMatching(e.target.checked)}
                className="accent-amber-500"
              />
              <span>Match #{issueNumber} only</span>
            </label>
          )}
          <button
            type="submit"
            disabled={loading}
            className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
          >
            {loading ? 'Searching…' : 'Search'}
          </button>
        </form>

        {message && (
          <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-300">
            {message}
          </div>
        )}
        {error && (
          <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300">
            {error}
          </div>
        )}

        <div className="flex-1 overflow-auto rounded-xl border border-zinc-800">
          {loading ? (
            <p className="p-6 text-center text-xs text-zinc-500">Querying indexers…</p>
          ) : (onlyMatching && issueNumber ? releases.filter((r) => r.matches_target) : releases).length === 0 ? (
            <p className="p-6 text-center text-xs text-zinc-500">
              {onlyMatching && issueNumber && releases.length > 0
                ? `No exact match for #${issueNumber} (${releases.length} other releases hidden — uncheck "Match #${issueNumber} only" to view all).`
                : 'No releases found. Check Prowlarr / Indexers settings or broaden your query.'}
            </p>
          ) : (
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 bg-zinc-950 text-zinc-400">
                <tr>
                  <th className="px-3 py-2">Release</th>
                  <th className="px-3 py-2">Indexer</th>
                  <th className="px-3 py-2">Parsed</th>
                  <th className="px-3 py-2">Size</th>
                  <th className="px-3 py-2">Peers</th>
                  <th className="px-3 py-2 text-right">Grab</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {(onlyMatching && issueNumber ? releases.filter((r) => r.matches_target) : releases).map((r) => {
                  const key = r.guid || `${r.indexer}-${r.title}`;
                  const badges = [
                    r.parsed.issue_number ? `#${r.parsed.issue_number}` : '',
                    r.parsed.format !== 'unknown' ? r.parsed.format.toUpperCase() : '',
                    r.parsed.language,
                  ]
                    .filter(Boolean)
                    .join(' · ');
                  return (
                    <tr key={key}>
                      <td className="max-w-xs break-words px-3 py-2.5 font-mono text-zinc-200">
                        {r.title}
                      </td>
                      <td className="px-3 py-2.5 text-zinc-400">
                        {r.indexer}
                        <span className="ml-1.5 rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] uppercase">
                          {r.protocol}
                        </span>
                      </td>
                      <td className="px-3 py-2.5 font-mono text-amber-400">{badges || '—'}</td>
                      <td className="px-3 py-2.5 font-mono text-zinc-300">
                        {formatBytes(r.size_bytes)}
                      </td>
                      <td className="px-3 py-2.5 font-mono text-zinc-400">
                        {r.protocol === 'torrent' ? `${r.seeders}/${r.peers}` : '—'}
                      </td>
                      <td className="px-3 py-2.5 text-right">
                        <button
                          type="button"
                          disabled={grabbing === (r.guid || r.title)}
                          onClick={() => void handleGrab(r)}
                          className="cursor-pointer rounded-lg bg-amber-500 px-3 py-1 font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                        >
                          Grab ↓
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </div>
  );
}
