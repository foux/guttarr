import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, formatBytes, type ReleaseItem, type SearchQueryInfo } from '../lib/api';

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
  const [executedQueries, setExecutedQueries] = useState<SearchQueryInfo[]>([]);
  const [activeQueryChip, setActiveQueryChip] = useState<string | null>(null);
  const [onlyMatching, setOnlyMatching] = useState(Boolean(issueNumber));
  const [includePacks, setIncludePacks] = useState(true);
  const [loading, setLoading] = useState(false);
  const [grabbing, setGrabbing] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const runSearch = useCallback(
    async (q: string, smart: boolean) => {
      if (!q.trim() && !seriesId && !issueId) return;
      setLoading(true);
      setError(null);
      setActiveQueryChip(null);
      try {
        const res = await api.searchReleases(q.trim(), {
          seriesId,
          issueId,
          issueNumber,
          smart,
        });
        setReleases(res.releases);
        setExecutedQueries(res.queries ?? []);
        if (smart && res.queries && res.queries.length > 0) {
          setQuery(res.queries[0].query);
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Release search failed');
      } finally {
        setLoading(false);
      }
    },
    [seriesId, issueId, issueNumber],
  );

  useEffect(() => {
    void runSearch(initialQuery, true);
  }, [initialQuery, runSearch]);

  // Lock background scroll and allow Escape to close.
  useEffect(() => {
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [onClose]);

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    void runSearch(query, false);
  }

  async function handleGrab(r: ReleaseItem) {
    setGrabbing(r.guid || r.title);
    setError(null);
    setMessage(null);
    try {
      const res = await api.grabRelease({
        series_id: seriesId,
        issue_id: r.parsed.is_pack ? undefined : issueId,
        guid: r.guid,
        title: r.title,
        indexer: r.indexer,
        protocol: r.protocol,
        download_url: r.download_url,
        size_bytes: r.size_bytes,
      });
      setMessage(`${res.message}: ${r.title}`);
      onGrabbed?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to send release to download client');
    } finally {
      setGrabbing(null);
    }
  }

  const visibleReleases = releases.filter((r) => {
    if (activeQueryChip && r.matched_query !== activeQueryChip) return false;
    if (!includePacks && (r.parsed.is_pack || r.match_kind === 'pack')) return false;
    if (onlyMatching && issueNumber) {
      return r.matches_target;
    }
    return true;
  });

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center overflow-hidden overscroll-contain bg-black/75 p-3 sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        className="flex max-h-[88vh] w-full max-w-5xl flex-col space-y-3.5 rounded-2xl border border-zinc-800 bg-zinc-900 p-5 shadow-2xl sm:p-6"
      >
        <div className="flex items-start justify-between gap-2">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base font-semibold text-white">Interactive Release Search</h2>
              {issueNumber && (
                <span className="rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 font-mono text-[11px] font-semibold text-amber-300">
                  Target: #{issueNumber}
                </span>
              )}
            </div>
            <p className="mt-0.5 text-xs text-zinc-400">
              Parallel smart search across Prowlarr and enabled indexers (title normalization, album
              titles &amp; packs).
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs text-zinc-300 hover:text-white"
          >
            Close ✕
          </button>
        </div>

        <form onSubmit={handleSubmit} className="flex flex-wrap items-center gap-2">
          <input
            type="search"
            aria-label="Release search query"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Custom manual query..."
            className="min-w-[180px] flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white focus:border-amber-500 focus:outline-none"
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
          <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-zinc-200">
            <input
              type="checkbox"
              checked={includePacks}
              onChange={(e) => setIncludePacks(e.target.checked)}
              className="accent-amber-500"
            />
            <span>Include packs</span>
          </label>
          <button
            type="submit"
            disabled={loading}
            className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
          >
            {loading ? 'Searching…' : 'Search'}
          </button>
        </form>

        {executedQueries.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
            <span className="text-zinc-500">
              {executedQueries.length > 1 ? 'Queries executed in parallel:' : 'Query executed:'}
            </span>
            {executedQueries.map((sq) => {
              const active = activeQueryChip === sq.query;
              return (
                <button
                  key={sq.query}
                  type="button"
                  onClick={() => setActiveQueryChip(active ? null : sq.query)}
                  className={`inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-0.5 font-mono transition ${
                    active
                      ? 'border-amber-500 bg-amber-500/15 text-amber-300'
                      : 'border-zinc-700 bg-zinc-950 text-zinc-300 hover:border-amber-500/60 hover:text-white'
                  }`}
                >
                  <span>{sq.query}</span>
                  <span className="font-sans text-[10px] text-zinc-500">({sq.reason})</span>
                </button>
              );
            })}
            {activeQueryChip && (
              <button
                type="button"
                onClick={() => setActiveQueryChip(null)}
                className="cursor-pointer text-zinc-400 underline hover:text-white"
              >
                Show all
              </button>
            )}
          </div>
        )}

        {message && (
          <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-300">
            {message}
          </div>
        )}
        {error && (
          <div
            role="alert"
            className="rounded-xl border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300"
          >
            {error}
          </div>
        )}

        <div className="flex-1 overflow-auto overscroll-contain rounded-xl border border-zinc-800">
          {loading ? (
            <p className="p-6 text-center text-xs text-zinc-500">Querying indexers…</p>
          ) : visibleReleases.length === 0 ? (
            <p className="p-6 text-center text-xs text-zinc-500">
              {releases.length > 0
                ? `No matching release shown (${releases.length} other release(s) hidden by current filters).`
                : 'No releases found. Check Prowlarr / Indexers settings or try a custom manual query.'}
            </p>
          ) : (
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 bg-zinc-950 text-zinc-400">
                <tr>
                  <th className="px-3 py-2">Release</th>
                  {issueNumber && <th className="px-3 py-2">Match</th>}
                  <th className="px-3 py-2">Indexer</th>
                  <th className="px-3 py-2">Parsed</th>
                  <th className="px-3 py-2">Size</th>
                  <th className="px-3 py-2">Peers</th>
                  <th className="px-3 py-2 text-right">Grab</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {visibleReleases.map((r) => {
                  const key = r.guid || `${r.indexer}-${r.title}`;
                  const badges = [
                    r.parsed.is_pack
                      ? r.parsed.pack_label || 'PACK'
                      : r.parsed.issue_number
                        ? `#${r.parsed.issue_number}`
                        : '',
                    r.parsed.format !== 'unknown' ? r.parsed.format.toUpperCase() : '',
                    r.parsed.language,
                  ]
                    .filter(Boolean)
                    .join(' · ');

                  return (
                    <tr key={key}>
                      <td className="max-w-xs break-words px-3 py-2.5">
                        <div className="font-mono text-zinc-200">{r.title}</div>
                        {r.matched_query && executedQueries.length > 1 && (
                          <div className="mt-0.5 text-[10px] text-zinc-500">
                            via <span className="font-mono">{r.matched_query}</span>
                          </div>
                        )}
                      </td>
                      {issueNumber && (
                        <td className="px-3 py-2.5 whitespace-nowrap">
                          {r.match_kind === 'exact' ? (
                            <span className="rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-emerald-300">
                              ✓ Exact #{r.parsed.issue_number || issueNumber}
                            </span>
                          ) : r.match_kind === 'title' ? (
                            <span className="rounded-full bg-sky-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-sky-300">
                              ✓ Title match
                            </span>
                          ) : r.match_kind === 'pack' ? (
                            <span className="rounded-full bg-purple-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-purple-300">
                              📦 PACK {r.parsed.pack_label || ''}
                            </span>
                          ) : r.parsed.is_pack ? (
                            <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[10.5px] text-zinc-300">
                              📦 PACK
                            </span>
                          ) : (
                            <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[10.5px] text-zinc-400">
                              Other
                            </span>
                          )}
                        </td>
                      )}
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
