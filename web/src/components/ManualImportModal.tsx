import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  api,
  formatBytes,
  type DownloadClientInfo,
  type ImportFileCandidate,
  type Issue,
  type Series,
} from '../lib/api';

export interface ManualImportTarget {
  id?: string;
  title: string;
  client_id?: string;
  save_path?: string;
  local_path?: string;
  isFolder?: boolean;
}

interface ManualImportModalProps {
  item: ManualImportTarget;
  onClose: () => void;
  onChangeFolder?: () => void;
  onImported: (summary: string) => void;
}

interface DraftRow {
  candidate: ImportFileCandidate;
  selected: boolean;
  seriesId: string;
  issueId: string;
}

function quickMatchIssueInSeries(fileName: string, issues: Issue[]): Issue | undefined {
  const lower = fileName.toLowerCase();
  // Try explicit number patterns like T03, T3, #3, Tome 3, Vol 3
  const numMatch = lower.match(/(?:^|[\s._\-#(])(?:tome|t|vol|v|#)?[\s._]*0*(\d{1,3}(?:\.\d{1,2})?)(?:[\s._\-)]|\.|$)/i);
  if (numMatch?.[1]) {
    const want = numMatch[1].replace(/^0+/, '') || '0';
    const byNum = issues.find((i) => (i.number.trim().replace(/^#?0+/, '') || '0').toLowerCase() === want);
    if (byNum) return byNum;
  }
  // Fallback: non-generic album title substring
  return issues.find((i) => i.title.trim().length >= 4 && lower.includes(i.title.trim().toLowerCase()));
}

export function ManualImportModal({
  item,
  onClose,
  onChangeFolder,
  onImported,
}: ManualImportModalProps) {
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [localPath, setLocalPath] = useState(item.local_path || item.save_path || '');
  const [seriesList, setSeriesList] = useState<Series[]>([]);
  const [issuesBySeries, setIssuesBySeries] = useState<Record<string, Issue[]>>({});
  const [loadingSeriesIds, setLoadingSeriesIds] = useState<Record<string, boolean>>({});
  const [rows, setRows] = useState<DraftRow[]>([]);
  const [applyAllSeriesId, setApplyAllSeriesId] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [refreshingCandidates, setRefreshingCandidates] = useState(false);
  const refreshGenRef = useRef(0);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  const [downloadClient, setDownloadClient] = useState<DownloadClientInfo | null>(null);
  const [directRemoveCompleted, setDirectRemoveCompleted] = useState<boolean>(false);
  const [clientLookupState, setClientLookupState] = useState<'idle' | 'loading' | 'ready' | 'error'>('idle');
  const [clientLookupError, setClientLookupError] = useState<string | null>(null);
  const [clientLookupAttempt, setClientLookupAttempt] = useState(0);
  const [applyPostImport, setApplyPostImport] = useState(true);
  const [postImportTouched, setPostImportTouched] = useState(false);

  useEffect(() => {
    setPostImportTouched(false);
    if (item.isFolder || !item.client_id || !item.id) {
      setDownloadClient(null);
      setDirectRemoveCompleted(false);
      setClientLookupState('idle');
      setClientLookupError(null);
      return;
    }
    let cancelled = false;
    setClientLookupState('loading');
    setClientLookupError(null);
    if (item.client_id === 'builtin-direct') {
      api
        .getGetComicsConfig()
        .then((cfg) => {
          if (cancelled) return;
          setDownloadClient(null);
          setDirectRemoveCompleted(Boolean(cfg?.remove_completed));
          setClientLookupState('ready');
        })
        .catch((err) => {
          if (cancelled) return;
          setDownloadClient(null);
          setDirectRemoveCompleted(false);
          setClientLookupState('error');
          setClientLookupError(
            err instanceof Error ? err.message : 'Failed to load direct download settings',
          );
        });
      return () => {
        cancelled = true;
      };
    }
    api
      .listDownloadClients()
      .then((res) => {
        if (cancelled) return;
        const list = Array.isArray(res?.clients) ? res.clients : [];
        const found = list.find((c) => c.id === item.client_id) || null;
        setDownloadClient(found);
        setDirectRemoveCompleted(false);
        setClientLookupState('ready');
      })
      .catch((err) => {
        if (cancelled) return;
        setDownloadClient(null);
        setDirectRemoveCompleted(false);
        setClientLookupState('error');
        setClientLookupError(
          err instanceof Error ? err.message : 'Failed to load download client settings',
        );
      });
    return () => {
      cancelled = true;
    };
  }, [item.client_id, item.id, item.isFolder, clientLookupAttempt]);

  const importingCount = useMemo(
    () => rows.filter((r) => Boolean(r.candidate.importing)).length,
    [rows],
  );

  const unselectedRemainingCount = useMemo(() => {
    return rows.filter(
      (r) =>
        !r.selected &&
        !r.candidate.alt_format_skipped &&
        !r.candidate.already_on_disk &&
        !r.candidate.already_imported,
    ).length;
  }, [rows]);

  // Default post-import checkbox to checked when all remaining eligible files are selected,
  // and unchecked (with warning) when unselected/unmatched files remain unless the user toggled it.
  useEffect(() => {
    if (postImportTouched) return;
    setApplyPostImport(unselectedRemainingCount === 0);
  }, [postImportTouched, unselectedRemainingCount]);

  const postImportConfig = useMemo(() => {
    if (item.isFolder || !item.client_id || !item.id) return null;
    if (item.client_id === 'builtin-direct') {
      if (!directRemoveCompleted) return null;
      return {
        label: 'Remove direct download from queue & delete temporary folder after import',
        hint: 'Safe: library copy is already hardlinked / converted',
      };
    }
    if (!downloadClient) return null;
    if (downloadClient.client_type === 'qbittorrent' && downloadClient.post_import_category) {
      return {
        label: `Move torrent to category "${downloadClient.post_import_category}" after import`,
        hint: `Keeps seeding in ${downloadClient.name}, hides from Guttarr queue`,
      };
    }
    if (downloadClient.client_type === 'amule') {
      if (downloadClient.post_import_action === 'keep') {
        return null;
      }
      if (downloadClient.post_import_action === 'delete') {
        return {
          label: `Remove & delete completed file from ${downloadClient.name} Incoming after import`,
          hint: 'Safe: library copy is already hardlinked / converted',
        };
      }
      return {
        label: `Clear completed transfer from ${downloadClient.name} queue after import`,
        hint: 'Keeps file shared in Incoming (hardlink-safe), hides from Guttarr queue',
      };
    }
    if (downloadClient.client_type !== 'qbittorrent' && downloadClient.remove_completed) {
      return {
        label: `Remove NZB from ${downloadClient.name} history & delete download folder after import`,
        hint: 'Safe: library copy is already hardlinked / converted',
      };
    }
    return null;
  }, [directRemoveCompleted, downloadClient, item.client_id, item.id, item.isFolder]);

  // Lock background page scroll & allow Escape to close.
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

  const ensureSeriesIssues = useCallback(
    async (sid: string): Promise<Issue[]> => {
      if (!sid) return [];
      if (issuesBySeries[sid]) return issuesBySeries[sid];
      setLoadingSeriesIds((prev) => ({ ...prev, [sid]: true }));
      try {
        const detail = await api.getSeries(sid);
        setIssuesBySeries((prev) => ({ ...prev, [sid]: detail.issues }));
        return detail.issues;
      } finally {
        setLoadingSeriesIds((prev) => {
          const next = { ...prev };
          delete next[sid];
          return next;
        });
      }
    },
    [issuesBySeries],
  );

  useEffect(() => {
    let cancelled = false;
    async function init() {
      setLoading(true);
      setError(null);
      try {
        const [insp, serRes] = await Promise.all([
          api.inspectDownload({
            client_id: item.client_id || undefined,
            title: item.title,
            save_path: item.save_path || item.local_path || '',
          }),
          api.listSeries(),
        ]);
        if (cancelled) return;

        setLocalPath(insp.local_path || item.local_path || item.save_path || '');
        const sortedSeries = [...serRes.series].sort((a, b) => a.title.localeCompare(b.title));
        setSeriesList(sortedSeries);

        const initialRows: DraftRow[] = insp.files.map((c) => ({
          candidate: c,
          selected: c.importing ? false : c.default_selected,
          seriesId: c.series_id ?? '',
          issueId: c.issue_id ?? '',
        }));
        setRows(initialRows);

        // Pre-fetch issues for any auto-matched series.
        const uniqueSeriesIds = Array.from(
          new Set(initialRows.map((r) => r.seriesId).filter(Boolean)),
        );
        if (uniqueSeriesIds.length > 0) {
          const details = await Promise.all(
            uniqueSeriesIds.map((sid) => api.getSeries(sid).catch(() => null)),
          );
          if (cancelled) return;
          const map: Record<string, Issue[]> = {};
          for (const d of details) {
            if (d) map[d.id] = d.issues;
          }
          setIssuesBySeries(map);
          if (uniqueSeriesIds.length === 1) {
            setApplyAllSeriesId(uniqueSeriesIds[0]);
          }
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Failed to inspect download');
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    void init();
    return () => {
      cancelled = true;
    };
  }, [item.client_id, item.local_path, item.save_path, item.title]);

  const refreshCandidates = useCallback(async () => {
    const gen = ++refreshGenRef.current;
    setRefreshingCandidates(true);
    try {
      const insp = await api.inspectDownload({
        client_id: item.client_id || undefined,
        title: item.title,
        save_path: item.save_path || item.local_path || '',
      });
      if (!mountedRef.current || gen !== refreshGenRef.current) return;
      const byPath = new Map(insp.files.map((c) => [c.path, c]));
      setRows((prev) =>
        prev.map((r) => {
          const fresh = byPath.get(r.candidate.path);
          if (!fresh) return r;
          const wasImporting = Boolean(r.candidate.importing);
          const nowImporting = Boolean(fresh.importing);
          if (nowImporting) {
            return { ...r, candidate: fresh, selected: false };
          }
          if (wasImporting && !nowImporting) {
            const canSelect =
              !fresh.already_on_disk &&
              !fresh.already_imported &&
              !fresh.alt_format_skipped;
            return {
              ...r,
              candidate: fresh,
              selected: canSelect ? fresh.default_selected : false,
            };
          }
          // Preserve user edits on unrelated rows while refreshing candidate metadata.
          return { ...r, candidate: fresh };
        }),
      );
    } catch {
      // Non-fatal: keep existing rows intact if refresh fails transiently.
    } finally {
      if (mountedRef.current && gen === refreshGenRef.current) {
        setRefreshingCandidates(false);
      }
    }
  }, [item.client_id, item.local_path, item.save_path, item.title]);

  useEffect(() => {
    if (importingCount === 0) return;
    const onImportEvent = () => {
      void refreshCandidates();
    };
    window.addEventListener('guttarr:queue-update', onImportEvent);
    window.addEventListener('guttarr:job-update', onImportEvent);
    return () => {
      window.removeEventListener('guttarr:queue-update', onImportEvent);
      window.removeEventListener('guttarr:job-update', onImportEvent);
    };
  }, [importingCount, refreshCandidates]);

  const isRowAlreadyOnDisk = useCallback(
    (row: DraftRow): boolean => {
      if (!row.seriesId || !row.issueId) return false;
      if (
        row.seriesId === row.candidate.series_id &&
        row.issueId === row.candidate.issue_id &&
        row.candidate.already_on_disk
      ) {
        return true;
      }
      const issues = issuesBySeries[row.seriesId];
      if (issues) {
        const iss = issues.find((i) => i.id === row.issueId);
        if (iss) return Boolean(iss.file);
      }
      if (row.seriesId === row.candidate.series_id && row.issueId === row.candidate.issue_id) {
        return row.candidate.already_on_disk;
      }
      return false;
    },
    [issuesBySeries],
  );

  const stats = useMemo(() => {
    const targetCounts: Record<string, number> = {};
    for (const r of rows) {
      if (r.selected && !r.candidate.importing && r.seriesId && r.issueId) {
        const k = `${r.seriesId}|${r.issueId}`;
        targetCounts[k] = (targetCounts[k] || 0) + 1;
      }
    }
    let readyCount = 0;
    let replaceCount = 0;
    let blockingIssues = 0;
    for (const r of rows) {
      if (!r.selected || r.candidate.importing) continue;
      if (!r.seriesId || !r.issueId) {
        blockingIssues++;
        continue;
      }
      if (targetCounts[`${r.seriesId}|${r.issueId}`] > 1) {
        blockingIssues++;
        continue;
      }
      readyCount++;
      if (isRowAlreadyOnDisk(r)) {
        replaceCount++;
      }
    }
    return { targetCounts, readyCount, replaceCount, blockingIssues };
  }, [rows, isRowAlreadyOnDisk]);

  async function handleRowSeriesChange(idx: number, seriesId: string) {
    setRows((prev) =>
      prev.map((r, i) => (i === idx ? { ...r, seriesId, issueId: '' } : r)),
    );
    if (seriesId) {
      const issues = await ensureSeriesIssues(seriesId);
      setRows((prev) =>
        prev.map((r, i) => {
          if (i !== idx || r.seriesId !== seriesId || r.candidate.importing) return r;
          const match = quickMatchIssueInSeries(r.candidate.relative_name, issues);
          if (!match) return r;
          return {
            ...r,
            issueId: match.id,
            selected: !match.file && !r.candidate.alt_format_skipped,
          };
        }),
      );
    }
  }

  function handleRowIssueChange(idx: number, issueId: string) {
    setRows((prev) =>
      prev.map((r, i) => {
        if (i !== idx) return r;
        const issues = issuesBySeries[r.seriesId] ?? [];
        const iss = issues.find((x) => x.id === issueId);
        return {
          ...r,
          issueId,
          selected: issueId ? (iss ? !iss.file : true) : r.selected,
        };
      }),
    );
  }

  function handleToggleSelected(idx: number, selected: boolean) {
    setRows((prev) => prev.map((r, i) => (i === idx ? { ...r, selected } : r)));
  }

  async function handleApplySeriesToAll() {
    if (!applyAllSeriesId) return;
    const issues = await ensureSeriesIssues(applyAllSeriesId);
    setRows((prev) =>
      prev.map((r) => {
        if (r.candidate.importing) {
          return r;
        }
        const keepIssue = issues.some((x) => x.id === r.issueId);
        if (keepIssue) {
          return { ...r, seriesId: applyAllSeriesId };
        }
        const match = quickMatchIssueInSeries(r.candidate.relative_name, issues);
        return {
          ...r,
          seriesId: applyAllSeriesId,
          issueId: match ? match.id : '',
          selected: match ? !match.file && !r.candidate.alt_format_skipped : r.selected,
        };
      }),
    );
  }

  async function handleSubmit() {
    const selectedRows = rows.filter(
      (r) => r.selected && !r.candidate.importing && r.seriesId && r.issueId,
    );
    if (selectedRows.length === 0) return;

    setSubmitting(true);
    setError(null);
    try {
      const shouldApplyPostImport = Boolean(postImportConfig && applyPostImport);
      const isDirectQueueItem = Boolean(!item.isFolder && item.client_id === 'builtin-direct' && item.id);
      const includeQueueIdentity = Boolean(
        !item.isFolder && item.client_id && item.id && (shouldApplyPostImport || isDirectQueueItem),
      );
      const res = await api.executeManualImport({
        release_title: item.title,
        ...(includeQueueIdentity
          ? {
              client_id: item.client_id,
              download_id: item.id,
              ...(shouldApplyPostImport ? { apply_post_import: true } : {}),
            }
          : {}),
        items: selectedRows.map((r) => ({
          path: r.candidate.path,
          series_id: r.seriesId,
          issue_id: r.issueId,
          replace_existing: isRowAlreadyOnDisk(r),
        })),
      });
      if (res.errors && res.errors.length > 0) {
        setError(
          `Imported ${res.imported} file(s), ${res.errors.length} error(s): ${res.errors.join(' · ')}`,
        );
        if (res.imported > 0) {
          onImported(`Imported ${res.imported} file(s) from ${item.title} (with warnings).`);
        }
        return;
      }
      const postSuffix = res.post_import_action ? ` · ${res.post_import_action}` : '';
      onImported(
        `Imported ${res.imported} file(s) from ${item.title} (hardlinked, enriched, and ComicInfo.xml synced)${postSuffix}.`,
      );
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Manual import failed');
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 overscroll-contain"
      role="dialog"
      aria-modal="true"
      aria-label="Manual Import"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="flex max-h-[90vh] w-full max-w-5xl flex-col overflow-hidden rounded-2xl border border-zinc-700 bg-zinc-900 shadow-2xl">
        {/* Header */}
        <div className="flex items-start justify-between gap-3 border-b border-zinc-800 px-5 py-4">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="truncate text-base font-bold text-white">
                Manual Import — {item.title}
              </h2>
              <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-amber-300">
                {item.isFolder ? 'Local Folder' : 'Interactive Import'}
              </span>
            </div>
            {localPath && (
              <p className="mt-1 truncate font-mono text-[11px] text-zinc-400" title={localPath}>
                {localPath}
              </p>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {onChangeFolder && (
              <button
                type="button"
                disabled={submitting}
                onClick={onChangeFolder}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs text-zinc-200 hover:bg-zinc-700 disabled:cursor-not-allowed disabled:opacity-50"
              >
                📂 Change Folder
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs text-zinc-300 hover:bg-zinc-700"
            >
              Close ✕
            </button>
          </div>
        </div>

        {/* Apply series to all toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-800 bg-zinc-950/60 px-5 py-2.5 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <label htmlFor="mi-apply-all" className="text-zinc-400">
              Apply series to all rows:
            </label>
            <select
              id="mi-apply-all"
              value={applyAllSeriesId}
              onChange={(e) => setApplyAllSeriesId(e.target.value)}
              className="rounded-lg border border-zinc-700 bg-zinc-900 px-2.5 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none"
            >
              <option value="">— Select series —</option>
              {seriesList.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.title}
                </option>
              ))}
            </select>
            <button
              type="button"
              disabled={!applyAllSeriesId}
              onClick={() => void handleApplySeriesToAll()}
              className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-3 py-1.5 text-xs font-medium text-amber-200 hover:bg-amber-500/25 disabled:cursor-not-allowed disabled:opacity-40"
            >
              Apply to All
            </button>
          </div>
          <span className="text-[11px] text-zinc-500">
            Hardlinks + auto-convert + auto-enrich + ComicInfo.xml applied automatically
          </span>
        </div>

        {importingCount > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-amber-500/30 bg-amber-500/10 px-5 py-2.5 text-xs text-amber-200">
            <div className="flex items-center gap-2">
              <span className="inline-block h-2 w-2 shrink-0 animate-pulse rounded-full bg-amber-400" />
              <span>
                {importingCount} file(s) in this location are currently being imported by another
                operation and cannot be selected until finished.
              </span>
            </div>
            <button
              type="button"
              disabled={refreshingCandidates}
              onClick={() => void refreshCandidates()}
              className="cursor-pointer rounded-lg border border-amber-400/40 bg-amber-500/20 px-2.5 py-1 text-[11px] font-semibold text-amber-100 hover:bg-amber-500/30 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {refreshingCandidates ? 'Refreshing…' : '↻ Refresh status'}
            </button>
          </div>
        )}

        {error && (
          <div className="border-b border-red-500/30 bg-red-500/10 px-5 py-2.5 text-xs text-red-200">
            {error}
          </div>
        )}

        {/* Body */}
        <div className="flex-1 overflow-auto overscroll-contain">
          {loading ? (
            <p className="p-8 text-center text-xs text-zinc-400">
              Inspecting comic archives in download folder…
            </p>
          ) : rows.length === 0 ? (
            <div className="p-8 text-center text-xs text-zinc-400">
              <p className="font-medium text-zinc-200">
                No comic archives (.cbz, .cbr, .pdf) found at this path.
              </p>
              <p className="mt-1 text-zinc-500">
                Verify your Remote Path Mappings in Automation &amp; Tasks if qBittorrent uses a
                different mount point.
              </p>
            </div>
          ) : (
            <table className="w-full text-left text-xs">
              <thead className="sticky top-0 z-10 border-b border-zinc-800 bg-zinc-900 text-zinc-400">
                <tr>
                  <th className="w-10 px-4 py-2.5">Sel</th>
                  <th className="px-3 py-2.5">File</th>
                  <th className="min-w-[200px] px-3 py-2.5">Series (Override)</th>
                  <th className="min-w-[220px] px-3 py-2.5">Issue / Volume (Override)</th>
                  <th className="px-4 py-2.5">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800">
                {rows.map((row, idx) => {
                  const issues = issuesBySeries[row.seriesId] ?? [];
                  const isLoadingIssues = Boolean(loadingSeriesIds[row.seriesId]);
                  const onDisk = isRowAlreadyOnDisk(row);
                  const dupKey = `${row.seriesId}|${row.issueId}`;
                  const isDup =
                    row.selected &&
                    Boolean(row.seriesId && row.issueId) &&
                    (stats.targetCounts[dupKey] ?? 0) > 1;

                  const isRowImporting = Boolean(row.candidate.importing);
                  let statusEl: React.ReactNode;
                  if (isRowImporting) {
                    statusEl = (
                      <span className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-300">
                        <span className="inline-block h-1.5 w-1.5 animate-pulse rounded-full bg-amber-400" />
                        Importing…
                      </span>
                    );
                  } else if (!row.selected) {
                    if (row.candidate.alt_format_skipped) {
                      statusEl = (
                        <span className="inline-flex rounded-full bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-400">
                          {row.candidate.note || 'Alt format skipped'}
                        </span>
                      );
                    } else if (onDisk) {
                      statusEl = (
                        <span className="inline-flex rounded-full bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-400">
                          Already on disk (skip)
                        </span>
                      );
                    } else {
                      statusEl = (
                        <span className="inline-flex rounded-full bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-400">
                          Skipped
                        </span>
                      );
                    }
                  } else if (!row.seriesId || !row.issueId) {
                    statusEl = (
                      <span className="inline-flex rounded-full border border-orange-500/35 bg-orange-500/15 px-2 py-0.5 text-[11px] font-medium text-orange-300">
                        Select series &amp; issue
                      </span>
                    );
                  } else if (isDup) {
                    statusEl = (
                      <span className="inline-flex rounded-full border border-red-500/35 bg-red-500/15 px-2 py-0.5 text-[11px] font-medium text-red-300">
                        Duplicate target
                      </span>
                    );
                  } else if (onDisk) {
                    statusEl = (
                      <span className="inline-flex rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 text-[11px] font-medium text-amber-300">
                        Replace existing
                      </span>
                    );
                  } else {
                    statusEl = (
                      <span className="inline-flex rounded-full border border-emerald-500/35 bg-emerald-500/15 px-2 py-0.5 text-[11px] font-medium text-emerald-300">
                        ✓ Ready to import
                      </span>
                    );
                  }

                  return (
                    <tr
                      key={row.candidate.path}
                      className={
                        isRowImporting
                          ? 'bg-amber-500/[0.04] opacity-75'
                          : !row.selected
                            ? 'opacity-60'
                            : undefined
                      }
                    >
                      <td className="px-4 py-2.5">
                        <input
                          type="checkbox"
                          aria-label={`Select ${row.candidate.relative_name}`}
                          checked={row.selected}
                          disabled={isRowImporting}
                          onChange={(e) => handleToggleSelected(idx, e.target.checked)}
                          className="h-4 w-4 cursor-pointer accent-amber-500 disabled:cursor-not-allowed disabled:opacity-40"
                        />
                      </td>
                      <td className="px-3 py-2.5">
                        <div className="break-words font-mono text-zinc-100">
                          {row.candidate.relative_name}
                        </div>
                        <div className="mt-0.5 font-mono text-[10px] text-zinc-500">
                          {row.candidate.format.toUpperCase()} ·{' '}
                          {formatBytes(row.candidate.size_bytes)}
                        </div>
                      </td>
                      <td className="px-3 py-2.5">
                        <select
                          aria-label={`Series for ${row.candidate.relative_name}`}
                          value={row.seriesId}
                          disabled={isRowImporting}
                          onChange={(e) => void handleRowSeriesChange(idx, e.target.value)}
                          className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none disabled:opacity-40"
                        >
                          <option value="">— Choose series —</option>
                          {seriesList.map((s) => (
                            <option key={s.id} value={s.id}>
                              {s.title}
                            </option>
                          ))}
                        </select>
                      </td>
                      <td className="px-3 py-2.5">
                        <select
                          aria-label={`Issue for ${row.candidate.relative_name}`}
                          value={row.issueId}
                          disabled={isRowImporting || !row.seriesId || isLoadingIssues}
                          onChange={(e) => handleRowIssueChange(idx, e.target.value)}
                          className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1.5 text-xs text-zinc-200 focus:border-amber-500 focus:outline-none disabled:opacity-40"
                        >
                          <option value="">
                            {isLoadingIssues ? 'Loading issues…' : '— Choose issue —'}
                          </option>
                          {issues.map((iss) => (
                            <option key={iss.id} value={iss.id}>
                              #{iss.number} — {iss.title}
                              {iss.file ? ' [on disk]' : ''}
                            </option>
                          ))}
                        </select>
                      </td>
                      <td className="whitespace-nowrap px-4 py-2.5">{statusEl}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </div>

        {/* Footer */}
        <div className="space-y-3 border-t border-zinc-800 bg-zinc-950/70 px-5 py-3.5 text-xs">
          {clientLookupState === 'error' && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-orange-500/35 bg-orange-500/10 px-3 py-2 text-orange-200">
              <span>
                Could not load download client post-import settings ({clientLookupError}). Post-import action will be skipped unless retried.
              </span>
              <button
                type="button"
                onClick={() => setClientLookupAttempt((n) => n + 1)}
                className="cursor-pointer rounded-lg border border-orange-400/40 bg-orange-500/20 px-2.5 py-1 text-[11px] font-semibold text-orange-100 hover:bg-orange-500/30"
              >
                Retry
              </button>
            </div>
          )}
          {postImportConfig && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-2">
              <label className="flex cursor-pointer items-center gap-2 font-medium text-amber-100">
                <input
                  type="checkbox"
                  checked={applyPostImport}
                  onChange={(e) => {
                    setPostImportTouched(true);
                    setApplyPostImport(e.target.checked);
                  }}
                  className="h-4 w-4 accent-amber-500"
                />
                <span>{postImportConfig.label}</span>
              </label>
              <span className="text-[11px] text-zinc-400">
                {unselectedRemainingCount > 0
                  ? `${unselectedRemainingCount} unselected file(s) remain in this download — check only if you want to clean up now`
                  : postImportConfig.hint}
              </span>
            </div>
          )}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="text-zinc-300">
              <strong className="text-white">{stats.readyCount}</strong> file(s) ready to import
              {stats.replaceCount > 0 && (
                <span className="text-amber-300">
                  {' '}
                  · {stats.replaceCount} will replace existing file
                </span>
              )}
              {stats.blockingIssues > 0 && (
                <span className="text-orange-300">
                  {' '}
                  · {stats.blockingIssues} selected row(s) need attention
                </span>
              )}
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={onClose}
                className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={
                  submitting ||
                  clientLookupState === 'loading' ||
                  stats.readyCount === 0 ||
                  stats.blockingIssues > 0
                }
                onClick={() => void handleSubmit()}
                className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:cursor-not-allowed disabled:opacity-40"
              >
                {submitting
                  ? 'Importing…'
                  : clientLookupState === 'loading'
                    ? 'Loading client…'
                    : `Import ${stats.readyCount} selected file(s)`}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
