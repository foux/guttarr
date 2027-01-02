import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import {
  api,
  formatBytes,
  type BackgroundJob,
  type QueueItem,
  type QueueSnapshot,
  type QueueWatcherStatus,
} from '../lib/api';
import { FolderBrowserModal } from './FolderBrowserModal';
import { ManualImportModal, type ManualImportTarget } from './ManualImportModal';
import { ReleaseSearchModal } from './ReleaseSearchModal';

const LAST_IMPORT_FOLDER_KEY = 'guttarr.manualImport.lastFolder';

function loadLastImportFolder(): string {
  try {
    return localStorage.getItem(LAST_IMPORT_FOLDER_KEY) || '';
  } catch {
    return '';
  }
}

function folderBaseName(path: string): string {
  const clean = path.replace(/\/+$/, '');
  const idx = clean.lastIndexOf('/');
  return idx >= 0 ? clean.slice(idx + 1) || clean : clean || 'Folder';
}

interface ActivityQueueViewProps {
  isAdmin?: boolean;
}

type QueueSortKey = 'status' | 'added' | 'title' | 'size';

function importStatePriority(state?: QueueItem['import_state']): number {
  switch (state) {
    case 'importing':
      return 0;
    case 'downloading':
      return 1;
    case 'needs_manual_import':
      return 2;
    case 'partial':
      return 3;
    case 'pending_import':
      return 4;
    case 'stalled':
      return 5;
    case 'imported':
      return 6;
    default:
      return 7;
  }
}

