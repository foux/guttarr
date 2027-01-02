import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { LANGUAGE_ISO_OPTIONS } from '../lib/languages';
import {
  api,
  formatBytes,
  resolveCoverURL,
  type BackgroundJob,
  type BookFile,
  type BulkAction,
  type Issue,
  type MonitorPolicy,
  type RenamePreviewItem,
  type SeriesDetail,
} from '../lib/api';
import {
  describeMonitoringPolicy,
  formatMonitoringPolicy,
  policyBadgeClass,
  shouldMonitorIssuePreview,
} from '../lib/monitoring';
import {
  DEFAULT_SERIES_FOLDER_TEMPLATE,
  formatSeriesFolderPreview,
  suggestCleanSeriesTitle,
} from '../lib/naming';
import { BulkActionModal } from './BulkActionModal';
import { IssueComicInfoModal } from './IssueComicInfoModal';
import { MonitoringPolicyFields } from './MonitoringPolicyFields';
import { ReleaseSearchModal } from './ReleaseSearchModal';
import { UnmatchedFilesSection } from './UnmatchedFilesSection';

interface SeriesDetailViewProps {
  seriesId: string;
  isAdmin: boolean;
  onBack: () => void;
}

export function SeriesDetailView({ seriesId, isAdmin, onBack }: SeriesDetailViewProps) {
  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [filter, setFilter] = useState<'all' | 'missing' | 'downloaded'>('all');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [renamePreview, setRenamePreview] = useState<RenamePreviewItem[] | null>(null);
  const [searchTarget, setSearchTarget] = useState<{
    query: string;
    issueId?: string;
    issueNumber?: string;
    issueType?: string;
  } | null>(null);
  const [showPolicyModal, setShowPolicyModal] = useState(false);
  const [draftInherit, setDraftInherit] = useState(true);
  const [draftPolicy, setDraftPolicy] = useState<MonitorPolicy>('main_only');
  const [draftSpecials, setDraftSpecials] = useState(false);
  const [draftOmnibuses, setDraftOmnibuses] = useState(false);
  const [draftApplyExisting, setDraftApplyExisting] = useState(false);
  const [inspectedIssue, setInspectedIssue] = useState<Issue | null>(null);
  const [bulkMode, setBulkMode] = useState(false);
  const [selectedIssueIds, setSelectedIssueIds] = useState<Set<string>>(() => new Set());
  const [bulkPreviewByIssue, setBulkPreviewByIssue] = useState<Record<string, RenamePreviewItem>>({});
  const [activeBulkModal, setActiveBulkModal] = useState<BulkAction | null>(null);
  const [showDeleteSeriesModal, setShowDeleteSeriesModal] = useState(false);
  const [deleteSeriesFiles, setDeleteSeriesFiles] = useState(false);
  const [deleteIssueModal, setDeleteIssueModal] = useState<{
    mode: 'single' | 'bulk';
    issues: Issue[];
  } | null>(null);
  const [unmatchTarget, setUnmatchTarget] = useState<{ issue: Issue; file: BookFile } | null>(null);
  const [unmatchError, setUnmatchError] = useState<string | null>(null);
  const [recycleBinEnabled, setRecycleBinEnabled] = useState(false);
  const [recycleBinPath, setRecycleBinPath] = useState('');
  const [addingAlias, setAddingAlias] = useState(false);
  const [aliasDraft, setAliasDraft] = useState('');
  const [savingAliases, setSavingAliases] = useState(false);
  const [seriesFolderTemplate, setSeriesFolderTemplate] = useState(DEFAULT_SERIES_FOLDER_TEMPLATE);
  const [showTitleModal, setShowTitleModal] = useState(false);
  const [draftCustomTitle, setDraftCustomTitle] = useState('');
  const [renameOnSave, setRenameOnSave] = useState(false);
  const [syncComicInfoOnSave, setSyncComicInfoOnSave] = useState(false);
  const [titleModalNotice, setTitleModalNotice] = useState<string | null>(null);
  const [titleModalError, setTitleModalError] = useState<string | null>(null);

  const loadSeries = useCallback(async (silent = false) => {
    if (!silent) {
      setLoading(true);
    }
    setError(null);
    try {
      const res = await api.getSeries(seriesId);
      setDetail(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load series');
    } finally {
      if (!silent) {
        setLoading(false);
      }
    }
  }, [seriesId]);

  useEffect(() => {
    void loadSeries();
  }, [loadSeries]);

  useEffect(() => {
    api
      .getFileSettings()
      .then((cfg) => {
        if (cfg.series_folder_template?.trim()) {
          setSeriesFolderTemplate(cfg.series_folder_template.trim());
        }
        setRecycleBinEnabled(Boolean(cfg.recycle_bin_enabled));
        setRecycleBinPath(cfg.recycle_bin_path ?? '');
      })
      .catch(() => {});
  }, []);

  const loadBulkFileIndicators = useCallback(async () => {
    try {
      const res = await api.previewSeriesRename(seriesId);
      const map: Record<string, RenamePreviewItem> = {};
      for (const item of res.items) {
        map[item.issue_id] = item;
      }
      setBulkPreviewByIssue(map);
    } catch {
      // Ignore optional preview indicator failures.
    }
  }, [seriesId]);

  useEffect(() => {
    if (bulkMode) {
      void loadBulkFileIndicators();
    }
  }, [bulkMode, loadBulkFileIndicators]);

  useEffect(() => {
    const onJobUpdate = (ev: Event) => {
      const job = (ev as CustomEvent<BackgroundJob>).detail;
      if (!job || !job.kind.startsWith('bulk-') || job.status === 'running') return;
      void loadSeries(true);
      if (bulkMode) void loadBulkFileIndicators();
    };
    window.addEventListener('guttarr:job-update', onJobUpdate);
    return () => window.removeEventListener('guttarr:job-update', onJobUpdate);
  }, [loadSeries, bulkMode, loadBulkFileIndicators]);

  function toggleIssueSelected(issueId: string) {
    setSelectedIssueIds((prev) => {
      const next = new Set(prev);
      if (next.has(issueId)) next.delete(issueId);
      else next.add(issueId);
      return next;
    });
  }

  function toggleSectionSelected(items: Issue[], checked: boolean) {
    setSelectedIssueIds((prev) => {
      const next = new Set(prev);
      for (const iss of items) {
        if (checked) next.add(iss.id);
        else next.delete(iss.id);
      }
      return next;
    });
  }

  function quickSelectIssues(mode: 'all' | 'downloaded' | 'unenriched' | 'outdated_ci' | 'none') {
    if (!detail) return;
    if (mode === 'none') {
      setSelectedIssueIds(new Set());
      return;
    }
    const next = new Set<string>();
    for (const iss of detail.issues) {
      if (mode === 'all') next.add(iss.id);
      else if (mode === 'downloaded' && iss.file) next.add(iss.id);
      else if (mode === 'unenriched' && iss.file && !iss.enriched_at) next.add(iss.id);
      else if (mode === 'outdated_ci') {
        const pi = bulkPreviewByIssue[iss.id];
        if (pi && pi.format === 'cbz' && !pi.comicinfo_synced) next.add(iss.id);
      }
    }
    setSelectedIssueIds(next);
  }

  async function handleBulkMonitor(monitored: boolean) {
    if (selectedIssueIds.size === 0) return;
    setBusy(true);
    setError(null);
    setMessage(null);
    try {
      const res = await api.bulkMonitorIssues(Array.from(selectedIssueIds), monitored);
      setMessage(
        `${monitored ? 'Monitored' : 'Unmonitored'} ${res.updated} selected book(s).`,
      );
      await loadSeries(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Bulk monitor update failed');
    } finally {
      setBusy(false);
    }
  }

  async function handleToggleSeriesMonitor() {
    if (!detail) return;
    setBusy(true);
    try {
      const updated = await api.setSeriesMonitored(detail.id, !detail.monitored);
      setDetail(updated);
    } finally {
      setBusy(false);
    }
  }

  async function handleLanguageChange(languageISO: string) {
    if (!detail) return;
    setBusy(true);
    setError(null);
    setMessage(null);
    try {
      const updated = await api.updateSeriesMonitoring(detail.id, { language_iso: languageISO });
      setDetail(updated);
      setMessage(
        languageISO
          ? `Series ComicInfo language set to "${languageISO}".`
          : `Series ComicInfo language inherited (${updated.effective_language_iso || 'default'}).`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to update language');
    } finally {
      setBusy(false);
    }
  }

  function openTitleModal() {
    if (!detail) return;
    setDraftCustomTitle(detail.custom_title || '');
    setRenameOnSave(false);
    setSyncComicInfoOnSave(false);
    setTitleModalNotice(null);
    setTitleModalError(null);
    setShowTitleModal(true);
  }

  async function handleSaveCustomTitle(e: FormEvent) {
    e.preventDefault();
    if (!detail) return;
    setBusy(true);
    setError(null);
    setMessage(null);
    setTitleModalNotice(null);
    setTitleModalError(null);

    const trimmed = draftCustomTitle.trim();
    const parts: string[] = [];
    const batchErrors: string[] = [];
    try {
      const updated = await api.updateSeriesMonitoring(detail.id, { custom_title: trimmed });
      setDetail(updated);
      parts.push(
        trimmed
          ? `Custom title set to "${trimmed}".`
          : `Title reset to provider title "${updated.provider_title || updated.title}".`,
      );

      if (renameOnSave) {
        const folderRes = await api.renameSeriesFolder(detail.id);
        const filesRes = await api.applySeriesRename(detail.id);
        parts.push(
          `${folderRes.renamed ? `Folder renamed to "${folderRes.folder_name}"` : 'Folder already matches'}; ${filesRes.processed} file(s) renamed.`,
        );
        if (filesRes.errors && filesRes.errors.length > 0) {
          batchErrors.push(...filesRes.errors);
        }
      }

      if (syncComicInfoOnSave) {
        const syncRes = await api.syncSeriesMetadata(detail.id);
        parts.push(
          `ComicInfo.xml synced on ${syncRes.processed} CBZ file(s) (${syncRes.skipped} already up to date).`,
        );
        if (syncRes.errors && syncRes.errors.length > 0) {
          batchErrors.push(...syncRes.errors);
        }
      }

      await loadSeries(true);
      if (bulkMode) {
        await loadBulkFileIndicators();
      }

      if (batchErrors.length > 0) {
        setTitleModalNotice(parts.join(' '));
        setTitleModalError(
          `Completed with ${batchErrors.length} file error(s): ${batchErrors.slice(0, 3).join('; ')}`,
        );
      } else {
        setShowTitleModal(false);
        setMessage(parts.join(' '));
      }
    } catch (err) {
      const actionError = err instanceof Error ? err.message : 'Failed to update custom title';
      await loadSeries(true);
      if (bulkMode) {
        await loadBulkFileIndicators();
      }
      if (parts.length > 0) {
        setTitleModalNotice(parts.join(' '));
      }
      setTitleModalError(actionError);
    } finally {
      setBusy(false);
    }
  }

  function openPolicyModal() {
    if (!detail) return;
    setDraftInherit(detail.monitor_policy_inherited);
    setDraftPolicy(detail.monitor_policy || 'main_only');
    setDraftSpecials(Boolean(detail.monitor_specials));
    setDraftOmnibuses(Boolean(detail.monitor_omnibuses));
    setDraftApplyExisting(false);
    setShowPolicyModal(true);
  }

  async function handleSavePolicy(e: FormEvent) {
    e.preventDefault();
    if (!detail) return;
    setBusy(true);
    setMessage(null);
    setError(null);
    try {
      const payload = draftInherit
        ? {
            inherit: true,
            apply_to_existing: draftApplyExisting,
          }
        : {
            inherit: false,
            monitor_policy: draftPolicy,
            monitor_specials: draftPolicy === 'none' ? false : draftSpecials,
            monitor_omnibuses: draftPolicy === 'none' ? false : draftOmnibuses,
            apply_to_existing: draftApplyExisting,
          };
      const updated = await api.updateSeriesMonitoring(detail.id, payload);
      setDetail(updated);
      setShowPolicyModal(false);
      setMessage(
        `Monitoring rules updated to "${formatMonitoringPolicy(
          updated.monitor_policy,
          updated.monitor_specials,
          updated.monitor_omnibuses,
        )}" (${updated.monitor_policy_inherited ? 'inherited' : 'series override'}).`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to update monitoring rules');
    } finally {
      setBusy(false);
    }
  }

  async function saveSearchAliases(nextAliases: string[], feedback: string) {
    if (!detail) return;
    setSavingAliases(true);
    setError(null);
    setMessage(null);
    try {
      const updated = await api.updateSeriesMonitoring(detail.id, { search_aliases: nextAliases });
      setDetail(updated);
      setMessage(feedback);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to update search aliases');
    } finally {
      setSavingAliases(false);
    }
  }

  async function handleAddAliases(e: FormEvent) {
    e.preventDefault();
    if (!detail) return;
    const current = detail.search_aliases ?? [];
    const parts = aliasDraft
      .split(',')
      .map((s) => s.trim().replace(/\s+/g, ' '))
      .filter(Boolean);
    if (parts.length === 0) return;

    const existingLower = new Set(current.map((a) => a.toLowerCase()));
    const toAdd: string[] = [];
    for (const p of parts) {
      if (existingLower.has(p.toLowerCase())) continue;
      if (current.length + toAdd.length >= 10) {
        setError('At most 10 search aliases are allowed per series.');
        return;
      }
      existingLower.add(p.toLowerCase());
      toAdd.push(p);
    }
    if (toAdd.length === 0) {
      setError('Alias already exists.');
      return;
    }
    const next = [...current, ...toAdd];
    setAliasDraft('');
    setAddingAlias(false);
    await saveSearchAliases(next, `Added ${toAdd.length} search alias(es).`);
  }

  async function handleRemoveAlias(aliasToRemove: string) {
    if (!detail) return;
    const next = (detail.search_aliases ?? []).filter((a) => a !== aliasToRemove);
    await saveSearchAliases(next, `Removed search alias "${aliasToRemove}".`);
  }

  async function handleChangeIssueType(issueId: string, issueType: Issue['issue_type']) {
    if (!detail) return;
    setBusy(true);
    setError(null);
    setMessage(null);
    try {
      const updatedIssue = await api.updateIssue(issueId, { issue_type: issueType });
      setDetail((prev) => {
        if (!prev) return prev;
        const nextIssues = prev.issues.map((it) =>
          it.id === issueId ? { ...it, issue_type: updatedIssue.issue_type } : it,
        );
        const hasOneShot = nextIssues.some((it) => it.issue_type === 'oneshot');
        const hasRegular = nextIssues.some(
          (it) => it.issue_type === 'volume' || it.issue_type === 'issue',
        );
        return { ...prev, issues: nextIssues, is_one_shot: hasOneShot && !hasRegular };
      });
      await loadSeries(true);
      if (bulkMode) {
        await loadBulkFileIndicators();
      }
      setMessage(`Issue type updated to ${updatedIssue.issue_type}.`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to update issue type');
    } finally {
      setBusy(false);
    }
  }

  async function handleRefresh() {
    if (!detail) return;
    setBusy(true);
    setMessage(null);
    setError(null);
    try {
      const updated = await api.refreshSeries(detail.id);
      setDetail(updated);
      setMessage(`Metadata refreshed from ${updated.primary_metadata_provider} (${updated.total_count} issues).`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Refresh failed');
    } finally {
      setBusy(false);
    }
  }

  async function handleScan() {
    if (!detail) return;
    setBusy(true);
    setMessage(null);
    try {
      const res = await api.scanSeries(detail.id);
      setMessage(`Disk scan complete: ${res.files_found} files found, ${res.files_matched} matched.`);
      await loadSeries();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Scan failed');
    } finally {
      setBusy(false);
    }
  }

  async function handleToggleIssue(issueId: string, currentMonitored: boolean) {
    await api.setIssueMonitored(issueId, !currentMonitored);
    await loadSeries();
  }

  async function handleOpenOrganize() {
    if (!detail) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.previewSeriesRename(detail.id);
      setRenamePreview(res.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load rename preview');
    } finally {
      setBusy(false);
    }
  }

  async function handleApplyRename() {
    if (!detail) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.applySeriesRename(detail.id);
      setMessage(`Renamed ${res.processed} file(s), skipped ${res.skipped}.`);
      const next = await api.previewSeriesRename(detail.id);
      setRenamePreview(next.items);
      await loadSeries();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Rename failed');
    } finally {
      setBusy(false);
    }
  }

  async function handleSyncMetadata() {
    if (!detail) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.syncSeriesMetadata(detail.id);
      setMessage(`Embedded ComicInfo.xml into ${res.processed} CBZ file(s), ${res.skipped} already up to date.`);
      if (renamePreview) {
        const next = await api.previewSeriesRename(detail.id);
        setRenamePreview(next.items);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'ComicInfo.xml sync failed');
    } finally {
      setBusy(false);
    }
  }

  async function handleConvert() {
    if (!detail) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.convertSeriesFiles(detail.id);
      setMessage(`Converted ${res.processed} file(s) to CBZ, skipped ${res.skipped}.`);
      if (renamePreview) {
        const next = await api.previewSeriesRename(detail.id);
        setRenamePreview(next.items);
      }
      await loadSeries();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Conversion failed');
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmDeleteSeries() {
    if (!detail) return;
    setBusy(true);
    setError(null);
    try {
      await api.deleteSeries(detail.id, deleteSeriesFiles);
      setShowDeleteSeriesModal(false);
      onBack();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to remove series');
      setShowDeleteSeriesModal(false);
    } finally {
      setBusy(false);
    }
  }

  const getIssueFiles = (iss: Issue): BookFile[] =>
    iss.files && iss.files.length > 0 ? iss.files : iss.file ? [iss.file] : [];

  async function handleConfirmDeleteIssueFiles() {
    if (!detail || !deleteIssueModal || deleteIssueModal.issues.length === 0) return;
    setBusy(true);
    setError(null);
    setMessage(null);
    const { mode, issues: targets } = deleteIssueModal;
    let nextMessage: string | null = null;
    let nextError: string | null = null;
    try {
      if (mode === 'single') {
        const target = targets[0];
        await api.deleteIssueFile(target.id);
        nextMessage = `Deleted file(s) for #${target.number} — status reset to ${target.monitored ? 'Wanted' : 'Unmonitored'}.`;
      } else {
        const res = await api.bulkDeleteIssueFiles(targets.map((i) => i.id));
        if (res.errors && res.errors.length > 0) {
          nextError = `Deleted ${res.deleted} file(s), with ${res.errors.length} error(s): ${res.errors[0]}`;
        } else {
          nextMessage = `Deleted ${res.deleted} file(s) from disk${res.skipped > 0 ? `, ${res.skipped} skipped` : ''}.`;
        }
      }
      if (!nextError) {
        setSelectedIssueIds((prev) => {
          if (prev.size === 0) return prev;
          const next = new Set(prev);
          for (const t of targets) {
            next.delete(t.id);
          }
          return next;
        });
      }
      setDeleteIssueModal(null);
      await loadSeries(true);
      if (bulkMode) {
        await loadBulkFileIndicators();
      }
      if (nextError) {
        setError(nextError);
      } else if (nextMessage) {
        setMessage(nextMessage);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete issue file(s)');
      setDeleteIssueModal(null);
    } finally {
      setBusy(false);
    }
  }

  if (loading) return <p className="text-sm text-zinc-500">Loading series…</p>;
  if (!detail) {
    return (
      <div className="space-y-3">
        <button type="button" onClick={onBack} className="cursor-pointer text-xs text-zinc-400 hover:text-white">
          ← Back to Library
        </button>
        <p role="alert" className="text-sm text-red-400">
          {error || 'Series not found'}
        </p>
      </div>
    );
  }

  const visibleIssues = detail.issues.filter((i) => {
    if (filter === 'missing') return i.status !== 'downloaded';
    if (filter === 'downloaded') return i.status === 'downloaded';
    return true;
  });

  const mainIssues = visibleIssues.filter(
    (i) => i.issue_type === 'volume' || i.issue_type === 'issue' || i.issue_type === 'oneshot',
  );
  const extraIssues = visibleIssues.filter(
    (i) => i.issue_type === 'special' || i.issue_type === 'omnibus',
  );

  const formatEnrichedAge = (iso?: string) => {
    if (!iso) return null;
    const ms = Date.now() - new Date(iso).getTime();
    if (!Number.isFinite(ms) || ms < 0) return 'just now';
    const hours = Math.floor(ms / 3_600_000);
    if (hours < 1) return '< 1h ago';
    if (hours < 24) return `${hours}h ago`;
    return `${Math.floor(hours / 24)}d ago`;
  };

  const renderIssueTable = (title: string, items: typeof visibleIssues) => {
    const allSectionChecked = items.length > 0 && items.every((i) => selectedIssueIds.has(i.id));
    return (
      <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
        <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 text-xs">
          <div className="flex items-center gap-2.5">
            {isAdmin && bulkMode && (
              <input
                type="checkbox"
                aria-label={`Select all in ${title}`}
                checked={allSectionChecked}
                onChange={(e) => toggleSectionSelected(items, e.target.checked)}
                className="h-4 w-4 cursor-pointer accent-amber-500"
              />
            )}
            <h2 className="font-semibold text-white">{title}</h2>
          </div>
          <span className="font-mono text-zinc-500">{items.length}</span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-800 text-zinc-400">
              <tr>
                {isAdmin && bulkMode && <th className="w-9 px-3 py-2.5">Sel</th>}
                <th className="w-10 px-4 py-2.5">Mon</th>
                <th className="w-20 px-3 py-2.5">#</th>
                <th className="px-3 py-2.5">Title</th>
                <th className="px-3 py-2.5">Type</th>
                <th className="px-3 py-2.5">Release</th>
                <th className="px-3 py-2.5">File / Status</th>
                <th className="px-3 py-2.5 text-right">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-800">
              {items.map((iss) => {
                const checked = isAdmin && bulkMode && selectedIssueIds.has(iss.id);
                const pi = bulkPreviewByIssue[iss.id];
                const enrichedAge = formatEnrichedAge(iss.enriched_at);
                return (
                  <tr
                    key={iss.id}
                    onClick={() => {
                      if (isAdmin && bulkMode) toggleIssueSelected(iss.id);
                    }}
                    className={`${isAdmin && bulkMode ? 'cursor-pointer' : ''} ${
                      checked
                        ? 'bg-amber-500/10'
                        : !iss.monitored && iss.status !== 'downloaded'
                          ? 'opacity-55'
                          : ''
                    }`}
                  >
                    {isAdmin && bulkMode && (
                      <td className="px-3 py-2.5">
                        <input
                          type="checkbox"
                          aria-label={`Select issue ${iss.number}`}
                          checked={checked}
                          onClick={(e) => e.stopPropagation()}
                          onChange={() => toggleIssueSelected(iss.id)}
                          className="h-4 w-4 cursor-pointer accent-amber-500"
                        />
                      </td>
                    )}
                    <td className="px-4 py-2.5">
                      <button
                        type="button"
                        disabled={!isAdmin}
                        aria-label={`Toggle monitor for ${iss.number}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          void handleToggleIssue(iss.id, iss.monitored);
                        }}
                        className="cursor-pointer text-sm text-amber-400 disabled:cursor-default"
                      >
                        {iss.monitored ? '★' : '☆'}
                      </button>
                    </td>
                    <td className="px-3 py-2.5 font-mono font-semibold text-white">
                      {iss.issue_type === 'oneshot' ? (
                        <span className="rounded bg-violet-500/15 px-1.5 py-0.5 text-[10px] uppercase text-violet-300">
                          One-Shot
                        </span>
                      ) : (
                        iss.number
                      )}
                    </td>
                    <td className="px-3 py-2.5 text-zinc-200">
                      <div>{iss.title || '—'}</div>
                      <div className="mt-0.5 text-[10px]">
                        {enrichedAge ? (
                          <span className="text-zinc-500">✓ Enriched {enrichedAge}</span>
                        ) : (
                          <span className="text-sky-400/80">● Not enriched</span>
                        )}
                      </div>
                    </td>
                    <td
                      className="px-3 py-2.5 font-mono uppercase text-zinc-400"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {isAdmin ? (
                        <select
                          aria-label={`Issue type for ${iss.title || iss.number}`}
                          disabled={busy}
                          value={iss.issue_type}
                          onChange={(e) =>
                            void handleChangeIssueType(
                              iss.id,
                              e.target.value as Issue['issue_type'],
                            )
                          }
                          className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-950 px-1.5 py-0.5 font-mono text-[11px] uppercase text-zinc-200 hover:border-zinc-500 disabled:opacity-50"
                        >
                          <option value="volume">volume</option>
                          <option value="issue">issue</option>
                          <option value="oneshot">oneshot</option>
                          <option value="special">special</option>
                          <option value="omnibus">omnibus</option>
                        </select>
                      ) : (
                        iss.issue_type
                      )}
                    </td>
                    <td className="px-3 py-2.5 font-mono text-zinc-400">
                      {iss.release_date || '—'}
                    </td>
                    <td className="px-3 py-2.5">
                      {iss.file ? (
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="rounded-full bg-emerald-500/15 px-2.5 py-0.5 font-mono text-emerald-300">
                            {iss.file.format.toUpperCase()} · {formatBytes(iss.file.size_bytes)}
                            {iss.file.page_count && iss.file.page_count > 0
                              ? ` · ${iss.file.page_count}p`
                              : ''}
                          </span>
                          {bulkMode && pi && (
                            <>
                              {pi.format === 'cbz' ? (
                                pi.comicinfo_synced ? (
                                  <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[10px] text-emerald-300">
                                    CI ✓
                                  </span>
                                ) : (
                                  <span className="rounded-full bg-amber-500/15 px-2 py-0.5 text-[10px] text-amber-300">
                                    CI outdated
                                  </span>
                                )
                              ) : (
                                <span className="rounded-full bg-purple-500/15 px-2 py-0.5 text-[10px] text-purple-300">
                                  Convertible
                                </span>
                              )}
                              {pi.needs_rename && (
                                <span className="rounded-full bg-amber-500/15 px-2 py-0.5 text-[10px] text-amber-300">
                                  Rename
                                </span>
                              )}
                            </>
                          )}
                        </div>
                      ) : (
                        <span
                          className={`rounded-full px-2.5 py-0.5 font-mono capitalize ${
                            iss.status === 'wanted'
                              ? 'bg-amber-500/15 text-amber-300'
                              : iss.status === 'downloading'
                                ? 'bg-sky-500/15 text-sky-300'
                                : 'bg-zinc-800 text-zinc-400'
                          }`}
                        >
                          {iss.status}
                        </span>
                      )}
                    </td>
                    <td className="px-3 py-2.5 text-right">
                      <div className="inline-flex items-center gap-1.5">
                        <button
                          type="button"
                          aria-label={`Inspect ComicInfo for ${iss.number}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            setInspectedIssue(iss);
                          }}
                          className="cursor-pointer rounded-lg border border-amber-500/35 bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-amber-300 hover:bg-amber-500/20"
                        >
                          Info / XML
                        </button>
                        {isAdmin && (
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              setSearchTarget({
                                query:
                                  iss.issue_type === 'oneshot'
                                    ? detail.title
                                    : `${detail.title} ${iss.number}`,
                                issueId: iss.id,
                                issueNumber: iss.number,
                                issueType: iss.issue_type,
                              });
                            }}
                            className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                          >
                            🔍 Search
                          </button>
                        )}
                        {isAdmin && iss.file && (
                          <button
                            type="button"
                            disabled={busy}
                            aria-label={`Unmatch file for ${iss.number}`}
                            title="Detach file from this issue (moves to Unmatched Files without deleting from disk)"
                            onClick={(e) => {
                              e.stopPropagation();
                              if (iss.file) {
                                setUnmatchError(null);
                                setUnmatchTarget({ issue: iss, file: iss.file });
                              }
                            }}
                            className="cursor-pointer rounded-lg border border-amber-500/35 bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-amber-300 hover:bg-amber-500/20 disabled:opacity-50"
                          >
                            Unmatch
                          </button>
                        )}
                        {isAdmin && iss.file && (
                          <button
                            type="button"
                            disabled={busy}
                            aria-label={`Delete file for ${iss.number}`}
                            title="Delete file from disk"
                            onClick={(e) => {
                              e.stopPropagation();
                              setDeleteIssueModal({ mode: 'single', issues: [iss] });
                            }}
                            className="cursor-pointer rounded-lg border border-red-500/40 px-2.5 py-1 text-xs font-medium text-red-400 hover:bg-red-500/10 disabled:opacity-50"
                          >
                            🗑️ Delete
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>
    );
  };

  const showSeriesStickyBar = isAdmin && bulkMode && selectedIssueIds.size > 0;

  return (
    <div className={`w-full space-y-6 ${showSeriesStickyBar ? 'pb-24' : ''}`}>
      <button
        type="button"
        onClick={onBack}
        className="cursor-pointer text-xs text-zinc-400 hover:text-white"
      >
        ← Back to Library
      </button>

      {/* Hero Card */}
      <div className="flex flex-col gap-5 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 sm:flex-row">
        <div className="flex h-48 w-32 shrink-0 items-center justify-center overflow-hidden rounded-xl border border-zinc-800 bg-zinc-800 text-center text-xs font-bold text-zinc-300">
          {detail.cover_url ? (
            <img
              src={resolveCoverURL(detail.cover_url)}
              alt={detail.title}
              className="h-full w-full object-cover"
            />
          ) : (
            <span className="p-2">{detail.title}</span>
          )}
        </div>

        <div className="min-w-0 flex-1 space-y-3">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-xl font-bold tracking-tight text-white">{detail.title}</h1>
                {detail.custom_title && (
                  <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-300">
                    Custom title
                  </span>
                )}
                {isAdmin && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={openTitleModal}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800/80 px-2.5 py-0.5 text-[11px] font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
                  >
                    ✏️ Edit Title
                  </button>
                )}
                <span className="rounded-full bg-zinc-800 px-2.5 py-0.5 text-xs capitalize text-zinc-300">
                  {detail.status}
                </span>
                {detail.is_one_shot && (
                  <span className="rounded-full border border-violet-500/40 bg-violet-500/15 px-2.5 py-0.5 text-xs font-medium text-violet-300">
                    One-Shot
                  </span>
                )}
                <span className="rounded-full border border-zinc-700 px-2.5 py-0.5 font-mono text-xs text-amber-400">
                  {detail.primary_metadata_provider}
                </span>
                {detail.media_type === 'manga' && (
                  <span className="rounded-full bg-purple-500/15 px-2.5 py-0.5 font-mono text-xs text-purple-300">
                    Manga · RTL
                  </span>
                )}
                {detail.age_rating && (
                  <span className="rounded-full border border-zinc-700 px-2.5 py-0.5 text-xs text-zinc-300">
                    {detail.age_rating}
                  </span>
                )}
                {detail.community_rating && detail.community_rating > 0 ? (
                  <span className="rounded-full bg-amber-500/15 px-2.5 py-0.5 text-xs font-medium text-amber-300">
                    ★ {detail.community_rating.toFixed(1)} / 5
                  </span>
                ) : null}
                {(detail.unmatched_files?.length ?? 0) > 0 && (
                  <button
                    type="button"
                    onClick={() =>
                      document
                        .getElementById('unmatched-files-section')
                        ?.scrollIntoView({ behavior: 'smooth' })
                    }
                    className="cursor-pointer rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-0.5 font-mono text-xs font-semibold text-amber-300 hover:bg-amber-500/25"
                  >
                    ⚠ {detail.unmatched_files!.length} unmatched file
                    {detail.unmatched_files!.length > 1 ? 's' : ''}
                  </button>
                )}
              </div>
              {detail.custom_title && detail.provider_title && detail.provider_title !== detail.title && (
                <p className="mt-1 text-xs text-zinc-400">
                  Provider title:{' '}
                  <span className="font-mono text-zinc-300">{detail.provider_title}</span>
                </p>
              )}
              <p className="mt-1 text-xs text-zinc-400">
                {detail.publisher || 'Unknown publisher'}
                {detail.imprint ? ` · ${detail.imprint}` : ''}
                {detail.start_year > 0 ? ` · ${detail.start_year}` : ''}
                {detail.series_group ? ` · Group: ${detail.series_group}` : ''}
              </p>
            </div>

            {isAdmin && (
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={() => setSearchTarget({ query: detail.title })}
                  className="cursor-pointer rounded-lg bg-amber-500 px-3 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                >
                  🔍 Search Series
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleToggleSeriesMonitor()}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-100 hover:bg-zinc-700"
                >
                  {detail.monitored ? '★ Monitored' : '☆ Unmonitored'}
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={openPolicyModal}
                  className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-1.5 text-xs font-medium text-amber-300 hover:bg-amber-500/20"
                >
                  Monitoring Rules
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleRefresh()}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-800"
                >
                  Refresh Metadata
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleScan()}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-800"
                >
                  Scan Disk
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleOpenOrganize()}
                  className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-1.5 text-xs font-medium text-amber-300 hover:bg-amber-500/20"
                >
                  Organize / Tag
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    setDeleteSeriesFiles(false);
                    setShowDeleteSeriesModal(true);
                  }}
                  className="cursor-pointer rounded-lg border border-red-500/40 px-3 py-1.5 text-xs font-medium text-red-400 hover:bg-red-500/10 disabled:opacity-50"
                >
                  Remove
                </button>
              </div>
            )}
          </div>

          {detail.synopsis && (
            <p className="text-xs leading-relaxed text-zinc-400">{detail.synopsis}</p>
          )}

          {(detail.genres || detail.tags) && (
            <div className="flex flex-wrap items-center gap-1.5">
              {(detail.genres || '')
                .split(',')
                .map((g) => g.trim())
                .filter(Boolean)
                .map((g) => (
                  <span
                    key={`genre-${g}`}
                    className="rounded-full bg-sky-500/15 px-2.5 py-0.5 text-[11px] font-medium text-sky-300"
                  >
                    {g}
                  </span>
                ))}
              {(detail.tags || '')
                .split(',')
                .map((t) => t.trim())
                .filter(Boolean)
                .map((t) => (
                  <span
                    key={`tag-${t}`}
                    className="rounded-full border border-zinc-700 px-2.5 py-0.5 text-[11px] text-zinc-400"
                  >
                    #{t}
                  </span>
                ))}
            </div>
          )}

          <div className="grid grid-cols-1 gap-3 border-t border-zinc-800 pt-3 text-xs sm:grid-cols-2 lg:grid-cols-5">
            <div>
              <span className="block text-zinc-500">Root Folder &amp; Path</span>
              <code className="break-all font-mono text-zinc-200">
                {detail.root_folder_path}/{detail.folder_name}
              </code>
            </div>
            <div>
              <span className="block text-zinc-500">Monitoring Policy</span>
              <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
                <span
                  className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${policyBadgeClass(
                    detail.monitor_policy || 'main_only',
                  )}`}
                >
                  ★{' '}
                  {formatMonitoringPolicy(
                    detail.monitor_policy || 'main_only',
                    Boolean(detail.monitor_specials),
                    Boolean(detail.monitor_omnibuses),
                  )}
                </span>
                <span
                  className={`rounded-full px-2 py-0.5 text-[11px] ${
                    detail.monitor_policy_inherited
                      ? 'border border-sky-500/30 bg-sky-500/15 text-sky-300'
                      : 'border border-zinc-700 text-zinc-300'
                  }`}
                >
                  {detail.monitor_policy_inherited ? 'Inherited' : 'Series Override'}
                </span>
              </div>
            </div>
            <div>
              <span className="block text-zinc-500">ComicInfo Language</span>
              {isAdmin ? (
                <select
                  aria-label="Series language override"
                  disabled={busy}
                  value={detail.language_iso ?? ''}
                  onChange={(e) => void handleLanguageChange(e.target.value)}
                  className="mt-0.5 w-full rounded-lg border border-zinc-700 bg-zinc-950 px-2 py-1 font-mono text-[11px] text-zinc-200"
                >
                  <option value="">
                    Inherit ({detail.provider_default_language_iso || detail.effective_language_iso || 'auto'})
                  </option>
                  {LANGUAGE_ISO_OPTIONS.map((opt) => (
                    <option key={opt.code} value={opt.code}>
                      {opt.label}
                    </option>
                  ))}
                </select>
              ) : (
                <span className="font-mono text-zinc-300">
                  {detail.effective_language_iso || '—'}
                </span>
              )}
            </div>
            <div>
              <span className="block text-zinc-500">External IDs</span>
              <span className="font-mono text-zinc-300">
                {detail.external_ids.map((e) => `${e.provider} #${e.external_id}`).join(' · ')}
              </span>
            </div>
            <div>
              <span className="block text-zinc-500">Progress</span>
              <span className="font-semibold text-emerald-400">
                {detail.have_count} / {detail.total_count} issues on disk
              </span>
            </div>
          </div>

          {/* Per-series Custom Search Aliases (#23) */}
          {(isAdmin || (detail.search_aliases && detail.search_aliases.length > 0)) && (() => {
            const aliases = detail.search_aliases ?? [];
            return (
              <div className="space-y-2 border-t border-zinc-800 pt-3 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-medium text-zinc-400">
                    Search Aliases{' '}
                    {isAdmin && (
                      <span className="font-mono font-normal text-zinc-500">
                        ({aliases.length} / 10)
                      </span>
                    )}
                  </span>
                  <span className="text-[11px] text-zinc-500">
                    Used in Smart Search, RSS Sync &amp; Auto/Manual Import matching
                  </span>
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  {aliases.length === 0 && !addingAlias && (
                    <span className="text-[11px] text-zinc-500">No custom aliases yet.</span>
                  )}
                  {aliases.map((alias) => (
                    <span
                      key={alias}
                      className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/35 bg-amber-500/12 px-2.5 py-0.5 text-[11px] font-medium text-amber-200"
                    >
                      <span>{alias}</span>
                      {isAdmin && (
                        <button
                          type="button"
                          disabled={savingAliases}
                          aria-label={`Remove alias ${alias}`}
                          onClick={() => void handleRemoveAlias(alias)}
                          className="cursor-pointer rounded-full px-0.5 text-amber-400 hover:bg-amber-500/25 hover:text-white disabled:opacity-50"
                        >
                          ✕
                        </button>
                      )}
                    </span>
                  ))}
                  {isAdmin && !addingAlias && aliases.length < 10 && (
                    <button
                      type="button"
                      disabled={savingAliases}
                      onClick={() => setAddingAlias(true)}
                      className="cursor-pointer rounded-full border border-dashed border-zinc-700 px-2.5 py-0.5 text-[11px] text-zinc-400 hover:border-amber-500/60 hover:text-amber-300 disabled:opacity-50"
                    >
                      + Add alias
                    </button>
                  )}
                </div>

                {isAdmin && addingAlias && (
                  <form onSubmit={handleAddAliases} className="flex flex-wrap items-center gap-2">
                    <input
                      type="text"
                      aria-label="Add search alias"
                      autoFocus
                      value={aliasDraft}
                      onChange={(e) => setAliasDraft(e.target.value)}
                      placeholder="e.g. Shingeki no Kyojin, Attack on Titan (comma-separated)"
                      className="min-w-[200px] max-w-sm flex-1 rounded-lg border border-amber-500/40 bg-zinc-950 px-2.5 py-1 text-xs text-white focus:border-amber-500 focus:outline-none"
                    />
                    <button
                      type="submit"
                      disabled={savingAliases || !aliasDraft.trim()}
                      className="cursor-pointer rounded-lg bg-amber-500 px-3 py-1 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                    >
                      Add
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setAddingAlias(false);
                        setAliasDraft('');
                      }}
                      className="cursor-pointer rounded-lg border border-zinc-700 px-2.5 py-1 text-xs text-zinc-300 hover:bg-zinc-800"
                    >
                      Cancel
                    </button>
                  </form>
                )}
              </div>
            );
          })()}

          {message && <p className="text-xs font-medium text-emerald-400">{message}</p>}
          {error && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {error}
            </p>
          )}
        </div>
      </div>

      {/* Filter & Bulk Select Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div className="flex flex-wrap items-center gap-2">
          {isAdmin && (
            <button
              type="button"
              onClick={() => {
                setBulkMode((prev) => {
                  const next = !prev;
                  if (!next) setSelectedIssueIds(new Set());
                  return next;
                });
              }}
              className={`cursor-pointer rounded-lg border px-3 py-1.5 font-semibold transition ${
                bulkMode
                  ? 'border-amber-500/50 bg-amber-500/15 text-amber-300 hover:bg-amber-500/25'
                  : 'border-zinc-700 bg-zinc-800 text-zinc-200 hover:bg-zinc-700'
              }`}
            >
              {bulkMode ? '☑ Exit Bulk Mode' : '☐ Bulk Select'}
            </button>
          )}
          {(['all', 'missing', 'downloaded'] as const).map((f) => (
            <button
              key={f}
              type="button"
              onClick={() => setFilter(f)}
              className={`cursor-pointer rounded-lg border border-zinc-800 px-3 py-1.5 capitalize ${
                filter === f ? 'bg-zinc-800 font-medium text-white' : 'text-zinc-400 hover:text-white'
              }`}
            >
              {f}
            </button>
          ))}
        </div>
        <span className="text-zinc-500">{visibleIssues.length} items shown</span>
      </div>

      {isAdmin && bulkMode && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/25 bg-amber-500/5 px-3.5 py-2 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-semibold text-amber-300">
              {selectedIssueIds.size} book(s) selected
            </span>
            <span className="text-zinc-600">·</span>
            <span className="text-[11px] text-zinc-400">Quick select:</span>
            <button
              type="button"
              onClick={() => quickSelectIssues('all')}
              className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-200 hover:bg-zinc-700"
            >
              All
            </button>
            <button
              type="button"
              onClick={() => quickSelectIssues('downloaded')}
              className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-200 hover:bg-zinc-700"
            >
              Downloaded
            </button>
            <button
              type="button"
              onClick={() => quickSelectIssues('unenriched')}
              className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-200 hover:bg-zinc-700"
            >
              Not enriched
            </button>
            <button
              type="button"
              onClick={() => quickSelectIssues('outdated_ci')}
              className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-200 hover:bg-zinc-700"
            >
              Outdated ComicInfo
            </button>
            <button
              type="button"
              onClick={() => quickSelectIssues('none')}
              className="cursor-pointer text-[11px] text-zinc-400 underline hover:text-white"
            >
              Clear
            </button>
          </div>
        </div>
      )}

      {/* Unmatched Files on Disk (#143) */}
      <UnmatchedFilesSection
        series={detail}
        isAdmin={isAdmin}
        recycleBinEnabled={recycleBinEnabled}
        recycleBinPath={recycleBinPath}
        onChanged={async (msg) => {
          setError(null);
          setMessage(msg);
          await loadSeries(true);
          if (bulkMode) await loadBulkFileIndicators();
        }}
        onError={(errMsg) => setError(errMsg)}
      />

      {/* Main Volumes / Issues */}
      {mainIssues.length > 0 && renderIssueTable('Volumes / Issues', mainIssues)}

      {/* Specials & Omnibuses (HS / Intégrales) */}
      {extraIssues.length > 0 && renderIssueTable('Specials & Omnibuses (HS / Intégrales)', extraIssues)}

      {/* Organize / Rename / Tag / Convert Modal */}
      {renamePreview && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
          <div
            role="dialog"
            aria-modal="true"
            className="flex max-h-[85vh] w-full max-w-4xl flex-col space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h2 className="text-base font-semibold text-white">
                  Organize, Convert &amp; Tag — {detail.title}
                </h2>
                <p className="text-xs text-zinc-400">
                  Hardlink-safe operations: ComicInfo.xml and CBZ conversion never mutate seeded
                  inodes in-place.
                </p>
              </div>
              <button
                type="button"
                onClick={() => setRenamePreview(null)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleConvert()}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
              >
                Convert CBR/PDF → CBZ ({renamePreview.filter((x) => x.needs_conversion).length})
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleSyncMetadata()}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
              >
                Sync ComicInfo.xml ({renamePreview.filter((x) => !x.comicinfo_synced && x.format === 'cbz').length})
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleApplyRename()}
                className="cursor-pointer rounded-lg bg-amber-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
              >
                Apply Rename ({renamePreview.filter((x) => x.needs_rename).length})
              </button>
            </div>

            <div className="flex-1 overflow-auto rounded-xl border border-zinc-800">
              <table className="w-full text-left font-mono text-xs">
                <thead className="border-b border-zinc-800 bg-zinc-950 text-zinc-400">
                  <tr>
                    <th className="px-3 py-2">Current Path</th>
                    <th className="px-3 py-2">Target Path</th>
                    <th className="px-3 py-2">Format</th>
                    <th className="px-3 py-2">ComicInfo</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-800">
                  {renamePreview.map((item) => (
                    <tr key={item.book_file_id}>
                      <td className="px-3 py-2 text-zinc-400">{item.current_path}</td>
                      <td className={`px-3 py-2 ${item.needs_rename ? 'text-emerald-400' : 'text-zinc-500'}`}>
                        {item.new_path}
                      </td>
                      <td className="px-3 py-2 uppercase text-zinc-300">{item.format}</td>
                      <td className="px-3 py-2">
                        {item.comicinfo_synced ? (
                          <span className="text-emerald-400">Synced ✓</span>
                        ) : item.format === 'cbz' ? (
                          <span className="text-amber-400">Out of date</span>
                        ) : (
                          <span className="text-zinc-500">Needs CBZ</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      )}
      {showPolicyModal && (() => {
        const rfPolicy = detail.root_folder_monitor_policy || 'main_only';
        const rfSpecials = Boolean(detail.root_folder_monitor_specials);
        const rfOmnibuses = Boolean(detail.root_folder_monitor_omnibuses);
        const effectiveDraft = draftInherit
          ? { policy: rfPolicy, specials: rfSpecials, omnibuses: rfOmnibuses }
          : {
              policy: draftPolicy,
              specials: draftPolicy === 'none' ? false : draftSpecials,
              omnibuses: draftPolicy === 'none' ? false : draftOmnibuses,
            };

        let toMonitor = 0;
        let toUnmonitor = 0;
        let downloadedCount = 0;
        for (const iss of detail.issues) {
          if (iss.status === 'downloaded' || iss.status === 'downloading') {
            downloadedCount++;
            continue;
          }
          const nextMon = shouldMonitorIssuePreview(iss, effectiveDraft);
          if (nextMon && !iss.monitored) toMonitor++;
          if (!nextMon && iss.monitored) toUnmonitor++;
        }

        return (
          <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
            <div
              role="dialog"
              aria-modal="true"
              aria-labelledby="series-policy-title"
              className="w-full max-w-lg space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
            >
              <div className="flex items-center justify-between gap-2">
                <h2 id="series-policy-title" className="text-base font-semibold text-white">
                  Monitoring Rules — {detail.title}
                </h2>
                <button
                  type="button"
                  onClick={() => setShowPolicyModal(false)}
                  className="cursor-pointer text-xs text-zinc-400 hover:text-white"
                >
                  Close ✕
                </button>
              </div>

              <form onSubmit={handleSavePolicy} className="space-y-4 text-xs">
                <div className="space-y-3 rounded-xl border border-zinc-800 bg-zinc-950/60 p-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-white">Rule Source</span>
                    <span
                      className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                        draftInherit
                          ? 'border border-sky-500/30 bg-sky-500/15 text-sky-300'
                          : 'border border-amber-500/30 bg-amber-500/15 text-amber-300'
                      }`}
                    >
                      {draftInherit ? 'Inherited from Root Folder' : 'Series Override'}
                    </span>
                  </div>

                  <label className="flex cursor-pointer items-center gap-2 rounded-lg border border-zinc-700/80 bg-zinc-900/70 px-3 py-2 text-xs text-zinc-200">
                    <input
                      type="checkbox"
                      checked={draftInherit}
                      onChange={(e) => {
                        const next = e.target.checked;
                        setDraftInherit(next);
                        if (!next) {
                          setDraftPolicy(effectiveDraft.policy);
                          setDraftSpecials(effectiveDraft.specials);
                          setDraftOmnibuses(effectiveDraft.omnibuses);
                        }
                      }}
                      className="h-4 w-4 accent-amber-500"
                    />
                    <span>
                      Inherit from Root Folder &ldquo;{detail.root_folder_name}&rdquo; (
                      <strong className="text-white">
                        {formatMonitoringPolicy(rfPolicy, rfSpecials, rfOmnibuses)}
                      </strong>
                      )
                    </span>
                  </label>

                  {draftInherit ? (
                    <p className="rounded-lg border border-amber-500/20 bg-amber-500/8 px-3 py-2 text-[11px] leading-relaxed text-zinc-300">
                      {describeMonitoringPolicy(rfPolicy, rfSpecials, rfOmnibuses)}
                    </p>
                  ) : (
                    <MonitoringPolicyFields
                      idPrefix="sp-mon"
                      policy={draftPolicy}
                      specials={draftSpecials}
                      omnibuses={draftOmnibuses}
                      onChange={(next) => {
                        setDraftPolicy(next.policy);
                        setDraftSpecials(next.specials);
                        setDraftOmnibuses(next.omnibuses);
                      }}
                    />
                  )}
                </div>

                <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-amber-500/30 bg-amber-500/8 p-3">
                  <input
                    type="checkbox"
                    checked={draftApplyExisting}
                    onChange={(e) => setDraftApplyExisting(e.target.checked)}
                    className="mt-0.5 h-4 w-4 accent-amber-500"
                  />
                  <span>
                    <span className="block font-semibold text-zinc-100">
                      Apply to existing undownloaded issues
                    </span>
                    <span className="mt-0.5 block text-[11px] text-zinc-400">
                      Preview: will monitor {toMonitor} and unmonitor {toUnmonitor} missing issue(s).{' '}
                      {downloadedCount} downloaded/active issue(s) remain untouched.
                    </span>
                  </span>
                </label>

                <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3">
                  <button
                    type="button"
                    onClick={() => setShowPolicyModal(false)}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300"
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    disabled={busy}
                    className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                  >
                    {busy ? 'Saving…' : 'Save Monitoring Rules'}
                  </button>
                </div>
              </form>
            </div>
          </div>
        );
      })()}

      {inspectedIssue && (
        <IssueComicInfoModal
          series={detail}
          issue={inspectedIssue}
          isAdmin={isAdmin}
          onClose={() => setInspectedIssue(null)}
          onUpdated={() => loadSeries(true)}
        />
      )}

      {searchTarget && (
        <ReleaseSearchModal
          initialQuery={searchTarget.query}
          seriesId={detail.id}
          issueId={searchTarget.issueId}
          issueNumber={searchTarget.issueNumber}
          issueType={searchTarget.issueType}
          onClose={() => setSearchTarget(null)}
          onGrabbed={() => void loadSeries(true)}
        />
      )}

      {showSeriesStickyBar && (
        <div className="fixed inset-x-0 bottom-0 z-40 border-t border-amber-500/35 bg-zinc-900/95 shadow-2xl backdrop-blur">
          <div className="flex w-full flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-8">
            <div className="flex items-center gap-2.5 text-xs">
              <span className="rounded-full bg-amber-500 px-2.5 py-0.5 font-mono font-bold text-zinc-950">
                {selectedIssueIds.size}
              </span>
              <span className="font-medium text-white">
                {selectedIssueIds.size === 1 ? 'book selected' : 'books selected'}
              </span>
              <button
                type="button"
                onClick={() => setSelectedIssueIds(new Set())}
                className="cursor-pointer text-zinc-400 underline hover:text-white"
              >
                Clear
              </button>
            </div>
            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleBulkMonitor(true)}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 font-medium text-zinc-100 hover:bg-zinc-700 disabled:opacity-50"
              >
                ★ Monitor
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleBulkMonitor(false)}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 font-medium text-zinc-100 hover:bg-zinc-700 disabled:opacity-50"
              >
                ☆ Unmonitor
              </button>
              <button
                type="button"
                onClick={() => setActiveBulkModal('refresh_books')}
                className="cursor-pointer rounded-lg border border-sky-500/40 bg-sky-500/15 px-3 py-1.5 font-medium text-sky-200 hover:bg-sky-500/25"
              >
                📖 Refresh Books
              </button>
              <button
                type="button"
                onClick={() => setActiveBulkModal('sync_comicinfo')}
                className="cursor-pointer rounded-lg border border-emerald-500/40 bg-emerald-500/15 px-3 py-1.5 font-medium text-emerald-200 hover:bg-emerald-500/25"
              >
                🏷️ Sync ComicInfo
              </button>
              <button
                type="button"
                onClick={() => setActiveBulkModal('rename')}
                className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/15 px-3 py-1.5 font-medium text-amber-200 hover:bg-amber-500/25"
              >
                ✏️ Rename
              </button>
              <button
                type="button"
                onClick={() => setActiveBulkModal('convert')}
                className="cursor-pointer rounded-lg border border-purple-500/40 bg-purple-500/15 px-3 py-1.5 font-medium text-purple-200 hover:bg-purple-500/25"
              >
                📦 Convert to CBZ
              </button>
              {(() => {
                const selectedWithFiles = detail.issues.filter(
                  (i) => selectedIssueIds.has(i.id) && Boolean(i.file),
                );
                return (
                  <button
                    type="button"
                    disabled={busy || selectedWithFiles.length === 0}
                    onClick={() => setDeleteIssueModal({ mode: 'bulk', issues: selectedWithFiles })}
                    className="cursor-pointer rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-1.5 font-medium text-red-300 hover:bg-red-500/20 disabled:cursor-not-allowed disabled:opacity-45"
                  >
                    🗑️ Delete Files ({selectedWithFiles.length})
                  </button>
                );
              })()}
            </div>
          </div>
        </div>
      )}

      {/* Edit Series Title Modal */}
      {showTitleModal && (() => {
        const providerTitle = detail.provider_title || detail.title;
        const effectiveTitle = draftCustomTitle.trim() || providerTitle;
        const suggestedTitle = suggestCleanSeriesTitle(providerTitle);
        const targetFolderPreview = formatSeriesFolderPreview(
          seriesFolderTemplate,
          {
            title: effectiveTitle,
            publisher: detail.publisher,
            start_year: detail.start_year,
          },
          { emptyFallback: detail.folder_name },
        );
        const submitLabel = busy
          ? 'Saving…'
          : renameOnSave && syncComicInfoOnSave
            ? 'Save, Rename & Sync'
            : renameOnSave
              ? 'Save & Rename Now'
              : syncComicInfoOnSave
                ? 'Save & Sync ComicInfo'
                : 'Save Title';
        return (
          <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
            <div
              role="dialog"
              aria-modal="true"
              className="w-full max-w-lg space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
            >
              <div className="flex items-start justify-between gap-3">
                <div>
                  <h2 className="text-base font-semibold text-white">Edit Series Title</h2>
                  <p className="mt-0.5 text-xs text-zinc-400">
                    Override the display, folder/file naming, and ComicInfo.xml{' '}
                    <code className="text-zinc-300">&lt;Series&gt;</code> title without losing
                    provider sync.
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setShowTitleModal(false)}
                  className="cursor-pointer text-xs text-zinc-400 hover:text-white"
                >
                  Close ✕
                </button>
              </div>

              <form onSubmit={handleSaveCustomTitle} className="space-y-4 text-xs">
                {titleModalNotice && (
                  <div className="rounded-lg border border-emerald-500/35 bg-emerald-500/10 px-3 py-2 text-[11px] text-emerald-200">
                    {titleModalNotice}
                  </div>
                )}
                {titleModalError && (
                  <div
                    role="alert"
                    className="rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-[11px] text-red-300"
                  >
                    {titleModalError}
                  </div>
                )}
                <div>
                  <div className="mb-1 flex items-center justify-between">
                    <span className="font-medium text-zinc-400">
                      Provider Title ({detail.primary_metadata_provider})
                    </span>
                    <span className="text-[11px] text-zinc-500">Read-only · preserved on refresh</span>
                  </div>
                  <div className="rounded-lg border border-zinc-800 bg-zinc-950/70 px-3 py-2 font-mono text-xs text-zinc-400">
                    {providerTitle}
                  </div>
                </div>

                <div>
                  <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
                    <label htmlFor="edit-custom-title" className="font-medium text-zinc-300">
                      Custom Title
                    </label>
                    <div className="flex items-center gap-2">
                      {suggestedTitle &&
                        suggestedTitle !== providerTitle &&
                        draftCustomTitle.trim() !== suggestedTitle && (
                          <button
                            type="button"
                            onClick={() => setDraftCustomTitle(suggestedTitle)}
                            className="cursor-pointer rounded-md border border-amber-500/35 bg-amber-500/10 px-2 py-0.5 text-[11px] font-medium text-amber-300 hover:bg-amber-500/20"
                          >
                            ✨ Suggest clean
                          </button>
                        )}
                      {draftCustomTitle.trim() !== '' && (
                        <button
                          type="button"
                          onClick={() => setDraftCustomTitle('')}
                          className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[11px] font-medium text-zinc-300 hover:bg-zinc-700"
                        >
                          Reset to provider
                        </button>
                      )}
                    </div>
                  </div>
                  <input
                    id="edit-custom-title"
                    type="text"
                    maxLength={200}
                    value={draftCustomTitle}
                    placeholder={providerTitle}
                    onChange={(e) => setDraftCustomTitle(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white focus:border-amber-500 focus:outline-none"
                  />
                  <p className="mt-1 text-[11px] text-zinc-500">
                    Leave empty to fall back to the provider title. Search &amp; RSS matching keep
                    recognizing both titles plus any custom search aliases.
                  </p>
                </div>

                <div className="space-y-1.5 rounded-xl border border-zinc-800 bg-zinc-950/70 p-3">
                  <div className="text-[11px] font-semibold uppercase tracking-wide text-zinc-400">
                    Live Preview
                  </div>
                  <div className="flex flex-col gap-0.5 sm:flex-row sm:items-center sm:justify-between">
                    <span className="text-[11px] text-zinc-500">Target Series Folder</span>
                    <span className="break-all font-mono text-[11px] text-zinc-200">
                      {targetFolderPreview}
                    </span>
                  </div>
                  <div className="flex flex-col gap-0.5 sm:flex-row sm:items-center sm:justify-between">
                    <span className="text-[11px] text-zinc-500">ComicInfo.xml</span>
                    <span className="break-all font-mono text-[11px] text-amber-300">
                      {`<Series>${effectiveTitle}</Series>`}
                    </span>
                  </div>
                </div>

                <div className="space-y-2.5 rounded-xl border border-zinc-800 bg-zinc-950/60 p-3.5">
                  <div className="text-[11px] font-semibold uppercase tracking-wide text-zinc-400">
                    Optional Immediate Disk Actions
                  </div>
                  <label className="flex cursor-pointer items-start gap-2.5 text-xs text-zinc-200">
                    <input
                      type="checkbox"
                      checked={renameOnSave}
                      onChange={(e) => setRenameOnSave(e.target.checked)}
                      className="mt-0.5 h-4 w-4 shrink-0 cursor-pointer accent-amber-500"
                    />
                    <span>
                      <strong className="block text-white">Rename series folder &amp; files now</strong>
                      <span className="text-[11px] text-zinc-400">
                        Updates folder and CBZ filenames on disk without modifying archive hashes.
                      </span>
                    </span>
                  </label>

                  <label className="flex cursor-pointer items-start gap-2.5 text-xs text-zinc-200">
                    <input
                      type="checkbox"
                      checked={syncComicInfoOnSave}
                      onChange={(e) => setSyncComicInfoOnSave(e.target.checked)}
                      className="mt-0.5 h-4 w-4 shrink-0 cursor-pointer accent-amber-500"
                    />
                    <span>
                      <strong className="block text-white">Re-sync ComicInfo.xml now</strong>
                      <span className="text-[11px] text-zinc-400">
                        Rewrites embedded <code className="text-zinc-300">&lt;Series&gt;</code> in
                        existing CBZ files (hardlink-safe atomic rewrite, updates archive hash).
                      </span>
                    </span>
                  </label>

                  {renameOnSave && syncComicInfoOnSave && (
                    <div
                      role="alert"
                      className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-2.5 text-[11px] leading-relaxed text-amber-200"
                    >
                      <strong className="font-semibold text-amber-300">
                        ⚠️ Komga / Kavita reading history tip:
                      </strong>{' '}
                      running both Rename and ComicInfo sync in one step changes both file paths and
                      CBZ hashes at the same time, which can cause Komga to treat albums as new and
                      reset reading progress. To preserve history, run one step now, let Komga scan,
                      then run the second step.
                    </div>
                  )}
                </div>

                <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => setShowTitleModal(false)}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300 hover:bg-zinc-800"
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    disabled={busy}
                    className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                  >
                    {submitLabel}
                  </button>
                </div>
              </form>
            </div>
          </div>
        );
      })()}

      {/* Confirm Remove Series Modal */}
      {showDeleteSeriesModal && (() => {
        const fallbackFiles = detail.issues.flatMap((i) => getIssueFiles(i));
        const trackedFileCount = detail.tracked_file_count ?? fallbackFiles.length;
        const totalBytes =
          detail.tracked_file_bytes ??
          fallbackFiles.reduce((acc, f) => acc + (f.size_bytes ?? 0), 0);
        const targetPath = `${detail.root_folder_path}/${detail.folder_name}`;
        return (
          <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
            <div
              role="dialog"
              aria-modal="true"
              className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
            >
              <div className="flex items-start justify-between gap-3">
                <h2 className="text-base font-semibold text-white">
                  Remove &ldquo;{detail.title}&rdquo; from Library
                </h2>
                <button
                  type="button"
                  onClick={() => setShowDeleteSeriesModal(false)}
                  className="cursor-pointer text-xs text-zinc-400 hover:text-white"
                >
                  Close ✕
                </button>
              </div>
              <p className="text-xs text-zinc-400">
                This removes the series, its issue list, and file records from Guttarr&rsquo;s database.
              </p>

              <div
                className={`space-y-2.5 rounded-xl border p-3.5 transition ${
                  deleteSeriesFiles
                    ? 'border-red-500/45 bg-red-500/10'
                    : 'border-zinc-700/80 bg-zinc-950/70'
                }`}
              >
                <label className="flex cursor-pointer items-start gap-2.5 text-xs font-semibold text-white">
                  <input
                    type="checkbox"
                    checked={deleteSeriesFiles}
                    onChange={(e) => setDeleteSeriesFiles(e.target.checked)}
                    className="mt-0.5 h-4 w-4 shrink-0 cursor-pointer accent-red-500"
                  />
                  <span>Also delete series folder and files from disk</span>
                </label>
                <div className="break-all rounded-lg border border-zinc-800 bg-zinc-950 px-2.5 py-2 font-mono text-[11px] text-zinc-200">
                  {targetPath}
                </div>
                <p className={`text-[11px] ${deleteSeriesFiles ? 'text-red-300' : 'text-zinc-400'}`}>
                  {deleteSeriesFiles
                    ? `⚠️ ${trackedFileCount} tracked file(s) (${formatBytes(totalBytes)}) and the series folder will be permanently deleted from disk.`
                    : `${trackedFileCount} tracked file(s) (${formatBytes(totalBytes)}) on disk will remain untouched unless checked.`}
                </p>
                <p className="text-[11px] text-zinc-500">
                  Hardlink-safe: unlinking hardlinked files leaves seeded torrent copies untouched.
                </p>
              </div>

              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3 text-xs">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => setShowDeleteSeriesModal(false)}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300 hover:bg-zinc-800"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleConfirmDeleteSeries()}
                  className={`cursor-pointer rounded-lg px-4 py-2 font-semibold disabled:opacity-50 ${
                    deleteSeriesFiles
                      ? 'bg-red-600 text-white hover:bg-red-500'
                      : 'border border-red-500/40 bg-red-500/10 text-red-300 hover:bg-red-500/20'
                  }`}
                >
                  {busy
                    ? 'Removing…'
                    : deleteSeriesFiles
                      ? 'Remove & Delete Files'
                      : 'Remove from Library'}
                </button>
              </div>
            </div>
          </div>
        );
      })()}

      {/* Confirm Unmatch File Modal */}
      {unmatchTarget && (() => {
        const remainingCount = Math.max(0, getIssueFiles(unmatchTarget.issue).length - 1);
        return (
          <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
            <div
              role="dialog"
              aria-modal="true"
              className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
            >
              <div className="flex items-start justify-between gap-3">
                <div>
                  <h2 className="text-base font-semibold text-white">
                    Unmatch File from Issue #{unmatchTarget.issue.number}
                  </h2>
                  {unmatchTarget.issue.title && (
                    <p className="mt-0.5 text-xs text-zinc-400">{unmatchTarget.issue.title}</p>
                  )}
                </div>
                <button
                  type="button"
                  onClick={() => {
                    setUnmatchError(null);
                    setUnmatchTarget(null);
                  }}
                  className="cursor-pointer text-xs text-zinc-400 hover:text-white"
                >
                  Close ✕
                </button>
              </div>

              <div className="rounded-xl border border-zinc-800 bg-zinc-950 p-3">
                <div className="break-all font-mono text-xs text-zinc-100">
                  {unmatchTarget.file.relative_path}
                </div>
                <div className="mt-1 font-mono text-[11px] text-zinc-400">
                  {unmatchTarget.file.format.toUpperCase()} ·{' '}
                  {formatBytes(unmatchTarget.file.size_bytes)}
                </div>
              </div>

              <p className="text-xs leading-relaxed text-zinc-400">
                The file will <strong className="text-white">stay on disk</strong> and appear under{' '}
                <strong className="text-amber-300">Unmatched Files on Disk</strong> so you can
                reassign it to another issue or delete it.{' '}
                {remainingCount > 0 ? (
                  <>
                    Issue{' '}
                    <span className="font-mono text-zinc-200">#{unmatchTarget.issue.number}</span>{' '}
                    will remain <span className="font-mono text-zinc-200">downloaded</span> because{' '}
                    {remainingCount} other attached file{remainingCount > 1 ? 's' : ''} will stay
                    linked.
                  </>
                ) : (
                  <>
                    Issue{' '}
                    <span className="font-mono text-zinc-200">#{unmatchTarget.issue.number}</span>{' '}
                    will reset to{' '}
                    <span className="font-mono text-zinc-200">
                      {unmatchTarget.issue.monitored ? 'wanted' : 'unmonitored'}
                    </span>
                    .
                  </>
                )}
              </p>

              {unmatchError && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {unmatchError}
                </p>
              )}

              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3 text-xs">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    setUnmatchError(null);
                    setUnmatchTarget(null);
                  }}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300 hover:bg-zinc-800"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={async () => {
                    const target = unmatchTarget;
                    setBusy(true);
                    setUnmatchError(null);
                    setError(null);
                    setMessage(null);
                    try {
                      await api.unmatchBookFile(target.file.id);
                      setUnmatchTarget(null);
                      setMessage(
                        `Detached "${target.file.relative_path}" from #${target.issue.number}. File remains on disk under Unmatched Files.`,
                      );
                      await loadSeries(true);
                      if (bulkMode) await loadBulkFileIndicators();
                    } catch (err) {
                      setUnmatchError(err instanceof Error ? err.message : 'Failed to unmatch file');
                    } finally {
                      setBusy(false);
                    }
                  }}
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
                >
                  {busy ? 'Unmatching…' : 'Unmatch File'}
                </button>
              </div>
            </div>
          </div>
        );
      })()}

      {/* Confirm Delete Issue File(s) Modal (Single or Bulk) */}
      {deleteIssueModal && (() => {
        const targets = deleteIssueModal.issues.filter((i) => getIssueFiles(i).length > 0);
        const allFiles = targets.flatMap((t) => getIssueFiles(t));
        const isBulk = targets.length > 1;
        const multipleFiles = allFiles.length > 1;
        const monCount = targets.filter((i) => i.monitored).length;
        const unmonCount = targets.length - monCount;
        return (
          <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
            <div
              role="dialog"
              aria-modal="true"
              className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
            >
              <div className="flex items-start justify-between gap-3">
                <h2 className="text-base font-semibold text-white">
                  {isBulk
                    ? `Delete ${allFiles.length} Files from Disk?`
                    : `Delete ${multipleFiles ? `${allFiles.length} Files` : 'File'} for #${targets[0]?.number ?? ''}${targets[0]?.title ? ` — ${targets[0].title}` : ''}?`}
                </h2>
                <button
                  type="button"
                  onClick={() => setDeleteIssueModal(null)}
                  className="cursor-pointer text-xs text-zinc-400 hover:text-white"
                >
                  Close ✕
                </button>
              </div>
              <p className="text-xs text-zinc-400">
                {multipleFiles
                  ? 'The following comic archives will be permanently deleted from the series folder:'
                  : 'This comic archive will be permanently deleted from the series folder:'}
              </p>

              <div className="max-h-48 space-y-1.5 overflow-y-auto rounded-xl border border-zinc-800 bg-zinc-950 p-3">
                {allFiles.map((f) => (
                  <div
                    key={f.id}
                    className="flex items-center justify-between gap-3 border-b border-zinc-900 pb-1.5 text-[11px] last:border-b-0 last:pb-0"
                  >
                    <span className="break-all font-mono text-zinc-200">
                      {f.relative_path}
                    </span>
                    <span className="shrink-0 font-mono text-zinc-500">
                      {formatBytes(f.size_bytes ?? 0)}
                    </span>
                  </div>
                ))}
              </div>

              <div className="space-y-1.5 rounded-xl border border-red-500/35 bg-red-500/8 p-3 text-[11px]">
                <p className="text-red-300">
                  {!isBulk
                    ? targets[0]?.monitored
                      ? 'Issue status will reset to Wanted so you can immediately search & re-download.'
                      : 'Issue is not monitored — status will reset to Unmonitored.'
                    : `After deletion: ${monCount} issue(s) will reset to Wanted, ${unmonCount} to Unmonitored.`}
                </p>
                <p className="text-zinc-400">
                  Hardlink-safe: unlinking removes only the library copy and never touches seeded torrents.
                </p>
              </div>

              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3 text-xs">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => setDeleteIssueModal(null)}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300 hover:bg-zinc-800"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={busy || allFiles.length === 0}
                  onClick={() => void handleConfirmDeleteIssueFiles()}
                  className="cursor-pointer rounded-lg bg-red-600 px-4 py-2 font-semibold text-white hover:bg-red-500 disabled:opacity-50"
                >
                  {busy
                    ? 'Deleting…'
                    : multipleFiles
                      ? `Delete ${allFiles.length} Files`
                      : 'Delete File'}
                </button>
              </div>
            </div>
          </div>
        );
      })()}

      {activeBulkModal && (
        <BulkActionModal
          action={activeBulkModal}
          issueIds={Array.from(selectedIssueIds)}
          onClose={() => setActiveBulkModal(null)}
          onStarted={(res) => {
            setActiveBulkModal(null);
            setMessage(
              `Started bulk job (${res.total} item(s) queued, ${res.skipped} skipped). Track progress in the bottom-right toast.`,
            );
          }}
        />
      )}
    </div>
  );
}
