import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { api, formatBytes, type ReleaseItem, type SearchQueryInfo } from '../lib/api';

interface ReleaseSearchModalProps {
  initialQuery: string;
  seriesId?: string;
  issueId?: string;
  issueNumber?: string;
  issueType?: string;
  onClose: () => void;
  onGrabbed?: () => void;
}

type SortField = 'score' | 'seeders' | 'age' | 'size' | 'indexer' | 'title';
type SortDir = 'asc' | 'desc';

const MIN_MS = 60 * 1000;
const HOUR_MS = 60 * MIN_MS;
const DAY_MS = 24 * HOUR_MS;

function defaultSortDir(field: SortField): SortDir {
  return field === 'age' || field === 'indexer' || field === 'title' ? 'asc' : 'desc';
}

function safeHttpUrl(raw?: string): string | null {
  if (!raw) return null;
  try {
    const u = new URL(raw);
    if (u.protocol === 'http:' || u.protocol === 'https:') {
      return u.toString();
    }
    return null;
  } catch {
    return null;
  }
}

function parsePublishTimestamp(raw?: string): number | null {
  if (!raw) return null;
  const ts = Date.parse(raw);
  if (Number.isNaN(ts)) return null;
  if (new Date(ts).getUTCFullYear() < 1971) return null;
  return ts;
}

function formatReleaseAge(raw?: string): {
  text: string;
  title: string;
  fresh: boolean;
} {
  const ts = parsePublishTimestamp(raw);
  if (ts === null) {
    return { text: '—', title: 'Publish date unknown', fresh: false };
  }
  const diff = Math.max(0, Date.now() - ts);
  const mins = Math.floor(diff / MIN_MS);
  const hours = Math.floor(diff / HOUR_MS);
  const days = Math.floor(diff / DAY_MS);

  let text: string;
  if (mins < 60) {
    text = `${Math.max(1, mins)}m`;
  } else if (hours < 24) {
    text = `${hours}h`;
  } else if (days < 365) {
    text = `${days}d`;
  } else {
    const years = days / 365;
    text = years >= 2 ? `${Math.floor(years)}y` : `${years.toFixed(1)}y`;
  }

  return {
    text,
    title: new Date(ts).toLocaleString(),
    fresh: days <= 7,
  };
}

function useIsMobileViewport(): boolean {
  const getMatches = () => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
      return false;
    }
    return window.matchMedia('(max-width: 767px)').matches;
  };

  const [isMobile, setIsMobile] = useState<boolean>(getMatches);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
      return;
    }
    const mq = window.matchMedia('(max-width: 767px)');
    const onChange = (e: MediaQueryListEvent) => setIsMobile(e.matches);
    setIsMobile(mq.matches);
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', onChange);
      return () => mq.removeEventListener('change', onChange);
    }
    mq.addListener(onChange);
    return () => mq.removeListener(onChange);
  }, []);

  return isMobile;
}

function ExternalLinkIcon() {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      className="h-3 w-3"
    >
      <path d="M6.5 3.5H3.5a1 1 0 0 0-1 1v8a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1v-3" />
      <path d="M9.5 2.5h4v4" />
      <path d="M13.5 2.5 7.5 8.5" />
    </svg>
  );
}

function releaseKey(r: ReleaseItem): string {
  if (r.guid) return `guid:${r.guid}`;
  return `fallback:${JSON.stringify([r.indexer, r.title])}`;
}