function formatAddedAt(iso?: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleString(undefined, {
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function formatETA(seconds?: number): string {
  if (!seconds || seconds <= 0) return '';
  if (seconds < 60) return `${seconds}s`;
  const mins = Math.floor(seconds / 60);
  const secs = seconds % 60;
  if (mins < 60) return `${mins}m ${secs}s`;
  const hrs = Math.floor(mins / 60);
  return `${hrs}h ${mins % 60}m`;
}

function renderImportBadge(item: QueueItem) {
  if (item.status === 'error') {
    return (
      <span className="inline-flex rounded-full border border-red-500/40 bg-red-500/15 px-2.5 py-0.5 text-[11px] font-medium text-red-300">
        ✕ Error
      </span>
    );
  }
  if (item.status === 'retrying') {
    const label =
      item.max_retries && item.max_retries > 0
        ? `↻ Retrying ${item.retry_count ?? 1}/${item.max_retries}`
        : '↻ Retrying';
    return (
      <span className="inline-flex rounded-full border border-amber-500/45 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-300">
        {label}
      </span>
    );
  }
  if (item.status === 'queued') {
    return (
      <span className="inline-flex rounded-full border border-zinc-600/70 bg-zinc-800/80 px-2.5 py-0.5 text-[11px] font-medium text-zinc-300">
        Queued
      </span>
    );
  }
  switch (item.import_state) {
    case 'importing':
      return (
        <span className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/45 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-300">
          <span className="inline-block h-1.5 w-1.5 animate-pulse rounded-full bg-amber-400" />
          Importing…
        </span>
      );
    case 'imported':
      return (
        <span className="inline-flex rounded-full border border-emerald-500/35 bg-emerald-500/15 px-2.5 py-0.5 text-[11px] font-medium text-emerald-300">
          ✓ Imported
        </span>
      );
    case 'needs_manual_import':
      return (
        <span className="inline-flex rounded-full border border-orange-500/35 bg-orange-500/15 px-2.5 py-0.5 text-[11px] font-medium text-orange-300">
          ⚠ Needs Manual Import
        </span>
      );
    case 'partial':
      return (
        <span className="inline-flex rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-300">
          ⚠ Pack / Partial
        </span>
      );
    case 'pending_import':
      return (
        <span className="inline-flex rounded-full border border-sky-500/35 bg-sky-500/15 px-2.5 py-0.5 text-[11px] font-medium text-sky-300">
          ⏳ Pending Import
        </span>
      );
    case 'downloading':
      return (
        <span className="inline-flex rounded-full border border-indigo-500/35 bg-indigo-500/15 px-2.5 py-0.5 text-[11px] font-medium text-indigo-300">
          Downloading
        </span>
      );
    case 'stalled':
      return (
        <span className="inline-flex rounded-full border border-zinc-600/70 bg-zinc-800/80 px-2.5 py-0.5 text-[11px] font-medium text-zinc-300">
          ⏸ Stalled
        </span>
      );
    default:
      return <span className="capitalize text-zinc-300">{item.status}</span>;
  }
}

function renderWatcherBadge(watcher: QueueWatcherStatus | null) {
  if (!watcher) return null;
  const secs = Math.max(1, Math.round(watcher.poll_interval_ms / 1000));
  if (watcher.state === 'active') {
    return (
      <span
        title="Monitoring active download(s) — auto-import triggers immediately on completion"
        className="inline-flex items-center gap-1.5 rounded-full border border-emerald-500/35 bg-emerald-500/10 px-2.5 py-0.5 font-mono text-[11px] text-emerald-300"
      >
        <span className="inline-block h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-400" />
        Live ({secs}s)
      </span>
    );
  }
  if (watcher.state === 'cooldown') {
    return (
      <span
        title="No active download progress detected — backing off to idle"
        className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/35 bg-amber-500/10 px-2.5 py-0.5 font-mono text-[11px] text-amber-300"
      >
        <span className="inline-block h-1.5 w-1.5 rounded-full bg-amber-400" />
        Cooling down ({secs}s)
      </span>
    );
  }
  return (
    <span
      title="Watcher paused while no download is actively progressing (scheduled auto-import still checks periodically)"
      className="inline-flex items-center gap-1.5 rounded-full border border-zinc-700 bg-zinc-800/80 px-2.5 py-0.5 font-mono text-[11px] text-zinc-400"
    >
      <span className="inline-block h-1.5 w-1.5 rounded-full bg-zinc-500" />
      Idle{watcher.stalled_count > 0 ? ` · ${watcher.stalled_count} stalled` : ''}
    </span>
  );
}

export function ActivityQueueView({ isAdmin = true }: ActivityQueueViewProps) {
  const [items, setItems] = useState<QueueItem[]>([]);
  const [watcher, setWatcher] = useState<QueueWatcherStatus | null>(null);
  const [jobs, setJobs] = useState<BackgroundJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [adhocQuery, setAdhocQuery] = useState('');
  const [modalQuery, setModalQuery] = useState<string | null>(null);
  const [manualImportItem, setManualImportItem] = useState<ManualImportTarget | null>(null);
  const [folderBrowserOpen, setFolderBrowserOpen] = useState(false);
  const [lastImportFolder, setLastImportFolder] = useState<string>(loadLastImportFolder);
  const [showImported, setShowImported] = useState(false);
  const [sortKey, setSortKey] = useState<QueueSortKey>('status');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc');
  const [runningAutoImport, setRunningAutoImport] = useState(false);
  const [feedback, setFeedback] = useState<{
    tone: 'success' | 'info' | 'error';
    message: string;
  } | null>(null);
  const [cancellingId, setCancellingId] = useState<string | null>(null);
  const [directBusyId, setDirectBusyId] = useState<string | null>(null);
  const queueGenRef = useRef(0);

  const loadData = useCallback(async (silent = false) => {
    const startGen = queueGenRef.current;
    if (silent) {
      setRefreshing(true);
    } else {
      setLoading(true);
    }
    try {
      const [qRes, jRes] = await Promise.all([api.listQueue(), api.listJobs()]);
      // Never let a slower HTTP response overwrite a newer live SSE queue snapshot.
      if (queueGenRef.current === startGen) {
        setItems(qRes.items);
        if (qRes.watcher) {
          setWatcher(qRes.watcher);
        }
      }
      setJobs(jRes.jobs);
    } finally {
      if (silent) {
        setRefreshing(false);
      } else {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void loadData(false);
  }, [loadData]);

  useEffect(() => {
    const onQueueUpdate = (ev: Event) => {
      const snap = (ev as CustomEvent<QueueSnapshot>).detail;
      if (!snap || !Array.isArray(snap.items)) return;
      queueGenRef.current += 1;
      setItems(snap.items);
      if (snap.watcher) {
        setWatcher(snap.watcher);
      }
      setLoading(false);
    };
    window.addEventListener('guttarr:queue-update', onQueueUpdate);
    return () => window.removeEventListener('guttarr:queue-update', onQueueUpdate);
  }, []);

  useEffect(() => {
    const onJobUpdate = (ev: Event) => {
      const job = (ev as CustomEvent<BackgroundJob>).detail;
      if (!job) return;
      setJobs((prev) => {
        const idx = prev.findIndex((j) => j.id === job.id);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = job;
          return next;
        }
        return [job, ...prev].slice(0, 25);
      });
      if (job.kind === 'import_completed' && job.status !== 'running') {
        void loadData(true);
      }
    };
    window.addEventListener('guttarr:job-update', onJobUpdate);
    return () => window.removeEventListener('guttarr:job-update', onJobUpdate);
  }, [loadData]);

  const activeAutoImportJob = useMemo(
    () => jobs.find((j) => j.kind === 'import_completed' && j.status === 'running'),
    [jobs],
  );

  const importedCount = useMemo(
    () => items.filter((it) => it.import_state === 'imported').length,
    [items],
  );

  async function handleCancelDirect(item: QueueItem) {
    setDirectBusyId(item.id);
    setFeedback(null);
    try {
      await api.cancelDirectDownload(item.id);
      setFeedback({ tone: 'info', message: `Cancelled direct download: ${item.title}` });
      await loadData(true);
    } catch (err) {
      setFeedback({
        tone: 'error',
        message: err instanceof Error ? err.message : 'Failed to cancel direct download',
      });
    } finally {
      setDirectBusyId(null);
    }
  }

  async function handleRetryDirect(item: QueueItem) {
    setDirectBusyId(item.id);
    setFeedback(null);
    try {
      await api.retryDirectDownload(item.id);
      setFeedback({ tone: 'success', message: `Re-queued direct download: ${item.title}` });
      await loadData(true);
    } catch (err) {
      setFeedback({
        tone: 'error',
        message: err instanceof Error ? err.message : 'Failed to retry direct download',
      });
    } finally {
      setDirectBusyId(null);
    }
  }

  async function handleRemoveDirect(item: QueueItem) {
    if (item.status === 'completed') {
      const warning =
        item.import_state === 'imported'
          ? `Remove "${item.title}" from the queue and delete its temporary downloaded files from disk?`
          : `Remove "${item.title}" from the queue and permanently delete its downloaded files from disk? Any unimported files will be lost.`;
      if (typeof window !== 'undefined' && typeof window.confirm === 'function' && !window.confirm(warning)) {
        return;
      }
    }
    setDirectBusyId(item.id);
    setFeedback(null);
    try {
      await api.removeDirectDownload(item.id, true);
      setFeedback({ tone: 'info', message: `Removed direct download: ${item.title}` });
      await loadData(true);
    } catch (err) {
      setFeedback({
        tone: 'error',
        message: err instanceof Error ? err.message : 'Failed to remove direct download',
      });
    } finally {
      setDirectBusyId(null);
    }
  }

  function handleSort(key: QueueSortKey) {
    if (sortKey === key) {
      setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
      return;
    }
    setSortKey(key);
    setSortDir(key === 'added' || key === 'size' ? 'desc' : 'asc');
  }

  const visibleItems = useMemo(() => {
    const filtered = showImported
      ? items
      : items.filter((it) => it.import_state !== 'imported');

    const addedMs = (it: QueueItem) => {
      if (!it.added_at) return 0;
      const ms = Date.parse(it.added_at);
      return Number.isNaN(ms) ? 0 : ms;
    };

    return [...filtered].sort((a, b) => {
      const dir = sortDir === 'asc' ? 1 : -1;
      switch (sortKey) {
        case 'title':
          return a.title.localeCompare(b.title) * dir;
        case 'size':
          return (a.size_bytes - b.size_bytes) * dir;
        case 'added': {
          const diff = addedMs(a) - addedMs(b);
          if (diff !== 0) return diff * dir;
          return a.title.localeCompare(b.title);
        }
        case 'status':
        default: {
          const pDiff = importStatePriority(a.import_state) - importStatePriority(b.import_state);
          if (pDiff !== 0) return pDiff * dir;
          // Secondary sort: most recently added first
          const tDiff = addedMs(b) - addedMs(a);
          if (tDiff !== 0) return tDiff;
          return a.title.localeCompare(b.title);
        }
      }
    });
  }, [items, showImported, sortKey, sortDir]);

  async function handleRunAutoImport() {
    setRunningAutoImport(true);
    setFeedback(null);
    try {
      const task = await api.runTaskNow('import_completed');
      setFeedback({
        tone: 'success',
        message: `Auto-Import finished: ${task.last_message || task.last_status}`,
      });
      await loadData(true);
    } catch (err) {
      const raw = err instanceof Error ? err.message : 'Auto-Import failed';
      if (raw.toLowerCase().includes('already running')) {
        setFeedback({
          tone: 'info',
          message:
            'An auto-import job is already running in the background (converting/importing completed files). Check "Bulk & Background Jobs" below for live progress.',
        });
      } else {
        setFeedback({ tone: 'error', message: `Auto-Import failed: ${raw}` });
      }
    } finally {
      setRunningAutoImport(false);
    }
  }

  async function handleCancelJob(jobId: string) {
    setCancellingId(jobId);
    try {
      await api.cancelJob(jobId);
    } finally {
      setCancellingId(null);
    }
  }

  function handleAdhocSearch(e: FormEvent) {
    e.preventDefault();
    if (adhocQuery.trim()) {
      setModalQuery(adhocQuery.trim());
    }
  }

  function handleSelectImportFolder(chosenPath: string) {
    setFolderBrowserOpen(false);
    setLastImportFolder(chosenPath);
    try {
      localStorage.setItem(LAST_IMPORT_FOLDER_KEY, chosenPath);
    } catch {
      // Ignore storage errors.
    }
    setManualImportItem({
      title: folderBaseName(chosenPath),
      save_path: chosenPath,
      local_path: chosenPath,
      isFolder: true,
    });
  }

  return (
    <div className="w-full space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Activity &amp; Queue</h1>
          <p className="mt-1 text-xs text-zinc-400">
            Manual release search, download queue with live Guttarr import status &amp; interactive
            manual import, and bulk job history.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {isAdmin && (
            <>
              <button
                type="button"
                onClick={() => setFolderBrowserOpen(true)}
                className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-100 hover:border-amber-500/40 hover:bg-zinc-700"
              >
                📂 Manual Import from Folder
              </button>
              <button
                type="button"
                disabled={runningAutoImport || Boolean(activeAutoImportJob)}
                onClick={() => void handleRunAutoImport()}
                className="cursor-pointer rounded-xl border border-amber-500/40 bg-amber-500/15 px-3.5 py-2 text-xs font-medium text-amber-200 hover:bg-amber-500/25 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {activeAutoImportJob
                  ? `⏳ Importing (${activeAutoImportJob.current}/${activeAutoImportJob.total})…`
                  : runningAutoImport
                    ? 'Importing…'
                    : '⚡ Run Auto-Import'}
              </button>
            </>
          )}
          <button
            type="button"
            disabled={refreshing}
            onClick={() => void loadData(true)}
            className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-60"
          >
            {refreshing ? 'Refreshing…' : 'Refresh'}
          </button>
        </div>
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

      {feedback && (
        <div
          className={`flex items-center justify-between gap-2 rounded-xl border px-4 py-2.5 text-xs ${
            feedback.tone === 'error'
              ? 'border-red-500/35 bg-red-500/10 text-red-200'
              : feedback.tone === 'info'
                ? 'border-amber-500/35 bg-amber-500/10 text-amber-200'
                : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200'
          }`}
        >
          <span>{feedback.message}</span>
          <button
            type="button"
            onClick={() => setFeedback(null)}
            className="cursor-pointer opacity-70 hover:opacity-100"
          >
            ✕
          </button>
        </div>
      )}

      {/* Download Queue */}
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-800 px-4 py-3 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="font-semibold text-white">Download Queue</h2>
            <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[11px] text-zinc-400">
              {visibleItems.length}
              {!showImported && importedCount > 0 ? ` / ${items.length}` : ''}
            </span>
            {renderWatcherBadge(watcher)}
          </div>
          {importedCount > 0 && (
            <label className="flex cursor-pointer items-center gap-2 text-xs text-zinc-400 hover:text-zinc-200">
              <input
                type="checkbox"
                checked={showImported}
                onChange={(e) => setShowImported(e.target.checked)}
                className="h-3.5 w-3.5 cursor-pointer accent-amber-500"
              />
              <span>Show already imported ({importedCount})</span>
            </label>
          )}
        </div>
        {loading ? (
          <p className="p-6 text-center text-xs text-zinc-500">Querying download clients…</p>
        ) : items.length === 0 ? (
          <p className="p-8 text-center text-xs text-zinc-500">
            Download queue is empty (no active downloads in category guttarr).
          </p>
        ) : visibleItems.length === 0 ? (
          <div className="space-y-2 p-8 text-center text-xs text-zinc-400">
            <p>All {importedCount} completed download(s) are already imported into your library.</p>
            <button
              type="button"
              onClick={() => setShowImported(true)}
              className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs text-zinc-200 hover:bg-zinc-700"
            >
              Show {importedCount} imported item(s)
            </button>
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 text-zinc-400">
                <tr>
                  <th className="px-4 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleSort('title')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Title</span>
                      {sortKey === 'title' && (
                        <span className="text-amber-400">{sortDir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">Client</th>
                  <th className="px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleSort('size')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Size</span>
                      {sortKey === 'size' && (
                        <span className="text-amber-400">{sortDir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleSort('added')}
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Added</span>
                      {sortKey === 'added' && (
                        <span className="text-amber-400">{sortDir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  <th className="px-3 py-2.5">Progress</th>
                  <th className="px-3 py-2.5">
                    <button
                      type="button"
                      onClick={() => handleSort('status')}
                      title="Sorted by import priority, then most recently added"
                      className="inline-flex cursor-pointer items-center gap-1 hover:text-zinc-200"
                    >
                      <span>Import Status</span>
                      {sortKey === 'status' && (
                        <span className="text-amber-400">{sortDir === 'asc' ? '↑' : '↓'}</span>
                      )}
                    </button>
                  </th>
                  {isAdmin && <th className="px-4 py-2.5 text-right">Actions</th>}
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {visibleItems.map((it) => {
                  const isCompleted = it.status === 'completed';
                  const isDirect = it.client_type === 'direct' || it.client_id === 'builtin-direct';
                  const isImporting = it.import_state === 'importing';
                  const isDirectBusy = directBusyId === it.id;
                  const needsAction =
                    it.import_state === 'needs_manual_import' ||
                    it.import_state === 'partial' ||
                    it.import_state === 'pending_import';
                  const etaLabel = formatETA(it.eta_seconds);
                  return (
                    <tr
                      key={`${it.client_id}-${it.id}`}
                      className={
                        isImporting
                          ? 'bg-amber-500/[0.05]'
                          : it.import_state === 'imported'
                            ? 'opacity-70'
                            : undefined
                      }
                    >
                      <td className="px-4 py-2.5">
                        <div className="break-words font-mono text-zinc-100">{it.title}</div>
                        {it.status === 'retrying' && it.error_message && (
                          <div className="mt-0.5 text-[11px] text-amber-300/90">
                            {it.error_message}
                            {it.next_retry_at
                              ? ` — retrying automatically at ${new Date(it.next_retry_at).toLocaleTimeString()}`
                              : ' — retrying automatically'}
                          </div>
                        )}
                        {(it.import_detail || (it.file_count ?? 0) > 1) && (
                          <div
                            className={`mt-0.5 flex flex-wrap items-center gap-2 text-[11px] ${
                              isImporting ? 'text-amber-300/90' : 'text-zinc-400'
                            }`}
                          >
                            {it.import_detail && <span>{it.import_detail}</span>}
                            {(it.file_count ?? 0) > 1 && (
                              <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] text-zinc-300">
                                {it.file_count} files
                              </span>
                            )}
                          </div>
                        )}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-zinc-400">
                        {isDirect ? (
                          <span className="inline-flex items-center rounded-full border border-teal-500/35 bg-teal-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-teal-300">
                            Direct
                          </span>
                        ) : it.client_type === 'amule' ? (
                          <span className="inline-flex items-center rounded-full border border-violet-500/35 bg-violet-500/15 px-2 py-0.5 text-[10.5px] font-semibold text-violet-300">
                            {it.client_name}
                          </span>
                        ) : (
                          it.client_name
                        )}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-zinc-400">
                        {it.size_bytes > 0 ? formatBytes(it.size_bytes) : '—'}
                      </td>
                      <td
                        className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px] text-zinc-400"
                        title={it.added_at ? new Date(it.added_at).toLocaleString() : undefined}
                      >
                        {formatAddedAt(it.added_at)}
                      </td>
                      <td className="w-36 px-3 py-2.5">
                        {isImporting ? (
                          <>
                            <div className="relative h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                              <div className="guttarr-indeterminate absolute inset-y-0 w-2/5 rounded-full bg-amber-400" />
                            </div>
                            <div className="mt-0.5 font-mono text-[10px] text-amber-300">
                              100% · Converting / Importing
                            </div>
                          </>
                        ) : (
                          <>
                            <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                              <div
                                className={`h-full transition-all duration-300 ${
                                  it.progress_pct >= 100
                                    ? 'bg-emerald-400'
                                    : it.import_state === 'stalled'
                                      ? 'bg-zinc-500'
                                      : 'bg-amber-500'
                                }`}
                                style={{ width: `${Math.min(100, Math.round(it.progress_pct))}%` }}
                              />
                            </div>
                            <div className="mt-0.5 font-mono text-[10px] text-zinc-400">
                              {Math.round(it.progress_pct)}%
                              {it.speed_bytes > 0 ? ` · ${formatBytes(it.speed_bytes)}/s` : ''}
                              {etaLabel ? ` · ${etaLabel}` : ''}
                            </div>
                          </>
                        )}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5">{renderImportBadge(it)}</td>
                      {isAdmin && (
                        <td className="whitespace-nowrap px-4 py-2.5 text-right">
                          {isImporting ? (
                            <button
                              type="button"
                              disabled
                              title="Import already in progress — wait for conversion/import to finish"
                              className="cursor-not-allowed rounded-lg border border-amber-500/30 bg-amber-500/10 px-2.5 py-1 text-[11px] font-medium text-amber-300/70 opacity-75"
                            >
                              ⏳ Importing…
                            </button>
                          ) : isCompleted ? (
                            <div className="inline-flex items-center gap-1.5">
                              <button
                                type="button"
                                onClick={() => setManualImportItem(it)}
                                className={`cursor-pointer rounded-lg px-2.5 py-1 text-[11px] font-medium ${
                                  needsAction
                                    ? 'border border-amber-500/40 bg-amber-500/15 text-amber-200 hover:bg-amber-500/25'
                                    : 'border border-zinc-700 bg-zinc-800 text-zinc-300 hover:bg-zinc-700'
                                }`}
                              >
                                📥 Manual Import
                              </button>
                              {isDirect && (
                                <button
                                  type="button"
                                  disabled={isDirectBusy}
                                  title="Remove from queue and delete downloaded files from disk"
                                  onClick={() => void handleRemoveDirect(it)}
                                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-900 px-2 py-1 text-[11px] text-zinc-300 hover:bg-zinc-800 disabled:opacity-50"
                                >
                                  Remove
                                </button>
                              )}
                            </div>
                          ) : isDirect && it.status === 'retrying' ? (
                            <div className="inline-flex items-center gap-1.5">
                              <button
                                type="button"
                                disabled={isDirectBusy}
                                onClick={() => void handleRetryDirect(it)}
                                className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-2.5 py-1 text-[11px] font-medium text-amber-200 hover:bg-amber-500/25 disabled:opacity-50"
                              >
                                Retry Now
                              </button>
                              <button
                                type="button"
                                disabled={isDirectBusy}
                                onClick={() => void handleCancelDirect(it)}
                                className="cursor-pointer rounded-lg border border-red-500/40 bg-red-500/15 px-2.5 py-1 text-[11px] font-medium text-red-200 hover:bg-red-500/25 disabled:opacity-50"
                              >
                                Cancel
                              </button>
                            </div>
                          ) : isDirect && it.status === 'error' ? (
                            <div className="inline-flex items-center gap-1.5">
                              <button
                                type="button"
                                disabled={isDirectBusy}
                                onClick={() => void handleRetryDirect(it)}
                                className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-2.5 py-1 text-[11px] font-medium text-amber-200 hover:bg-amber-500/25 disabled:opacity-50"
                              >
                                Retry
                              </button>
                              <button
                                type="button"
                                disabled={isDirectBusy}
                                onClick={() => void handleRemoveDirect(it)}
                                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-900 px-2 py-1 text-[11px] text-zinc-300 hover:bg-zinc-800 disabled:opacity-50"
                              >
                                Remove
                              </button>
                            </div>
                          ) : isDirect && (it.status === 'downloading' || it.status === 'queued') ? (
                            <button
                              type="button"
                              disabled={isDirectBusy}
                              onClick={() => void handleCancelDirect(it)}
                              className="cursor-pointer rounded-lg border border-red-500/40 bg-red-500/15 px-2.5 py-1 text-[11px] font-medium text-red-200 hover:bg-red-500/25 disabled:opacity-50"
                            >
                              Cancel
                            </button>
                          ) : it.import_state === 'stalled' ? (
                            <span className="text-[11px] text-zinc-500">Stalled</span>
                          ) : (
                            <span className="text-[11px] text-zinc-500">Waiting…</span>
                          )}
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Bulk & Background Jobs */}
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
        <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 text-xs">
          <h2 className="font-semibold text-white">Bulk &amp; Background Jobs</h2>
          <span className="font-mono text-zinc-500">{jobs.length}</span>
        </div>
        {jobs.length === 0 ? (
          <p className="p-6 text-center text-xs text-zinc-500">
            No background or bulk jobs recorded in this session yet.
          </p>
        ) : (
          <div className="divide-y divide-zinc-800">
            {jobs.map((job) => {
              const pct =
                job.total > 0 ? Math.min(100, Math.round((job.current / job.total) * 100)) : 0;
              return (
                <div key={job.id} className="space-y-2 p-4 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <span
                        className={`rounded-full px-2 py-0.5 font-mono text-[10px] uppercase ${
                          job.status === 'completed'
                            ? 'bg-emerald-500/15 text-emerald-300'
                            : job.status === 'running'
                              ? 'bg-amber-500/15 text-amber-300'
                              : job.status === 'failed'
                                ? 'bg-red-500/15 text-red-300'
                                : 'bg-zinc-800 text-zinc-400'
                        }`}
                      >
                        {job.status}
                      </span>
                      <span className="font-semibold text-white">{job.label}</span>
                    </div>
                    <div className="flex items-center gap-2 font-mono text-[11px] text-zinc-400">
                      <span>
                        {job.current}/{job.total} ({pct}%)
                      </span>
                      {job.status === 'running' && job.cancellable && (
                        <button
                          type="button"
                          disabled={cancellingId === job.id}
                          onClick={() => void handleCancelJob(job.id)}
                          className="cursor-pointer rounded-md border border-red-500/40 bg-red-500/10 px-2 py-0.5 text-[11px] font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50"
                        >
                          Cancel
                        </button>
                      )}
                    </div>
                  </div>
                  {job.status === 'running' && (
                    <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
                      <div className="h-full bg-amber-500 transition-all" style={{ width: `${pct}%` }} />
                    </div>
                  )}
                  <div className="flex flex-wrap items-center justify-between gap-2 text-zinc-400">
                    <span className="font-mono text-[11px]">{job.message}</span>
                    <span className="font-mono text-[11px]">
                      {job.processed} processed · {job.skipped} skipped · {job.error_count} errors
                    </span>
                  </div>
                  {job.errors && job.errors.length > 0 && (
                    <ul className="space-y-0.5 rounded-lg border border-red-500/25 bg-red-500/5 p-2.5 font-mono text-[11px] text-red-300">
                      {job.errors.map((err, i) => (
                        <li key={i}>{err}</li>
                      ))}
                    </ul>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>

      {modalQuery && (
        <ReleaseSearchModal
          initialQuery={modalQuery}
          onClose={() => setModalQuery(null)}
          onGrabbed={() => void loadData()}
        />
      )}

      {folderBrowserOpen && (
        <FolderBrowserModal
          initialPath={lastImportFolder}
          title="Select Folder to Import"
          confirmLabel="Inspect Folder"
          onSelect={handleSelectImportFolder}
          onClose={() => setFolderBrowserOpen(false)}
        />
      )}

      {manualImportItem && (
        <ManualImportModal
          item={manualImportItem}
          onClose={() => setManualImportItem(null)}
          onChangeFolder={
            manualImportItem.isFolder
              ? () => {
                  setManualImportItem(null);
                  setFolderBrowserOpen(true);
                }
              : undefined
          }
          onImported={(msg) => {
            setFeedback({ tone: 'success', message: msg });
            void loadData(true);
          }}
        />
      )}
    </div>
  );
}
