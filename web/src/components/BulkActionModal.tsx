import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  api,
  type BackgroundJob,
  type BulkAction,
  type BulkOptions,
  type BulkPreviewResponse,
  type BulkRunResponse,
} from '../lib/api';

interface BulkActionModalProps {
  action: BulkAction;
  seriesIds?: string[];
  issueIds?: string[];
  onClose: () => void;
  onStarted: (res: BulkRunResponse) => void;
}

const ACTION_META: Record<BulkAction, { title: string; subtitle: string }> = {
  refresh_series: {
    title: 'Refresh Series Metadata',
    subtitle: 'Fetches series info & issue lists from each series primary provider (1 call / series).',
  },
  refresh_books: {
    title: 'Refresh Book Metadata (Enrich Issues)',
    subtitle:
      'Fetches rich per-book metadata (creators, summaries, characters, arcs) respecting provider rate limits.',
  },
  sync_comicinfo: {
    title: 'Sync ComicInfo.xml',
    subtitle:
      'Atomically embeds ComicInfo.xml into CBZ archives (hardlink-safe). Up-to-date hashes are skipped.',
  },
  rename: {
    title: 'Rename Files & Series Folders',
    subtitle:
      'Preview exact folder & file renames before applying. Path collisions are automatically blocked.',
  },
  convert: {
    title: 'Convert Archives to CBZ',
    subtitle: 'Hardlink-safe CBR / PDF → CBZ conversion. Original seeded inodes are never mutated.',
  },
};

function defaultOptionsFor(action: BulkAction): BulkOptions {
  switch (action) {
    case 'refresh_series':
      return { only_monitored: false, sync_comicinfo_after: false };
    case 'refresh_books':
      return {
        only_downloaded: true,
        skip_mode: 'never',
        exclude_extras: false,
        sync_comicinfo_after: true,
        max_items: 0,
      };
    case 'sync_comicinfo':
      return { skip_up_to_date: true };
    case 'rename':
      return { rename_folders: true, rename_files: true };
    case 'convert':
      return { convert_cbr: true, convert_pdf: true, embed_comicinfo_after: true };
  }
}

function loadSavedOptionsFor(action: BulkAction): BulkOptions {
  const defaults = defaultOptionsFor(action);
  if (typeof window === 'undefined' || !window.localStorage) return defaults;
  try {
    const raw = window.localStorage.getItem(`guttarr:bulk-options:${action}`);
    if (!raw) return defaults;
    const parsed = JSON.parse(raw) as Partial<BulkOptions>;
    return { ...defaults, ...parsed };
  } catch {
    return defaults;
  }
}

function saveOptionsFor(action: BulkAction, options: BulkOptions) {
  if (typeof window === 'undefined' || !window.localStorage) return;
  try {
    window.localStorage.setItem(`guttarr:bulk-options:${action}`, JSON.stringify(options));
  } catch {
    // Ignore storage quota / private mode failures.
  }
}

function formatDuration(sec: number): string {
  if (sec <= 0) return '< 1s';
  if (sec < 60) return `~${Math.ceil(sec)}s`;
  const m = Math.floor(sec / 60);
  const r = Math.ceil(sec % 60);
  return r > 0 ? `~${m}m ${r}s` : `~${m}m`;
}

