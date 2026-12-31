import { useCallback, useEffect, useMemo, useState, type MouseEvent } from 'react';
import { api, type WantedIssue } from '../lib/api';
import { routeToPath } from '../lib/router';
import { ReleaseSearchModal } from './ReleaseSearchModal';

interface WantedViewProps {
  isAdmin: boolean;
  onOpenSeries: (seriesId: string) => void;
  onCountChange?: (releasedCount: number) => void;
}

type ReleaseTab = 'released' | 'upcoming' | 'all';
type SortKey = 'date' | 'series';

const GROUP_STORAGE_KEY = 'guttarr.wanted.groupBySeries';

function loadSavedGroupBySeries(): boolean {
  try {
    return localStorage.getItem(GROUP_STORAGE_KEY) === 'true';
  } catch {
    return false;
  }
}

function renderStatusPill(item: WantedIssue) {
  if (item.status === 'downloading') {
    return (
      <span className="inline-flex items-center gap-1 rounded-full border border-sky-500/35 bg-sky-500/15 px-2.5 py-0.5 text-[11px] font-medium text-sky-300">
        ⬇ Downloading
      </span>
    );
  }
  if (item.upcoming) {
    return (
      <span className="inline-flex items-center gap-1 rounded-full border border-indigo-500/35 bg-indigo-500/15 px-2.5 py-0.5 text-[11px] font-medium text-indigo-300">
        🗓 Upcoming
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1 rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-300">
      Missing
    </span>
  );
}

function renderIssueTypeBadge(issueType: string) {
  if (issueType === 'special') {
    return (
      <span className="rounded bg-purple-500/15 px-1.5 py-0.5 font-mono text-[10px] uppercase text-purple-300">
        HS
      </span>
    );
  }
  if (issueType === 'omnibus') {
    return (
      <span className="rounded bg-sky-500/15 px-1.5 py-0.5 font-mono text-[10px] uppercase text-sky-300">
        Omnibus
      </span>
    );
  }
  if (issueType === 'oneshot') {
    return (
      <span className="rounded bg-violet-500/15 px-1.5 py-0.5 font-mono text-[10px] uppercase text-violet-300">
        One-Shot
      </span>
    );
  }
  return null;
}

export function WantedView({ isAdmin, onOpenSeries, onCountChange }: WantedViewProps) {
  const [items, setItems] = useState<WantedIssue[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [tab, setTab] = useState<ReleaseTab>('released');
  const [search, setSearch] = useState('');
  const [rfFilter, setRfFilter] = useState('all');
  const [typeFilter, setTypeFilter] = useState('all');
  const [mediaFilter, setMediaFilter] = useState('all');
  const [groupBySeries, setGroupBySeries] = useState<boolean>(loadSavedGroupBySeries);
  const [sortKey, setSortKey] = useState<SortKey>('date');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('desc');

  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [busyId, setBusyId] = useState<string | null>(null);
  const [bulkBusy, setBulkBusy] = useState(false);
  const [toast, setToast] = useState<{ message: string; undoIds?: string[] } | null>(null);
  const [searchTarget, setSearchTarget] = useState<WantedIssue | null>(null);

  const loadData = useCallback(
    async (silent = false) => {
      if (silent) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const res = await api.listWanted({ release_filter: 'all' });
        const list = res.items ?? [];
        setItems(list);
        onCountChange?.(res.counts?.released ?? list.filter((x) => !x.upcoming).length);
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to load wanted issues');
      } finally {
        if (silent) setRefreshing(false);
        else setLoading(false);
      }
    },
    [onCountChange],
  );

  useEffect(() => {
    void loadData();
  }, [loadData]);

  function handleGroupToggle(checked: boolean) {
    setGroupBySeries(checked);
    try {
      localStorage.setItem(GROUP_STORAGE_KEY, String(checked));
    } catch {
      // Ignore storage failures.
    }
  }

  function handleToggleSort(key: SortKey) {
    if (sortKey === key) {
      setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
      return;
    }
    setSortKey(key);
    setSortDir(key === 'date' ? 'desc' : 'asc');
  }

  const rootFolderOptions = useMemo(() => {
    const map = new Map<string, string>();
    for (const it of items) {
      if (it.root_folder_id && it.root_folder_name) {
        map.set(it.root_folder_id, it.root_folder_name);
      }
    }
    return Array.from(map.entries()).sort((a, b) => a[1].localeCompare(b[1]));
  }, [items]);

  const counts = useMemo(() => {
    let released = 0;
    let upcoming = 0;
    for (const it of items) {
      if (it.upcoming) upcoming++;
      else released++;
    }
    return { released, upcoming, total: items.length };
  }, [items]);

  const visibleItems = useMemo(() => {
    const q = search.trim().toLowerCase();
    const filtered = items.filter((it) => {
      if (tab === 'released' && it.upcoming) return false;
      if (tab === 'upcoming' && !it.upcoming) return false;
      if (rfFilter !== 'all' && it.root_folder_id !== rfFilter) return false;
      if (mediaFilter !== 'all' && it.media_type.toLowerCase() !== mediaFilter) return false;
      if (typeFilter !== 'all') {
        if (typeFilter === 'volume') {
          if (it.issue_type !== 'volume' && it.issue_type !== 'issue' && it.issue_type !== 'oneshot') {
            return false;
          }
        } else if (it.issue_type !== typeFilter) {
          return false;
        }
      }
      if (
        q &&
        !it.series_title.toLowerCase().includes(q) &&
        !it.issue_title.toLowerCase().includes(q) &&
        !it.issue_number.toLowerCase().includes(q)
      ) {
        return false;
      }
      return true;
    });

    const dir = sortDir === 'asc' ? 1 : -1;
    return [...filtered].sort((a, b) => {
      if (sortKey === 'series') {
        const sCmp = a.series_title.localeCompare(b.series_title);
        if (sCmp !== 0) return sCmp * dir;
        return a.sort_order - b.sort_order;
      }
      const da = a.release_date || '';
      const db = b.release_date || '';
      if (da === '' && db !== '') return 1;
      if (da !== '' && db === '') return -1;
      if (da !== db) return da.localeCompare(db) * dir;
      const sCmp = a.series_title.localeCompare(b.series_title);
      if (sCmp !== 0) return sCmp;
      return b.sort_order - a.sort_order;
    });
  }, [items, tab, rfFilter, mediaFilter, typeFilter, search, sortKey, sortDir]);

  const visibleSeriesCount = useMemo(
    () => new Set(visibleItems.map((x) => x.series_id)).size,
    [visibleItems],
  );

  const groupedSeries = useMemo(() => {
    const map = new Map<
      string,
      {
        seriesId: string;
        seriesTitle: string;
        mediaType: string;
        rootFolderName: string;
        issues: WantedIssue[];
      }
    >();
    for (const it of visibleItems) {
      let grp = map.get(it.series_id);
      if (!grp) {
        grp = {
          seriesId: it.series_id,
          seriesTitle: it.series_title,
          mediaType: it.media_type,
          rootFolderName: it.root_folder_name,
          issues: [],
        };
        map.set(it.series_id, grp);
      }
      grp.issues.push(it);
    }
    return Array.from(map.values());
  }, [visibleItems]);

  function toggleOne(id: string, checked: boolean) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  function toggleMany(ids: string[], checked: boolean) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      for (const id of ids) {
        if (checked) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  }

  async function handleUnmonitorOne(item: WantedIssue) {
    setBusyId(item.issue_id);
    setError(null);
    try {
      await api.setIssueMonitored(item.issue_id, false);
      setItems((prev) => {
        const next = prev.filter((x) => x.issue_id !== item.issue_id);
        onCountChange?.(next.filter((x) => !x.upcoming).length);
        return next;
      });
      setSelectedIds((prev) => {
        const next = new Set(prev);
        next.delete(item.issue_id);
        return next;
      });
      setToast({
        message: `Unmonitored ${item.series_title} #${item.issue_number} — removed from Wanted.`,
        undoIds: [item.issue_id],
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to unmonitor issue');
    } finally {
      setBusyId(null);
    }
  }

  async function handleBulkUnmonitor() {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    setBulkBusy(true);
    setError(null);
    try {
      await api.bulkMonitorIssues(ids, false);
      const idSet = new Set(ids);
      setItems((prev) => {
        const next = prev.filter((x) => !idSet.has(x.issue_id));
        onCountChange?.(next.filter((x) => !x.upcoming).length);
        return next;
      });
      setSelectedIds(new Set());
      setToast({
        message: `Unmonitored ${ids.length} selected issue(s).`,
        undoIds: ids,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to unmonitor selected issues');
    } finally {
      setBulkBusy(false);
    }
  }

  async function handleUndo() {
    const ids = toast?.undoIds;
    if (!ids || ids.length === 0) return;
    setBulkBusy(true);
    setError(null);
    try {
      await api.bulkMonitorIssues(ids, true);
      setToast(null);
      await loadData(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to restore monitored state');
    } finally {
      setBulkBusy(false);
    }
  }

  function handleSeriesLinkClick(e: MouseEvent<HTMLAnchorElement>, seriesId: string) {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
      return;
    }
    e.preventDefault();
    onOpenSeries(seriesId);
  }

  const allVisibleSelected =
    visibleItems.length > 0 && visibleItems.every((it) => selectedIds.has(it.issue_id));

  return (
    <div className={`w-full space-y-5 ${isAdmin && selectedIds.size > 0 ? 'pb-20' : ''}`}>
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Wanted — Missing Issues</h1>
          <p className="mt-1 text-xs text-zinc-400">
            {visibleItems.length} missing monitored issue(s) across {visibleSeriesCount} series.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div
            role="tablist"
            aria-label="Release filter"
            className="inline-flex rounded-xl border border-zinc-800 bg-zinc-900 p-1 text-xs"
          >
            {(
              [
                ['released', 'Released', counts.released],
                ['upcoming', 'Upcoming', counts.upcoming],
                ['all', 'All', counts.total],
              ] as const
            ).map(([key, label, cnt]) => (
              <button
                key={key}
                type="button"
                role="tab"
                aria-selected={tab === key}
                onClick={() => setTab(key)}
                className={`cursor-pointer rounded-lg px-3 py-1.5 font-medium transition ${
                  tab === key
                    ? 'bg-amber-500 font-semibold text-zinc-950'
                    : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                {label} <span className="font-mono text-[11px] opacity-80">({cnt})</span>
              </button>
            ))}
          </div>
          <button
            type="button"
            disabled={refreshing}
            onClick={() => void loadData(true)}
            className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
          >
            {refreshing ? 'Refreshing…' : 'Refresh'}
          </button>
        </div>
      </div>

      {error && (
        <div className="rounded-xl border border-red-500/35 bg-red-500/10 px-4 py-2.5 text-xs text-red-200">
          {error}
        </div>
      )}

      {toast && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-200">
          <span>{toast.message}</span>
          <div className="flex items-center gap-2">
            {toast.undoIds && toast.undoIds.length > 0 && (
              <button
                type="button"
                disabled={bulkBusy}
                onClick={() => void handleUndo()}
                className="cursor-pointer rounded-lg border border-emerald-500/40 bg-emerald-500/15 px-2.5 py-1 text-xs font-medium text-emerald-100 hover:bg-emerald-500/25 disabled:opacity-50"
              >
                Undo
              </button>
            )}
            <button
              type="button"
              onClick={() => setToast(null)}
              className="cursor-pointer text-emerald-300/70 hover:text-emerald-200"
            >
              ✕
            </button>
          </div>
        </div>
      )}

      {/* Filter Toolbar */}
      <div className="flex flex-wrap items-center gap-2 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-3">
        <input
          type="search"
          aria-label="Filter wanted issues"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Filter by series or issue title..."
          className="min-w-[180px] flex-1 rounded-xl border border-zinc-700 bg-zinc-950 px-3 py-1.5 text-xs text-white focus:border-amber-500 focus:outline-none"
        />

        <select
          aria-label="Filter by root folder"
          value={rfFilter}
          onChange={(e) => setRfFilter(e.target.value)}
          className="rounded-xl border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none"
        >
          <option value="all">All Root Folders</option>
          {rootFolderOptions.map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </select>

        <select
          aria-label="Filter by issue type"
          value={typeFilter}
          onChange={(e) => setTypeFilter(e.target.value)}
          className="rounded-xl border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none"
        >
          <option value="all">All Issue Types</option>
          <option value="volume">Volumes / Issues</option>
          <option value="special">Specials (HS)</option>
          <option value="omnibus">Omnibuses</option>
        </select>

        <div className="inline-flex rounded-xl border border-zinc-800 bg-zinc-950 p-0.5 text-[11px]">
          {(['all', 'bd', 'comic', 'manga'] as const).map((m) => (
            <button
              key={m}
              type="button"
              onClick={() => setMediaFilter(m)}
              className={`cursor-pointer rounded-lg px-2.5 py-1 font-semibold uppercase transition ${
                mediaFilter === m
                  ? 'bg-amber-500 text-zinc-950'
                  : 'text-zinc-400 hover:text-zinc-200'
              }`}
            >
              {m}
            </button>
          ))}
        </div>

        <label className="inline-flex cursor-pointer items-center gap-2 rounded-xl border border-zinc-800 bg-zinc-950 px-3 py-1.5 text-xs text-zinc-300 select-none hover:border-zinc-700">
          <input
            type="checkbox"
            checked={groupBySeries}
            onChange={(e) => handleGroupToggle(e.target.checked)}
            className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
          />
          <span>Group by series</span>
        </label>
      </div>

      {/* Content */}
      {loading ? (
        <div className="rounded-2xl border border-zinc-800 bg-zinc-900/70 p-8 text-center text-xs text-zinc-500">
          Loading missing monitored issues…
        </div>
      ) : visibleItems.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 p-10 text-center text-xs text-zinc-400">
          {items.length === 0
            ? 'All monitored issues are already on disk!'
            : 'No missing monitored issues match your current filters.'}
        </div>
      ) : !groupBySeries ? (
        <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 bg-zinc-900 text-zinc-400">
                <tr>
                  {isAdmin && (
                    <th className="w-10 px-4 py-2.5">
                      <input
                        type="checkbox"
                        aria-label="Select all visible missing issues"
                        checked={allVisibleSelected}
                        onChange={(e) =>
                          toggleMany(
                            visibleItems.map((x) => x.issue_id),
                            e.target.checked,
                          )
                        }
                        className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
                      />
                    </th>
                  )}
                  <th className="px-4 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleToggleSort('series')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Series</span>
                      {sortKey === 'series' && (
                        <span className="text-amber-400">{sortDir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">Issue</th>
                  <th className="px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleToggleSort('date')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Release Date</span>
                      {sortKey === 'date' && (
                        <span className="text-amber-400">{sortDir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">Status</th>
                  {isAdmin && <th className="px-4 py-2.5 text-right">Actions</th>}
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {visibleItems.map((it) => {
                  const checked = selectedIds.has(it.issue_id);
                  return (
                    <tr
                      key={it.issue_id}
                      className={checked ? 'bg-amber-500/5' : 'hover:bg-zinc-800/30'}
                    >
                      {isAdmin && (
                        <td className="px-4 py-2.5">
                          <input
                            type="checkbox"
                            aria-label={`Select ${it.series_title} #${it.issue_number}`}
                            checked={checked}
                            onChange={(e) => toggleOne(it.issue_id, e.target.checked)}
                            className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
                          />
                        </td>
                      )}
                      <td className="px-4 py-2.5">
                        <a
                          href={routeToPath({ section: 'series-detail', seriesId: it.series_id })}
                          onClick={(e) => handleSeriesLinkClick(e, it.series_id)}
                          className="font-semibold text-white hover:text-amber-300 hover:underline"
                        >
                          {it.series_title}
                        </a>
                        <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-zinc-500">
                          <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] uppercase text-zinc-400">
                            {it.media_type}
                          </span>
                          {it.root_folder_name && <span>{it.root_folder_name}</span>}
                        </div>
                      </td>
                      <td className="px-3 py-2.5">
                        <div className="flex flex-wrap items-center gap-1.5">
                          {it.issue_type !== 'oneshot' && (
                            <span className="font-mono font-semibold text-amber-300">
                              #{it.issue_number}
                            </span>
                          )}
                          <span className="text-zinc-200">
                            {it.issue_type === 'oneshot' ? it.issue_title : `— ${it.issue_title}`}
                          </span>
                          {renderIssueTypeBadge(it.issue_type)}
                        </div>
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-zinc-400">
                        {it.release_date || '—'}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5">{renderStatusPill(it)}</td>
                      {isAdmin && (
                        <td className="whitespace-nowrap px-4 py-2.5 text-right">
                          <div className="inline-flex items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => setSearchTarget(it)}
                              className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-2.5 py-1 text-[11px] font-medium text-amber-200 hover:bg-amber-500/25"
                            >
                              🔍 Search
                            </button>
                            <button
                              type="button"
                              disabled={busyId === it.issue_id}
                              onClick={() => void handleUnmonitorOne(it)}
                              title="Unmonitor issue"
                              aria-label={`Unmonitor ${it.series_title} #${it.issue_number}`}
                              className="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg border border-amber-500/35 bg-amber-500/10 text-sm text-amber-400 hover:border-red-500/40 hover:bg-red-500/15 hover:text-red-300 disabled:opacity-40"
                            >
                              ★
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
      ) : (
        <div className="space-y-3">
          {groupedSeries.map((grp) => {
            const grpIds = grp.issues.map((x) => x.issue_id);
            const allGrpSelected = grpIds.every((id) => selectedIds.has(id));
            return (
              <div
                key={grp.seriesId}
                className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 bg-zinc-900 px-4 py-3 text-xs">
                  <div className="flex flex-wrap items-center gap-2.5">
                    {isAdmin && (
                      <input
                        type="checkbox"
                        aria-label={`Select all missing issues for ${grp.seriesTitle}`}
                        checked={allGrpSelected}
                        onChange={(e) => toggleMany(grpIds, e.target.checked)}
                        className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
                      />
                    )}
                    <a
                      href={routeToPath({ section: 'series-detail', seriesId: grp.seriesId })}
                      onClick={(e) => handleSeriesLinkClick(e, grp.seriesId)}
                      className="text-sm font-semibold text-white hover:text-amber-300 hover:underline"
                    >
                      {grp.seriesTitle}
                    </a>
                    <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] uppercase text-zinc-400">
                      {grp.mediaType}
                    </span>
                    {grp.rootFolderName && (
                      <span className="text-[11px] text-zinc-500">{grp.rootFolderName}</span>
                    )}
                  </div>
                  <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 font-mono text-[11px] font-medium text-amber-300">
                    {grp.issues.length} missing
                  </span>
                </div>
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-xs">
                    <tbody className="divide-y divide-zinc-800">
                      {grp.issues.map((it) => {
                        const checked = selectedIds.has(it.issue_id);
                        return (
                          <tr
                            key={it.issue_id}
                            className={checked ? 'bg-amber-500/5' : 'hover:bg-zinc-800/30'}
                          >
                            {isAdmin && (
                              <td className="w-10 px-4 py-2.5">
                                <input
                                  type="checkbox"
                                  aria-label={`Select ${it.series_title} #${it.issue_number}`}
                                  checked={checked}
                                  onChange={(e) => toggleOne(it.issue_id, e.target.checked)}
                                  className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
                                />
                              </td>
                            )}
                            <td className="px-3 py-2.5">
                              <div className="flex flex-wrap items-center gap-1.5">
                                {it.issue_type !== 'oneshot' && (
                                  <span className="font-mono font-semibold text-amber-300">
                                    #{it.issue_number}
                                  </span>
                                )}
                                <span className="text-zinc-200">
                                  {it.issue_type === 'oneshot'
                                    ? it.issue_title
                                    : `— ${it.issue_title}`}
                                </span>
                                {renderIssueTypeBadge(it.issue_type)}
                              </div>
                            </td>
                            <td className="w-32 whitespace-nowrap px-3 py-2.5 font-mono text-zinc-400">
                              {it.release_date || '—'}
                            </td>
                            <td className="w-36 whitespace-nowrap px-3 py-2.5">
                              {renderStatusPill(it)}
                            </td>
                            {isAdmin && (
                              <td className="w-36 whitespace-nowrap px-4 py-2.5 text-right">
                                <div className="inline-flex items-center gap-1.5">
                                  <button
                                    type="button"
                                    onClick={() => setSearchTarget(it)}
                                    className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-2.5 py-1 text-[11px] font-medium text-amber-200 hover:bg-amber-500/25"
                                  >
                                    🔍 Search
                                  </button>
                                  <button
                                    type="button"
                                    disabled={busyId === it.issue_id}
                                    onClick={() => void handleUnmonitorOne(it)}
                                    title="Unmonitor issue"
                                    aria-label={`Unmonitor ${it.series_title} #${it.issue_number}`}
                                    className="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg border border-amber-500/35 bg-amber-500/10 text-sm text-amber-400 hover:border-red-500/40 hover:bg-red-500/15 hover:text-red-300 disabled:opacity-40"
                                  >
                                    ★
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
            );
          })}
        </div>
      )}

      {/* Sticky Bulk Action Bar */}
      {isAdmin && selectedIds.size > 0 && (
        <div className="fixed inset-x-0 bottom-0 z-30 border-t border-zinc-700 bg-zinc-900/95 backdrop-blur md:left-60">
          <div className="flex w-full flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-8">
            <div className="flex items-center gap-3 text-xs">
              <span className="rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-1 font-mono font-semibold text-amber-300">
                {selectedIds.size} selected
              </span>
              <button
                type="button"
                onClick={() => setSelectedIds(new Set())}
                className="cursor-pointer text-zinc-400 underline hover:text-white"
              >
                Clear
              </button>
            </div>
            <button
              type="button"
              disabled={bulkBusy}
              onClick={() => void handleBulkUnmonitor()}
              className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
            >
              ☆ Unmonitor Selected
            </button>
          </div>
        </div>
      )}

      {searchTarget && (
        <ReleaseSearchModal
          initialQuery={
            searchTarget.issue_type === 'oneshot'
              ? searchTarget.series_title
              : `${searchTarget.series_title} ${searchTarget.issue_number}`
          }
          seriesId={searchTarget.series_id}
          issueId={searchTarget.issue_id}
          issueNumber={searchTarget.issue_number}
          issueType={searchTarget.issue_type}
          onClose={() => setSearchTarget(null)}
          onGrabbed={() => {
            const grabbedId = searchTarget.issue_id;
            setItems((prev) =>
              prev.map((x) => (x.issue_id === grabbedId ? { ...x, status: 'downloading' } : x)),
            );
            setToast({
              message:
                searchTarget.issue_type === 'oneshot'
                  ? `Sent ${searchTarget.series_title} (One-Shot) to download client.`
                  : `Sent ${searchTarget.series_title} #${searchTarget.issue_number} to download client.`,
            });
            void loadData(true);
          }}
        />
      )}
    </div>
  );
}