export function ReleaseSearchModal({
  initialQuery,
  seriesId,
  issueId,
  issueNumber,
  issueType,
  onClose,
  onGrabbed,
}: ReleaseSearchModalProps) {
  const isMobile = useIsMobileViewport();
  const isOneShot = issueType === 'oneshot';
  const hasTarget = Boolean(issueId || issueNumber);
  const targetLabel = isOneShot ? 'One-Shot' : `#${issueNumber}`;

  const [query, setQuery] = useState(initialQuery);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [executedQueries, setExecutedQueries] = useState<SearchQueryInfo[]>([]);
  const [activeQueryChip, setActiveQueryChip] = useState<string | null>(null);
  const [onlyMatching, setOnlyMatching] = useState(hasTarget);
  const [includePacks, setIncludePacks] = useState(true);

  // Client-side filters & sorting
  const [quickFilter, setQuickFilter] = useState('');
  const [indexerFilter, setIndexerFilter] = useState('');
  const [protocolFilter, setProtocolFilter] = useState('');
  const [formatFilter, setFormatFilter] = useState('');
  const [langFilter, setLangFilter] = useState('');
  const [hideDeadTorrents, setHideDeadTorrents] = useState(false);
  const [sortField, setSortField] = useState<SortField>('score');
  const [sortDir, setSortDir] = useState<SortDir>('desc');

  const [loading, setLoading] = useState(false);
  const [mobileFiltersOpen, setMobileFiltersOpen] = useState(false);
  const [grabbing, setGrabbing] = useState<string | null>(null);
  const [grabbedKeys, setGrabbedKeys] = useState<Set<string>>(() => new Set());
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const runSearch = useCallback(
    async (q: string, smart: boolean) => {
      if (!q.trim() && !seriesId && !issueId) return;
      setLoading(true);
      setError(null);
      setActiveQueryChip(null);
      setQuickFilter('');
      setIndexerFilter('');
      setProtocolFilter('');
      setFormatFilter('');
      setLangFilter('');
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
    const key = releaseKey(r);
    setGrabbing(key);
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
      setGrabbedKeys((prev) => {
        const next = new Set(prev);
        next.add(key);
        return next;
      });
      onGrabbed?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to send release to download client');
    } finally {
      setGrabbing(null);
    }
  }

  function handleSortColumn(field: SortField) {
    if (sortField === field) {
      setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortField(field);
      setSortDir(defaultSortDir(field));
    }
  }

  function handleSortSelect(field: SortField) {
    setSortField(field);
    setSortDir(defaultSortDir(field));
  }

  function handleResetFilters() {
    setActiveQueryChip(null);
    setQuickFilter('');
    setIndexerFilter('');
    setProtocolFilter('');
    setFormatFilter('');
    setLangFilter('');
    setHideDeadTorrents(false);
    setOnlyMatching(hasTarget);
    setIncludePacks(true);
    setSortField('score');
    setSortDir('desc');
  }

  // Dynamic filter option lists with counts from full result set
  const filterOptions = useMemo(() => {
    const indexers = new Map<string, number>();
    const protocols = new Map<string, number>();
    const formats = new Map<string, number>();
    const langs = new Map<string, number>();

    for (const r of releases) {
      if (r.indexer) {
        indexers.set(r.indexer, (indexers.get(r.indexer) ?? 0) + 1);
      }
      if (r.protocol) {
        protocols.set(r.protocol, (protocols.get(r.protocol) ?? 0) + 1);
      }
      const fmt = (r.parsed.format || '').toLowerCase();
      if (fmt && fmt !== 'unknown') {
        formats.set(fmt, (formats.get(fmt) ?? 0) + 1);
      }
      if (r.parsed.language) {
        langs.set(r.parsed.language, (langs.get(r.parsed.language) ?? 0) + 1);
      }
    }

    return {
      indexers: [...indexers.entries()].sort((a, b) => a[0].localeCompare(b[0])),
      protocols: [...protocols.entries()].sort((a, b) => a[0].localeCompare(b[0])),
      formats: [...formats.entries()].sort((a, b) => a[0].localeCompare(b[0])),
      langs: [...langs.entries()].sort((a, b) => a[0].localeCompare(b[0])),
    };
  }, [releases]);

  const activeFilterCount = [
    Boolean(activeQueryChip),
    Boolean(quickFilter.trim()),
    Boolean(indexerFilter),
    Boolean(protocolFilter),
    Boolean(formatFilter),
    Boolean(langFilter),
    hideDeadTorrents,
  ].filter(Boolean).length;

  const hasActiveFilters = Boolean(
    activeFilterCount > 0 ||
      !includePacks ||
      (hasTarget && !onlyMatching) ||
      sortField !== 'score' ||
      sortDir !== 'desc',
  );

  const visibleReleases = useMemo(() => {
    const qLower = quickFilter.trim().toLowerCase();

    const filtered = releases.filter((r) => {
      if (activeQueryChip && r.matched_query !== activeQueryChip) return false;
      if (!includePacks && (r.parsed.is_pack || r.match_kind === 'pack')) return false;
      if (onlyMatching && hasTarget && !r.matches_target) return false;
      if (indexerFilter && r.indexer !== indexerFilter) return false;
      if (protocolFilter && r.protocol !== protocolFilter) return false;
      if (formatFilter && (r.parsed.format || '').toLowerCase() !== formatFilter) return false;
      if (langFilter && r.parsed.language !== langFilter) return false;
      if (
        hideDeadTorrents &&
        ((r.protocol === 'torrent' && r.seeders === 0) ||
          (r.protocol === 'ed2k' && r.seeders === 0 && r.peers === 0))
      )
        return false;
      if (qLower) {
        const hay = `${r.title} ${r.indexer} ${r.parsed.format} ${r.parsed.language}`.toLowerCase();
        if (!hay.includes(qLower)) return false;
      }
      return true;
    });

    const dir = sortDir === 'asc' ? 1 : -1;
    const now = Date.now();

    return [...filtered].sort((a, b) => {
      switch (sortField) {
        case 'score': {
          if (a.parsed.score !== b.parsed.score) {
            return (a.parsed.score - b.parsed.score) * dir;
          }
          return (a.seeders - b.seeders) * dir;
        }
        case 'seeders': {
          const aVal =
            a.protocol === 'torrent'
              ? a.seeders
              : a.protocol === 'ed2k'
                ? a.seeders > 0
                  ? a.seeders
                  : a.peers
                : -1;
          const bVal =
            b.protocol === 'torrent'
              ? b.seeders
              : b.protocol === 'ed2k'
                ? b.seeders > 0
                  ? b.seeders
                  : b.peers
                : -1;
          if (aVal !== bVal) return (aVal - bVal) * dir;
          return (a.peers - b.peers) * dir;
        }
        case 'age': {
          const aTs = parsePublishTimestamp(a.publish_date);
          const bTs = parsePublishTimestamp(b.publish_date);
          if (aTs === null && bTs === null) return 0;
          if (aTs === null) return 1; // Always push unknown publish dates to the bottom
          if (bTs === null) return -1;
          const aAge = now - aTs;
          const bAge = now - bTs;
          return (aAge - bAge) * dir;
        }
        case 'size':
          return (a.size_bytes - b.size_bytes) * dir;
        case 'indexer':
          return a.indexer.localeCompare(b.indexer) * dir;
        case 'title':
          return a.title.localeCompare(b.title) * dir;
        default:
          return 0;
      }
    });
  }, [
    releases,
    activeQueryChip,
    includePacks,
    onlyMatching,
    hasTarget,
    indexerFilter,
    protocolFilter,
    formatFilter,
    langFilter,
    hideDeadTorrents,
    quickFilter,
    sortField,
    sortDir,
  ]);

  function renderMatchBadge(r: ReleaseItem) {
    if (r.match_kind === 'exact') {
      const exactLabel =
        isOneShot && !r.parsed.issue_number
          ? '✓ Exact One-Shot'
          : `✓ Exact #${r.parsed.issue_number || issueNumber}`;
      return (
        <span className="inline-flex items-center rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-emerald-300">
          {exactLabel}
        </span>
      );
    }
    if (r.match_kind === 'title') {
      return (
        <span className="inline-flex items-center rounded-full bg-sky-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-sky-300">
          ✓ Title match
        </span>
      );
    }
    if (r.match_kind === 'pack') {
      return (
        <span className="inline-flex items-center rounded-full bg-purple-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-purple-300">
          📦 PACK {r.parsed.pack_label || ''}
        </span>
      );
    }
    if (r.parsed.is_pack) {
      return (
        <span className="inline-flex items-center rounded-full bg-zinc-800 px-2 py-0.5 text-[10.5px] text-zinc-300">
          📦 PACK
        </span>
      );
    }
    return (
      <span className="inline-flex items-center rounded-full bg-zinc-800 px-2 py-0.5 text-[10.5px] text-zinc-400">
        Other
      </span>
    );
  }

  function renderPeersBadge(r: ReleaseItem) {
    const testId = r.guid || releaseKey(r);
    if (r.protocol === 'ddl') {
      return (
        <span
          data-testid={`peers-badge-${testId}`}
          title="Direct HTTP Download via Guttarr built-in downloader"
          className="inline-flex items-center gap-1 rounded-full border border-teal-500/35 bg-teal-500/15 px-2.5 py-0.5 font-mono text-[11px] font-semibold whitespace-nowrap text-teal-300"
        >
          DIRECT
        </span>
      );
    }
    if (r.protocol === 'ed2k') {
      const healthCount = r.seeders > 0 ? r.seeders : r.peers;
      const isDead = healthCount === 0;
      const isLow = healthCount > 0 && healthCount < 5;
      const pillClasses = isDead
        ? 'border-red-500/40 bg-red-500/15 text-red-400'
        : isLow
          ? 'border-amber-500/35 bg-amber-500/15 text-amber-300'
          : 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300';
      const dotClasses = isDead ? 'bg-red-400' : isLow ? 'bg-amber-400' : 'bg-emerald-400';
      const label =
        r.seeders > 0 ? `${r.seeders} / ${r.peers}` : r.peers > 0 ? `${r.peers} src` : '0';
      const title =
        r.seeders > 0
          ? `${r.seeders} complete · ${r.peers} total sources`
          : `${r.peers} total sources (Kad reports total only)`;
      return (
        <span
          data-testid={`peers-badge-${testId}`}
          title={title}
          className="inline-flex items-center gap-1.5 whitespace-nowrap"
        >
          <span className="inline-flex items-center rounded-full border border-violet-500/35 bg-violet-500/15 px-2 py-0.5 font-mono text-[10.5px] font-semibold text-violet-300">
            ED2K
          </span>
          <span
            className={`inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-[11px] font-semibold ${pillClasses}`}
          >
            <span className={`inline-block h-1.5 w-1.5 rounded-full ${dotClasses}`} />
            {label}
          </span>
        </span>
      );
    }
    if (r.protocol === 'usenet') {
      const title = `Usenet NZB${r.grabs ? ` · ${r.grabs} grabs` : ''}`;
      return (
        <span
          data-testid={`peers-badge-${testId}`}
          title={title}
          className="inline-flex items-center gap-1.5 rounded-full border border-sky-500/30 bg-sky-500/10 px-2.5 py-0.5 font-mono text-[11px] font-semibold whitespace-nowrap text-sky-300"
        >
          NZB
        </span>
      );
    }

    const isDead = r.seeders === 0;
    const isLow = r.seeders > 0 && r.seeders < 5;
    const pillClasses = isDead
      ? 'border-red-500/40 bg-red-500/15 text-red-400'
      : isLow
        ? 'border-amber-500/35 bg-amber-500/15 text-amber-300'
        : 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300';
    const dotClasses = isDead ? 'bg-red-400' : isLow ? 'bg-amber-400' : 'bg-emerald-400';
    const statusLabel = isDead ? 'No seeders' : isLow ? 'Low seeders' : 'Healthy seeders';
    const title = `${statusLabel}: ${r.seeders} seeders · ${r.peers} leechers${r.grabs ? ` · ${r.grabs} grabs` : ''}`;

    return (
      <span
        data-testid={`peers-badge-${testId}`}
        title={title}
        className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 font-mono text-[11px] font-bold whitespace-nowrap ${pillClasses}`}
      >
        <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotClasses}`} />
        <span>
          {r.seeders}
          <span className="opacity-45 font-normal">/</span>
          <span className="opacity-80 font-medium">{r.peers}</span>
        </span>
      </span>
    );
  }

  function renderParsedChips(r: ReleaseItem) {
    const numLabel = r.parsed.is_pack
      ? r.parsed.pack_label || 'PACK'
      : r.parsed.issue_number
        ? `#${r.parsed.issue_number}`
        : '';
    const fmt = r.parsed.format && r.parsed.format !== 'unknown' ? r.parsed.format.toLowerCase() : '';
    const fmtClass =
      fmt === 'cbz'
        ? 'border-amber-500/30 bg-amber-500/10 text-amber-300'
        : fmt === 'cbr'
          ? 'border-sky-500/30 bg-sky-500/10 text-sky-300'
          : 'border-zinc-700 bg-zinc-900 text-zinc-300';

    if (!numLabel && !fmt && !r.parsed.language) {
      return <span className="text-zinc-500">—</span>;
    }

    return (
      <div className="flex flex-wrap gap-1">
        {numLabel && (
          <span className="rounded border border-zinc-700 bg-zinc-900 px-1.5 py-0.5 font-mono text-[10.5px] text-zinc-200">
            {numLabel}
          </span>
        )}
        {fmt && (
          <span className={`rounded border px-1.5 py-0.5 font-mono text-[10.5px] uppercase ${fmtClass}`}>
            {fmt}
          </span>
        )}
        {r.parsed.language && (
          <span className="rounded border border-zinc-700 bg-zinc-900 px-1.5 py-0.5 font-mono text-[10.5px] font-semibold text-zinc-100">
            {r.parsed.language}
          </span>
        )}
      </div>
    );
  }

  function getVisibleFlags(r: ReleaseItem): Array<{ key: string; label: string; title: string; className: string }> {
    if (!r.indexer_flags || r.indexer_flags.length === 0) return [];
    const out: Array<{ key: string; label: string; title: string; className: string }> = [];
    for (const flag of r.indexer_flags) {
      const f = flag.toLowerCase();
      if (f === 'freeleech') {
        out.push({
          key: f,
          label: 'FL',
          title: 'Freeleech — does not count against download ratio',
          className:
            'rounded border border-emerald-500/35 bg-emerald-500/15 px-1.5 py-0.5 text-[9.5px] font-bold tracking-wide text-emerald-300',
        });
      } else if (f === 'halfleech') {
        out.push({
          key: f,
          label: '½L',
          title: 'Halfleech — 50% download ratio',
          className:
            'rounded border border-sky-500/35 bg-sky-500/15 px-1.5 py-0.5 text-[9.5px] font-bold text-sky-300',
        });
      }
    }
    return out;
  }

  function renderFlags(r: ReleaseItem) {
    const flags = getVisibleFlags(r);
    if (flags.length === 0) return null;
    return flags.map((fl) => (
      <span key={fl.key} title={fl.title} className={fl.className}>
        {fl.label}
      </span>
    ));
  }

  function renderSortHeader(field: SortField, label: string) {
    const active = sortField === field;
    const arrow = active ? (sortDir === 'asc' ? '↑' : '↓') : '↕';
    return (
      <th
        className="px-3 py-2 whitespace-nowrap"
        aria-sort={active ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}
      >
        <button
          type="button"
          aria-label={`Sort by ${label}`}
          onClick={() => handleSortColumn(field)}
          className={`inline-flex cursor-pointer items-center gap-1 transition hover:text-white ${
            active ? 'font-semibold text-amber-300' : 'text-zinc-400'
          }`}
        >
          <span>{label}</span>
          <span className={`text-[10px] ${active ? 'text-amber-400' : 'opacity-40'}`}>{arrow}</span>
        </button>
      </th>
    );
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center overflow-hidden overscroll-contain bg-black/75 p-2.5 sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        className="flex max-h-[94dvh] w-full max-w-6xl flex-col space-y-2.5 overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900 p-3.5 shadow-2xl sm:max-h-[90vh] sm:space-y-3 sm:p-5"
      >
        {/* Header */}
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base font-semibold text-white">Interactive Release Search</h2>
              {hasTarget && (
                <span className="rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 font-mono text-[11px] font-semibold text-amber-300">
                  Target: {targetLabel}
                </span>
              )}
            </div>
            <p className="mt-0.5 hidden text-xs text-zinc-400 sm:block">
              Parallel smart search across Prowlarr and enabled indexers (title normalization, album
              titles &amp; packs).
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="shrink-0 cursor-pointer whitespace-nowrap rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs text-zinc-300 hover:text-white"
          >
            Close ✕
          </button>
        </div>

        {/* Manual / Smart Query Bar */}
        <form onSubmit={handleSubmit} className="flex flex-wrap items-center gap-2">
          <input
            type="search"
            aria-label="Release search query"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Custom manual query..."
            className="min-w-[180px] flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white focus:border-amber-500 focus:outline-none"
          />
          {hasTarget && (
            <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-zinc-200">
              <input
                type="checkbox"
                checked={onlyMatching}
                onChange={(e) => setOnlyMatching(e.target.checked)}
                className="accent-amber-500"
              />
              <span>Match {targetLabel} only</span>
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

        {/* Executed Query Chips */}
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

        {/* Client-side Filter & Sort Toolbar */}
        {releases.length > 0 && (
          <div className="flex flex-wrap items-center gap-2 rounded-xl border border-zinc-800 bg-zinc-950/80 p-2 sm:p-2.5">
            {isMobile && (
              <div className="flex w-full items-center gap-1.5">
                <button
                  type="button"
                  aria-expanded={mobileFiltersOpen}
                  onClick={() => setMobileFiltersOpen((prev) => !prev)}
                  className={`inline-flex cursor-pointer items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium whitespace-nowrap transition ${
                    mobileFiltersOpen || activeFilterCount > 0
                      ? 'border-amber-500/50 bg-amber-500/10 text-amber-300'
                      : 'border-zinc-700 bg-zinc-900 text-zinc-200'
                  }`}
                >
                  <span>Filters{activeFilterCount > 0 ? ` (${activeFilterCount})` : ''}</span>
                  <span className="text-[10px]">{mobileFiltersOpen ? '▲' : '▼'}</span>
                </button>
                <div className="ml-auto flex min-w-0 items-center gap-1">
                  <select
                    aria-label="Sort releases"
                    value={sortField}
                    onChange={(e) => handleSortSelect(e.target.value as SortField)}
                    className="max-w-[150px] cursor-pointer truncate rounded-lg border border-zinc-700 bg-zinc-900 px-2 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none"
                  >
                    <option value="score">Sort: Best match</option>
                    <option value="seeders">Sort: Seeders</option>
                    <option value="age">Sort: Age</option>
                    <option value="size">Sort: Size</option>
                    <option value="indexer">Sort: Indexer</option>
                    <option value="title">Sort: Title</option>
                  </select>
                  <button
                    type="button"
                    aria-label="Toggle sort direction"
                    title={
                      sortDir === 'asc'
                        ? 'Ascending (click to reverse)'
                        : 'Descending (click to reverse)'
                    }
                    onClick={() => setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'))}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-900 px-2 py-1.5 font-mono text-xs font-bold text-zinc-200 hover:border-amber-500/60 hover:text-amber-300"
                  >
                    {sortDir === 'asc' ? '↑' : '↓'}
                  </button>
                </div>
              </div>
            )}

            {(!isMobile || mobileFiltersOpen) && (
              <>
                <input
                  type="search"
                  aria-label="Filter results"
                  value={quickFilter}
                  onChange={(e) => setQuickFilter(e.target.value)}
                  placeholder="Filter results (title, team, tag…)"
                  className="min-w-[140px] flex-1 rounded-lg border border-zinc-700 bg-zinc-900 px-2.5 py-1.5 text-xs text-white placeholder-zinc-500 focus:border-amber-500 focus:outline-none"
                />

                <select
                  aria-label="Filter by indexer"
                  value={indexerFilter}
                  onChange={(e) => setIndexerFilter(e.target.value)}
                  className={`cursor-pointer rounded-lg border px-2.5 py-1.5 text-xs focus:border-amber-500 focus:outline-none ${
                    indexerFilter
                      ? 'border-amber-500/50 bg-amber-500/10 text-amber-300'
                      : 'border-zinc-700 bg-zinc-900 text-zinc-200'
                  }`}
                >
                  <option value="">All indexers ({releases.length})</option>
                  {filterOptions.indexers.map(([name, count]) => (
                    <option key={name} value={name}>
                      {name} ({count})
                    </option>
                  ))}
                </select>

                <select
                  aria-label="Filter by protocol"
                  value={protocolFilter}
                  onChange={(e) => setProtocolFilter(e.target.value)}
                  className={`cursor-pointer rounded-lg border px-2.5 py-1.5 text-xs focus:border-amber-500 focus:outline-none ${
                    protocolFilter
                      ? 'border-amber-500/50 bg-amber-500/10 text-amber-300'
                      : 'border-zinc-700 bg-zinc-900 text-zinc-200'
                  }`}
                >
                  <option value="">All protocols</option>
                  {filterOptions.protocols.map(([proto, count]) => (
                    <option key={proto} value={proto}>
                      {proto === 'ddl'
                        ? 'Direct (DDL)'
                        : proto === 'ed2k'
                          ? 'eD2k (eMule)'
                          : proto === 'usenet'
                            ? 'Usenet'
                            : 'Torrent'}{' '}
                      ({count})
                    </option>
                  ))}
                </select>

                {filterOptions.formats.length > 0 && (
                  <select
                    aria-label="Filter by format"
                    value={formatFilter}
                    onChange={(e) => setFormatFilter(e.target.value)}
                    className={`cursor-pointer rounded-lg border px-2.5 py-1.5 text-xs focus:border-amber-500 focus:outline-none ${
                      formatFilter
                        ? 'border-amber-500/50 bg-amber-500/10 text-amber-300'
                        : 'border-zinc-700 bg-zinc-900 text-zinc-200'
                    }`}
                  >
                    <option value="">All formats</option>
                    {filterOptions.formats.map(([fmt, count]) => (
                      <option key={fmt} value={fmt}>
                        {fmt.toUpperCase()} ({count})
                      </option>
                    ))}
                  </select>
                )}

                {filterOptions.langs.length > 0 && (
                  <select
                    aria-label="Filter by language"
                    value={langFilter}
                    onChange={(e) => setLangFilter(e.target.value)}
                    className={`cursor-pointer rounded-lg border px-2.5 py-1.5 text-xs focus:border-amber-500 focus:outline-none ${
                      langFilter
                        ? 'border-amber-500/50 bg-amber-500/10 text-amber-300'
                        : 'border-zinc-700 bg-zinc-900 text-zinc-200'
                    }`}
                  >
                    <option value="">All langs</option>
                    {filterOptions.langs.map(([lang, count]) => (
                      <option key={lang} value={lang}>
                        {lang} ({count})
                      </option>
                    ))}
                  </select>
                )}

                <button
                  type="button"
                  aria-pressed={hideDeadTorrents}
                  onClick={() => setHideDeadTorrents((prev) => !prev)}
                  title="Hide torrent releases with 0 seeders (keeps Usenet and Direct releases)"
                  className={`inline-flex cursor-pointer items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs whitespace-nowrap transition ${
                    hideDeadTorrents
                      ? 'border-emerald-500/40 bg-emerald-500/15 font-semibold text-emerald-300'
                      : 'border-zinc-700 bg-zinc-900 text-zinc-300 hover:border-zinc-600 hover:text-white'
                  }`}
                >
                  <span
                    className={`h-1.5 w-1.5 rounded-full ${hideDeadTorrents ? 'bg-emerald-400' : 'bg-zinc-500'}`}
                  />
                  <span>Hide 0 seeders</span>
                </button>

                {!isMobile && (
                  <div className="ml-auto flex items-center gap-1">
                    <select
                      aria-label="Sort releases"
                      value={sortField}
                      onChange={(e) => handleSortSelect(e.target.value as SortField)}
                      className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-900 px-2.5 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none"
                    >
                      <option value="score">Sort: Best match</option>
                      <option value="seeders">Sort: Seeders</option>
                      <option value="age">Sort: Age</option>
                      <option value="size">Sort: Size</option>
                      <option value="indexer">Sort: Indexer</option>
                      <option value="title">Sort: Title</option>
                    </select>
                    <button
                      type="button"
                      aria-label="Toggle sort direction"
                      title={
                        sortDir === 'asc'
                          ? 'Ascending (click to reverse)'
                          : 'Descending (click to reverse)'
                      }
                      onClick={() => setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'))}
                      className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-900 px-2 py-1.5 font-mono text-xs font-bold text-zinc-200 hover:border-amber-500/60 hover:text-amber-300"
                    >
                      {sortDir === 'asc' ? '↑' : '↓'}
                    </button>
                  </div>
                )}

                {hasActiveFilters && (
                  <button
                    type="button"
                    onClick={handleResetFilters}
                    className="cursor-pointer rounded-lg border border-dashed border-zinc-700 px-2.5 py-1.5 text-[11px] text-zinc-400 hover:border-zinc-500 hover:text-white"
                  >
                    Reset filters
                  </button>
                )}
              </>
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

        {/* Scrollable Results Table (Desktop) or Cards (Mobile) */}
        <div
          className={`min-h-[160px] flex-1 overscroll-contain rounded-xl border border-zinc-800 bg-zinc-950/40 ${
            isMobile ? 'overflow-x-hidden overflow-y-auto' : 'overflow-auto'
          }`}
        >
          {loading ? (
            <p className="p-6 text-center text-xs text-zinc-500">Querying indexers…</p>
          ) : visibleReleases.length === 0 ? (
            <p className="p-6 text-center text-xs text-zinc-500">
              {releases.length > 0
                ? `No matching release shown (${releases.length} other release(s) hidden by current filters).`
                : 'No releases found. Check Prowlarr / Indexers settings or try a custom manual query.'}
            </p>
          ) : isMobile ? (
            <div className="divide-y divide-zinc-800">
              {visibleReleases.map((r) => {
                const key = releaseKey(r);
                const isDead = r.protocol === 'torrent' && r.seeders === 0;
                const isGrabbed = grabbedKeys.has(key);
                const infoHref = safeHttpUrl(r.info_url);
                const age = formatReleaseAge(r.publish_date);

                return (
                  <div
                    key={key}
                    className={`min-w-0 space-y-2 p-3 transition ${isDead ? 'opacity-80 hover:opacity-100' : ''}`}
                  >
                    <div className="flex min-w-0 items-start justify-between gap-2">
                      <div className="min-w-0 flex-1 font-mono text-xs text-zinc-200 [overflow-wrap:anywhere]">
                        {r.title}
                      </div>
                      {infoHref && (
                        <a
                          href={infoHref}
                          target="_blank"
                          rel="noopener noreferrer"
                          aria-label={`View release details on ${r.indexer}`}
                          title={`View release details on ${r.indexer}`}
                          className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded border border-zinc-700 bg-zinc-900 text-zinc-400 transition hover:border-amber-500/60 hover:text-amber-300"
                        >
                          <ExternalLinkIcon />
                        </a>
                      )}
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                      {hasTarget && renderMatchBadge(r)}
                      {renderFlags(r)}
                      <span className="font-medium text-zinc-300">{r.indexer}</span>
                      <span
                        className={`rounded border px-1.5 py-0.5 font-mono text-[9.5px] font-bold uppercase ${
                          r.protocol === 'ed2k'
                            ? 'border-violet-500/35 bg-violet-500/15 text-violet-300'
                            : r.protocol === 'ddl'
                              ? 'border-teal-500/35 bg-teal-500/15 text-teal-300'
                              : r.protocol === 'usenet'
                                ? 'border-sky-500/30 bg-sky-500/10 text-sky-300'
                                : 'border-emerald-500/25 bg-emerald-500/10 text-emerald-300'
                        }`}
                      >
                        {r.protocol}
                      </span>
                    </div>

                    <div className="flex flex-wrap items-center gap-2 text-xs">
                      {renderParsedChips(r)}
                      <span
                        title={age.title}
                        className={`font-mono text-[11px] ${age.fresh ? 'text-zinc-200' : 'text-zinc-400'}`}
                      >
                        {age.text}
                      </span>
                      {r.size_bytes > 0 && (
                        <span className="font-mono text-[11px] text-zinc-300">
                          {formatBytes(r.size_bytes)}
                        </span>
                      )}
                      {r.grabs ? (
                        <span className="text-[10.5px] text-zinc-500">· {r.grabs} grabs</span>
                      ) : null}
                    </div>

                    <div className="flex items-center justify-between gap-2 border-t border-zinc-800/70 pt-2">
                      {renderPeersBadge(r)}
                      <button
                        type="button"
                        disabled={grabbing === key}
                        onClick={() => void handleGrab(r)}
                        className={`cursor-pointer rounded-lg px-3 py-1 text-xs font-semibold transition disabled:opacity-50 ${
                          isGrabbed
                            ? 'border border-emerald-500/40 bg-emerald-500/15 text-emerald-300 hover:bg-emerald-500/25'
                            : 'bg-amber-500 text-zinc-950 hover:bg-amber-400'
                        }`}
                      >
                        {isGrabbed ? '✓ Grabbed' : 'Grab ↓'}
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          ) : (
            <table className="w-full text-left text-xs">
              <thead className="sticky top-0 z-10 border-b border-zinc-800 bg-zinc-950 text-zinc-400">
                <tr>
                  {renderSortHeader('title', 'Release')}
                  {hasTarget && renderSortHeader('score', 'Match')}
                  {renderSortHeader('indexer', 'Indexer')}
                  <th className="px-3 py-2 whitespace-nowrap">Parsed</th>
                  {renderSortHeader('age', 'Age')}
                  {renderSortHeader('size', 'Size')}
                  {renderSortHeader('seeders', 'Peers')}
                  <th className="px-3 py-2 text-right whitespace-nowrap">Grab</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800/80">
                {visibleReleases.map((r) => {
                  const key = releaseKey(r);
                  const isDead =
                    (r.protocol === 'torrent' && r.seeders === 0) ||
                    (r.protocol === 'ed2k' && r.seeders === 0 && r.peers === 0);
                  const isGrabbed = grabbedKeys.has(key);
                  const infoHref = safeHttpUrl(r.info_url);
                  const age = formatReleaseAge(r.publish_date);

                  return (
                    <tr
                      key={key}
                      className={`transition hover:bg-zinc-900/60 ${isDead ? 'opacity-80 hover:opacity-100' : ''}`}
                    >
                      <td className="min-w-[220px] max-w-md px-3 py-2.5">
                        <div className="flex min-w-0 max-w-md items-start gap-1.5">
                          <div className="min-w-0 flex-1 font-mono text-zinc-200 [overflow-wrap:anywhere]">
                            {r.title}
                          </div>
                          {infoHref && (
                            <a
                              href={infoHref}
                              target="_blank"
                              rel="noopener noreferrer"
                              aria-label={`View release details on ${r.indexer}`}
                              title={`View release details on ${r.indexer}`}
                              className="mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded border border-zinc-700 bg-zinc-900 text-zinc-400 transition hover:border-amber-500/60 hover:text-amber-300"
                            >
                              <ExternalLinkIcon />
                            </a>
                          )}
                        </div>
                        {(getVisibleFlags(r).length > 0 ||
                          (r.matched_query && executedQueries.length > 1) ||
                          (r.grabs ?? 0) > 0) && (
                          <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[10px] text-zinc-500">
                            {renderFlags(r)}
                            {r.matched_query && executedQueries.length > 1 && (
                              <span>
                                via <span className="font-mono">{r.matched_query}</span>
                              </span>
                            )}
                            {(r.grabs ?? 0) > 0 && (
                              <span>
                                {r.matched_query && executedQueries.length > 1 ? '· ' : ''}
                                {r.grabs} grabs
                              </span>
                            )}
                          </div>
                        )}
                      </td>
                      {hasTarget && (
                        <td className="px-3 py-2.5 whitespace-nowrap">{renderMatchBadge(r)}</td>
                      )}
                      <td className="px-3 py-2.5 whitespace-nowrap">
                        <div className="flex flex-col gap-1">
                          <span className="text-zinc-300">{r.indexer}</span>
                          <span
                            className={`w-fit rounded border px-1.5 py-0.5 font-mono text-[9.5px] font-bold uppercase ${
                              r.protocol === 'ed2k'
                                ? 'border-violet-500/35 bg-violet-500/15 text-violet-300'
                                : r.protocol === 'ddl'
                                  ? 'border-teal-500/35 bg-teal-500/15 text-teal-300'
                                  : r.protocol === 'usenet'
                                    ? 'border-sky-500/30 bg-sky-500/10 text-sky-300'
                                    : 'border-emerald-500/25 bg-emerald-500/10 text-emerald-300'
                            }`}
                          >
                            {r.protocol}
                          </span>
                        </div>
                      </td>
                      <td className="px-3 py-2.5">{renderParsedChips(r)}</td>
                      <td
                        title={age.title}
                        className={`px-3 py-2.5 font-mono whitespace-nowrap ${
                          age.fresh ? 'text-zinc-200' : 'text-zinc-400'
                        }`}
                      >
                        {age.text}
                      </td>
                      <td className="px-3 py-2.5 font-mono whitespace-nowrap text-zinc-300">
                        {r.size_bytes > 0 ? (
                          formatBytes(r.size_bytes)
                        ) : (
                          <span className="text-zinc-500">—</span>
                        )}
                      </td>
                      <td className="px-3 py-2.5 whitespace-nowrap">{renderPeersBadge(r)}</td>
                      <td className="px-3 py-2.5 text-right whitespace-nowrap">
                        <button
                          type="button"
                          disabled={grabbing === key}
                          onClick={() => void handleGrab(r)}
                          className={`cursor-pointer rounded-lg px-3 py-1 font-semibold transition disabled:opacity-50 ${
                            isGrabbed
                              ? 'border border-emerald-500/40 bg-emerald-500/15 text-emerald-300 hover:bg-emerald-500/25'
                              : 'bg-amber-500 text-zinc-950 hover:bg-amber-400'
                          }`}
                        >
                          {isGrabbed ? '✓ Grabbed' : 'Grab ↓'}
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </div>

        {/* Footer: result count + color legend */}
        {!loading && releases.length > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-zinc-400">
            <span>
              Showing {visibleReleases.length} of {releases.length} release
              {releases.length === 1 ? '' : 's'}
              {visibleReleases.length !== releases.length
                ? ` (${releases.length - visibleReleases.length} hidden by filters)`
                : ''}
            </span>
            <div className="hidden flex-wrap items-center gap-3 text-[10.5px] text-zinc-500 sm:flex">
              <span className="inline-flex items-center gap-1">
                <span className="h-1.5 w-1.5 rounded-full bg-emerald-400" />
                5+ seeders
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="h-1.5 w-1.5 rounded-full bg-amber-400" />
                1–4 seeders
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="h-1.5 w-1.5 rounded-full bg-red-400" />
                0 seeders
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="h-1.5 w-1.5 rounded-full bg-sky-400" />
                Usenet (NZB)
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="h-1.5 w-1.5 rounded-full bg-teal-400" />
                Direct (DDL)
              </span>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