export function BulkActionModal({
  action,
  seriesIds,
  issueIds,
  onClose,
  onStarted,
}: BulkActionModalProps) {
  const [options, setOptions] = useState<BulkOptions>(() => loadSavedOptionsFor(action));

  useEffect(() => {
    saveOptionsFor(action, options);
  }, [action, options]);
  const [preview, setPreview] = useState<BulkPreviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [excludedKeys, setExcludedKeys] = useState<Set<string>>(() => new Set());
  const [expandedSeries, setExpandedSeries] = useState<Set<string>>(() => new Set());
  const [searchText, setSearchText] = useState('');
  const [showSkipped, setShowSkipped] = useState(false);
  const [liveActiveJobId, setLiveActiveJobId] = useState<string | undefined>(undefined);

  const seriesIdsKey = (seriesIds ?? []).join(',');
  const issueIdsKey = (issueIds ?? []).join(',');
  const stableSeriesIds = useMemo(
    () => (seriesIdsKey ? seriesIdsKey.split(',') : undefined),
    [seriesIdsKey],
  );
  const stableIssueIds = useMemo(
    () => (issueIdsKey ? issueIdsKey.split(',') : undefined),
    [issueIdsKey],
  );

  const isIssueScoped = Boolean(stableIssueIds && stableIssueIds.length > 0);

  const loadPreview = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.previewBulkAction({
        action,
        series_ids: stableSeriesIds,
        issue_ids: stableIssueIds,
        options,
      });
      setPreview(res);
      setLiveActiveJobId(res.active_bulk_job_id);
      setExpandedSeries((prev) => {
        if (prev.size > 0) return prev;
        const actionable = res.groups.filter((g) => g.eligible_count > 0);
        if (actionable.length <= 2) {
          return new Set(actionable.map((g) => g.series_id));
        }
        return actionable[0] ? new Set([actionable[0].series_id]) : new Set();
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load bulk preview');
    } finally {
      setLoading(false);
    }
  }, [action, stableSeriesIds, stableIssueIds, options]);

  useEffect(() => {
    void loadPreview();
  }, [loadPreview]);

  // Keep the single-job lock indicator synced with live SSE without re-fetching preview.
  useEffect(() => {
    const onJobUpdate = (ev: Event) => {
      const job = (ev as CustomEvent<BackgroundJob>).detail;
      if (!job || !job.kind.startsWith('bulk-')) return;
      if (job.status === 'running') {
        setLiveActiveJobId(job.id);
      } else {
        setLiveActiveJobId((cur) => (cur === job.id ? undefined : cur));
      }
    };
    window.addEventListener('guttarr:job-update', onJobUpdate);
    return () => window.removeEventListener('guttarr:job-update', onJobUpdate);
  }, []);

  // Lock background page scrolling while the dry-run modal is open.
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

  const stats = useMemo(() => {
    let included = 0;
    let excluded = 0;
    let skipped = 0;
    const reqByProvider: Record<string, number> = {};

    if (preview) {
      for (const g of preview.groups) {
        for (const it of g.items) {
          if (it.skip_reason) {
            skipped++;
          } else if (excludedKeys.has(it.key)) {
            excluded++;
          } else {
            included++;
            if (it.provider) {
              reqByProvider[it.provider] = (reqByProvider[it.provider] ?? 0) + 1;
            }
          }
        }
      }
    }

    const load = (preview?.provider_load ?? [])
      .map((pl) => {
        const requests = reqByProvider[pl.provider] ?? 0;
        const rpm = pl.rate_limit_rpm > 0 ? pl.rate_limit_rpm : 20;
        const estimated_seconds = requests > 0 ? Math.ceil((requests * 60) / rpm) : 0;
        return { ...pl, requests, estimated_seconds };
      })
      .filter((pl) => pl.requests > 0);

    const totalEstimatedSeconds = load.reduce((acc, pl) => acc + pl.estimated_seconds, 0);
    return { included, excluded, skipped, load, totalEstimatedSeconds };
  }, [preview, excludedKeys]);

  function toggleItem(key: string) {
    setExcludedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  function toggleGroup(seriesId: string, include: boolean) {
    if (!preview) return;
    const grp = preview.groups.find((g) => g.series_id === seriesId);
    if (!grp) return;
    setExcludedKeys((prev) => {
      const next = new Set(prev);
      for (const it of grp.items) {
        if (it.skip_reason) continue;
        if (include) next.delete(it.key);
        else next.add(it.key);
      }
      return next;
    });
  }

  function setAllEligible(include: boolean) {
    if (!preview) return;
    if (include) {
      setExcludedKeys(new Set());
      return;
    }
    const all = new Set<string>();
    for (const g of preview.groups) {
      for (const it of g.items) {
        if (!it.skip_reason) all.add(it.key);
      }
    }
    setExcludedKeys(all);
  }

  function toggleExpand(seriesId: string) {
    setExpandedSeries((prev) => {
      const next = new Set(prev);
      if (next.has(seriesId)) next.delete(seriesId);
      else next.add(seriesId);
      return next;
    });
  }

  function setAllExpanded(open: boolean) {
    if (!preview) return;
    setExpandedSeries(open ? new Set(preview.groups.map((g) => g.series_id)) : new Set());
  }

  async function handleRun() {
    if (!preview || stats.included === 0 || submitting) return;
    setSubmitting(true);
    setError(null);
    try {
      const res = await api.runBulkAction({
        action,
        series_ids: stableSeriesIds,
        issue_ids: stableIssueIds,
        excluded_keys: Array.from(excludedKeys),
        options,
      });
      onStarted(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to start bulk action');
    } finally {
      setSubmitting(false);
    }
  }

  const meta = ACTION_META[action];
  const isProviderAction = action === 'refresh_books' || action === 'refresh_series';
  const isHeavyLoad =
    stats.totalEstimatedSeconds >= 120 ||
    stats.load.some((p) => p.provider === 'comicvine' && p.requests >= 10);
  const q = searchText.trim().toLowerCase();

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
        aria-label={meta.title}
        className="flex max-h-[92vh] w-full max-w-4xl flex-col overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900 shadow-2xl"
      >
        {/* Header */}
        <div className="flex items-start justify-between gap-3 border-b border-zinc-800 px-5 py-4">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base font-bold text-white">{meta.title}</h2>
              <span className="rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-amber-300">
                DRY-RUN
              </span>
            </div>
            <p className="mt-0.5 text-xs text-zinc-400">{meta.subtitle}</p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs text-zinc-300 hover:text-white"
          >
            Close ✕
          </button>
        </div>

        {/* Action-specific Options */}
        <div className="flex flex-wrap items-center gap-x-5 gap-y-2.5 border-b border-zinc-800 bg-zinc-950/70 px-5 py-3 text-xs">
          {action === 'refresh_series' && (
            <>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={Boolean(options.only_monitored)}
                  onChange={(e) => setOptions((o) => ({ ...o, only_monitored: e.target.checked }))}
                  className="accent-amber-500"
                />
                <span>Only monitored series</span>
              </label>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={Boolean(options.sync_comicinfo_after)}
                  onChange={(e) =>
                    setOptions((o) => ({ ...o, sync_comicinfo_after: e.target.checked }))
                  }
                  className="accent-amber-500"
                />
                <span>Sync outdated ComicInfo.xml afterward</span>
              </label>
            </>
          )}

          {action === 'refresh_books' && (
            <>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={Boolean(options.only_downloaded)}
                  onChange={(e) => setOptions((o) => ({ ...o, only_downloaded: e.target.checked }))}
                  className="accent-amber-500"
                />
                <span>
                  Only books on disk <span className="text-emerald-400">(recommended)</span>
                </span>
              </label>
              <label className="inline-flex items-center gap-2 text-zinc-200">
                <span>Enrichment:</span>
                <select
                  aria-label="Enrichment filter"
                  value={options.skip_mode ?? 'never'}
                  onChange={(e) =>
                    setOptions((o) => ({
                      ...o,
                      skip_mode: e.target.value as 'never' | '30d' | 'force',
                    }))
                  }
                  className="rounded-lg border border-zinc-700 bg-zinc-900 px-2 py-1 text-xs text-white"
                >
                  <option value="never">Skip already enriched</option>
                  <option value="30d">Skip enriched &lt; 30 days</option>
                  <option value="force">Force all (re-fetch)</option>
                </select>
              </label>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={Boolean(options.exclude_extras)}
                  onChange={(e) => setOptions((o) => ({ ...o, exclude_extras: e.target.checked }))}
                  className="accent-amber-500"
                />
                <span>Exclude HS / Omnibuses</span>
              </label>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={Boolean(options.sync_comicinfo_after)}
                  onChange={(e) =>
                    setOptions((o) => ({ ...o, sync_comicinfo_after: e.target.checked }))
                  }
                  className="accent-amber-500"
                />
                <span>Sync modified ComicInfo.xml afterward</span>
              </label>
              <label className="inline-flex items-center gap-1.5 text-zinc-300">
                <span>Batch cap:</span>
                <input
                  type="number"
                  min={0}
                  max={500}
                  value={options.max_items ?? 0}
                  onChange={(e) =>
                    setOptions((o) => ({
                      ...o,
                      max_items: Math.max(0, Number(e.target.value) || 0),
                    }))
                  }
                  className="w-16 rounded-lg border border-zinc-700 bg-zinc-900 px-2 py-0.5 font-mono text-xs text-white"
                />
                <span className="text-[11px] text-zinc-500">(0 = unlimited)</span>
              </label>
            </>
          )}

          {action === 'sync_comicinfo' && (
            <>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={options.skip_up_to_date !== false}
                  onChange={(e) => setOptions((o) => ({ ...o, skip_up_to_date: e.target.checked }))}
                  className="accent-amber-500"
                />
                <span>Skip archives already up to date (matching SHA-256 hash)</span>
              </label>
              <span className="text-[11px] text-zinc-400">
                Non-CBZ files (CBR/PDF) are skipped automatically — use Convert to CBZ first.
              </span>
            </>
          )}

          {action === 'rename' && (
            <>
              {!isIssueScoped && (
                <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                  <input
                    type="checkbox"
                    checked={options.rename_folders !== false}
                    onChange={(e) => setOptions((o) => ({ ...o, rename_folders: e.target.checked }))}
                    className="accent-amber-500"
                  />
                  <span>Rename series folders</span>
                </label>
              )}
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={options.rename_files !== false}
                  onChange={(e) => setOptions((o) => ({ ...o, rename_files: e.target.checked }))}
                  className="accent-amber-500"
                />
                <span>Rename comic files</span>
              </label>
            </>
          )}

          {action === 'convert' && (
            <>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={options.convert_cbr !== false}
                  onChange={(e) => setOptions((o) => ({ ...o, convert_cbr: e.target.checked }))}
                  className="accent-amber-500"
                />
                <span>Convert CBR → CBZ</span>
              </label>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={options.convert_pdf !== false}
                  onChange={(e) => setOptions((o) => ({ ...o, convert_pdf: e.target.checked }))}
                  className="accent-amber-500"
                />
                <span>Convert PDF → CBZ</span>
              </label>
              <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-200">
                <input
                  type="checkbox"
                  checked={options.embed_comicinfo_after !== false}
                  onChange={(e) =>
                    setOptions((o) => ({ ...o, embed_comicinfo_after: e.target.checked }))
                  }
                  className="accent-amber-500"
                />
                <span>Embed ComicInfo.xml after conversion</span>
              </label>
            </>
          )}
        </div>

        {/* Provider Load / Local Operation Impact Banner */}
        <div
          className={`flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 px-5 py-2.5 text-xs ${
            isProviderAction
              ? isHeavyLoad
                ? 'bg-amber-500/10 text-amber-200'
                : 'bg-sky-500/10 text-sky-200'
              : 'bg-zinc-900/80 text-zinc-300'
          }`}
        >
          {isProviderAction ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-semibold">
                  {isHeavyLoad ? '⚠️ Provider Load Estimate:' : '⚡ Provider Load Estimate:'}
                </span>
                {stats.load.length === 0 ? (
                  <span className="text-zinc-400">0 provider requests</span>
                ) : (
                  stats.load.map((pl) => (
                    <span
                      key={pl.provider}
                      className="rounded-full bg-zinc-900/90 px-2.5 py-0.5 font-mono text-[11px] text-zinc-200"
                    >
                      {pl.display_name}: {pl.requests} req ({formatDuration(pl.estimated_seconds)} @{' '}
                      {pl.rate_limit_rpm} RPM)
                    </span>
                  ))
                )}
              </div>
              <span className="font-mono font-semibold">
                Est. duration: {formatDuration(stats.totalEstimatedSeconds)}
              </span>
            </>
          ) : (
            <>
              <span>
                🛡️ <strong className="text-white">Hardlink-safe local operation</strong> — no
                external provider requests.
              </span>
              <span className="font-mono text-[11px] text-zinc-400">
                Single-job queue · cancellable anytime
              </span>
            </>
          )}
        </div>

        {/* Tree Controls */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 bg-zinc-900 px-5 py-2.5 text-xs">
          <div className="flex min-w-[200px] flex-1 flex-wrap items-center gap-2">
            <input
              type="search"
              value={searchText}
              onChange={(e) => setSearchText(e.target.value)}
              placeholder="Search series or file inside preview..."
              className="w-full max-w-xs rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1 text-xs text-white focus:border-amber-500 focus:outline-none"
            />
            <button
              type="button"
              onClick={() => setAllExpanded(true)}
              className="cursor-pointer text-[11px] text-zinc-400 hover:text-white"
            >
              Expand all
            </button>
            <span className="text-zinc-700">·</span>
            <button
              type="button"
              onClick={() => setAllExpanded(false)}
              className="cursor-pointer text-[11px] text-zinc-400 hover:text-white"
            >
              Collapse
            </button>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <label className="inline-flex cursor-pointer items-center gap-1.5 text-zinc-300">
              <input
                type="checkbox"
                checked={showSkipped}
                onChange={(e) => setShowSkipped(e.target.checked)}
                className="accent-amber-500"
              />
              <span>Show skipped ({stats.skipped})</span>
            </label>
            <button
              type="button"
              onClick={() => setAllEligible(true)}
              className="cursor-pointer text-[11px] font-medium text-amber-400 hover:underline"
            >
              Include all
            </button>
            <button
              type="button"
              onClick={() => setAllEligible(false)}
              className="cursor-pointer text-[11px] text-zinc-400 hover:text-white hover:underline"
            >
              Exclude all
            </button>
          </div>
        </div>

        {/* Body: Expandable Series -> Items Tree */}
        <div className="flex-1 space-y-2.5 overflow-y-auto overscroll-contain p-5">
          {error && (
            <div
              role="alert"
              className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300"
            >
              {error}
            </div>
          )}

          {loading ? (
            <p className="py-8 text-center text-xs text-zinc-500">Computing dry-run preview…</p>
          ) : !preview || preview.groups.length === 0 ? (
            <p className="py-8 text-center text-xs text-zinc-500">No items found for selection.</p>
          ) : !showSkipped && preview.total_eligible === 0 ? (
            <p className="py-8 text-center text-xs text-zinc-400">
              Nothing to process — all {preview.total_skipped} item(s) are already skipped (enable
              &ldquo;Show skipped&rdquo; above to inspect).
            </p>
          ) : (
            preview.groups.map((g) => {
              if (!showSkipped && g.eligible_count === 0) return null;
              const visibleItems = g.items.filter((it) => {
                if (!showSkipped && it.skip_reason) return false;
                if (
                  q &&
                  !g.series_title.toLowerCase().includes(q) &&
                  !it.label.toLowerCase().includes(q) &&
                  !it.detail.toLowerCase().includes(q)
                ) {
                  return false;
                }
                return true;
              });
              if (visibleItems.length === 0 && q) return null;

              const eligible = g.items.filter((it) => !it.skip_reason);
              const includedCount = eligible.filter((it) => !excludedKeys.has(it.key)).length;
              const allIncluded = eligible.length > 0 && includedCount === eligible.length;
              const expanded = expandedSeries.has(g.series_id);

              return (
                <div
                  key={g.series_id}
                  className="overflow-hidden rounded-xl border border-zinc-800 bg-zinc-950/60"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs hover:bg-zinc-900/70">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <input
                        type="checkbox"
                        aria-label={`Include series ${g.series_title}`}
                        checked={allIncluded}
                        disabled={eligible.length === 0}
                        onChange={(e) => toggleGroup(g.series_id, e.target.checked)}
                        className="h-4 w-4 cursor-pointer accent-amber-500 disabled:opacity-30"
                      />
                      <button
                        type="button"
                        onClick={() => toggleExpand(g.series_id)}
                        className="flex min-w-0 cursor-pointer items-center gap-2 text-left"
                      >
                        <span className="w-3 text-zinc-500">{expanded ? '▾' : '▸'}</span>
                        <span className="truncate font-semibold text-white">{g.series_title}</span>
                        <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                          {g.provider}
                        </span>
                      </button>
                    </div>
                    <div className="flex items-center gap-2 font-mono text-[11px]">
                      <span
                        className={
                          includedCount > 0 ? 'font-semibold text-amber-400' : 'text-zinc-500'
                        }
                      >
                        {includedCount} to process
                      </span>
                      {g.skipped_count > 0 && (
                        <span className="text-zinc-500">· {g.skipped_count} skipped</span>
                      )}
                    </div>
                  </div>

                  {expanded && (
                    <div className="divide-y divide-zinc-800/70 border-t border-zinc-800/80 bg-zinc-950/40">
                      {visibleItems.length === 0 ? (
                        <div className="px-10 py-2.5 text-[11px] text-zinc-500">
                          All items in this series are auto-skipped (enable &ldquo;Show skipped&rdquo;
                          to inspect).
                        </div>
                      ) : (
                        visibleItems.map((it) => {
                          const isSkipped = Boolean(it.skip_reason);
                          const isIncluded = !isSkipped && !excludedKeys.has(it.key);
                          return (
                            <div
                              key={it.key}
                              className={`flex flex-wrap items-center justify-between gap-2 px-4 py-2 pl-9 text-xs ${
                                isSkipped ? 'opacity-50' : ''
                              }`}
                            >
                              <label
                                className={`flex min-w-0 flex-1 items-start gap-2.5 ${
                                  isSkipped ? 'cursor-default' : 'cursor-pointer'
                                }`}
                              >
                                <input
                                  type="checkbox"
                                  checked={isIncluded}
                                  disabled={isSkipped}
                                  onChange={() => toggleItem(it.key)}
                                  className="mt-0.5 h-3.5 w-3.5 accent-amber-500"
                                />
                                <div className="min-w-0">
                                  <div
                                    className={`break-all font-mono text-[11px] ${
                                      isIncluded
                                        ? 'text-zinc-100'
                                        : 'text-zinc-400 line-through'
                                    }`}
                                  >
                                    {it.kind === 'folder' ? `📁 ${it.label}` : it.label}
                                  </div>
                                  <div
                                    className={`break-all text-[11px] ${
                                      !isSkipped && action === 'rename'
                                        ? it.kind === 'folder'
                                          ? 'font-mono text-amber-300'
                                          : 'font-mono text-emerald-400'
                                        : 'text-zinc-500'
                                    }`}
                                  >
                                    {it.detail}
                                  </div>
                                </div>
                              </label>
                              {isSkipped ? (
                                <span className="shrink-0 rounded-full bg-zinc-800 px-2 py-0.5 text-[10px] text-zinc-400">
                                  Skipped: {it.skip_reason}
                                </span>
                              ) : isIncluded ? (
                                <span className="shrink-0 rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] text-emerald-300">
                                  Included
                                </span>
                              ) : (
                                <span className="shrink-0 rounded-full bg-zinc-800 px-2 py-0.5 text-[10px] text-zinc-400">
                                  Excluded
                                </span>
                              )}
                            </div>
                          );
                        })
                      )}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>

        {/* Footer */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-zinc-800 bg-zinc-950/80 px-5 py-3.5 text-xs">
          <div className="text-zinc-300">
            <strong className="text-white">{stats.included}</strong> item(s) to process ·{' '}
            <span className="text-zinc-400">{stats.skipped} auto-skipped</span>
            {stats.excluded > 0 && (
              <>
                {' '}
                · <span className="text-amber-300">{stats.excluded} manually excluded</span>
              </>
            )}
          </div>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3.5 py-2 font-medium text-zinc-200 hover:bg-zinc-700"
            >
              Cancel
            </button>
            <button
              type="button"
              disabled={
                loading ||
                submitting ||
                stats.included === 0 ||
                Boolean(liveActiveJobId)
              }
              onClick={() => void handleRun()}
              className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 hover:bg-amber-400 disabled:cursor-not-allowed disabled:opacity-45"
            >
              {liveActiveJobId
                ? 'Another Bulk Job is Running…'
                : submitting
                  ? 'Starting…'
                  : `Run on ${stats.included} item(s)`}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
