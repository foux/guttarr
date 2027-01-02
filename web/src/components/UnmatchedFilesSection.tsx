import { useMemo, useState } from 'react';
import {
  api,
  formatBytes,
  type BookFile,
  type Issue,
  type SeriesDetail,
} from '../lib/api';

interface UnmatchedFilesSectionProps {
  series: SeriesDetail;
  isAdmin: boolean;
  recycleBinEnabled: boolean;
  recycleBinPath: string;
  onChanged: (message: string) => Promise<void>;
  onError: (err: string) => void;
}

function getIssueAttachedFiles(iss?: Issue): BookFile[] {
  if (!iss) return [];
  if (iss.files && iss.files.length > 0) return iss.files;
  return iss.file ? [iss.file] : [];
}

function suggestInitialIssueId(file: BookFile, issues: Issue[]): string {
  const numMatch = file.relative_path.match(/(?:^|[\s._\-#(])(?:tome|t|vol|v|#)?[\s._]*0*(\d{1,3}(?:\.\d{1,2})?)(?:[\s._\-)]|\.|$)/i);
  if (!numMatch?.[1]) return '';
  const want = numMatch[1].replace(/^0+/, '') || '0';
  const exact = issues.find(
    (i) => (i.number.trim().replace(/^#?0+/, '') || '0').toLowerCase() === want.toLowerCase(),
  );
  if (exact) return exact.id;
  const prefix = issues.find((i) => {
    const cleaned = i.number.trim().replace(/^#?0+/, '').toLowerCase();
    return cleaned.startsWith(`${want.toLowerCase()} `);
  });
  return prefix ? prefix.id : '';
}

export function UnmatchedFilesSection({
  series,
  isAdmin,
  recycleBinEnabled,
  recycleBinPath,
  onChanged,
  onError,
}: UnmatchedFilesSectionProps) {
  const unmatchedFiles = series.unmatched_files ?? [];
  const [filterQuery, setFilterQuery] = useState('');
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [submitting, setSubmitting] = useState(false);

  // Match modal state
  const [matchFile, setMatchFile] = useState<BookFile | null>(null);
  const [issueSearch, setIssueSearch] = useState('');
  const [targetIssueId, setTargetIssueId] = useState('');
  const [replaceExisting, setReplaceExisting] = useState(false);
  const [renameAndSync, setRenameAndSync] = useState(false);
  const [modalError, setModalError] = useState<string | null>(null);

  // Delete modal state
  const [deleteTargets, setDeleteTargets] = useState<BookFile[] | null>(null);
  const [deleteModalError, setDeleteModalError] = useState<string | null>(null);

  const visibleFiles = useMemo(() => {
    const q = filterQuery.trim().toLowerCase();
    if (!q) return unmatchedFiles;
    return unmatchedFiles.filter((f) => f.relative_path.toLowerCase().includes(q));
  }, [unmatchedFiles, filterQuery]);

  const validSelectedIds = useMemo(() => {
    const present = new Set(unmatchedFiles.map((f) => f.id));
    return Array.from(selectedIds).filter((id) => present.has(id));
  }, [selectedIds, unmatchedFiles]);

  const allVisibleSelected =
    visibleFiles.length > 0 && visibleFiles.every((f) => selectedIds.has(f.id));

  const totalBytes = useMemo(
    () => unmatchedFiles.reduce((acc, f) => acc + (f.size_bytes ?? 0), 0),
    [unmatchedFiles],
  );

  const filteredIssues = useMemo(() => {
    const q = issueSearch.trim().toLowerCase();
    if (!q) return series.issues;
    return series.issues.filter(
      (i) =>
        i.number.toLowerCase().includes(q) ||
        i.title.toLowerCase().includes(q) ||
        i.issue_type.toLowerCase().includes(q),
    );
  }, [series.issues, issueSearch]);

  const regularIssues = useMemo(
    () =>
      filteredIssues.filter(
        (i) => i.issue_type === 'volume' || i.issue_type === 'issue' || i.issue_type === 'oneshot',
      ),
    [filteredIssues],
  );
  const extraIssues = useMemo(
    () => filteredIssues.filter((i) => i.issue_type === 'special' || i.issue_type === 'omnibus'),
    [filteredIssues],
  );

  if (unmatchedFiles.length === 0) {
    return null;
  }

  function toggleSelected(id: string) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function toggleSelectAllVisible(checked: boolean) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      for (const f of visibleFiles) {
        if (checked) next.add(f.id);
        else next.delete(f.id);
      }
      return next;
    });
  }

  function openMatchModal(file: BookFile) {
    setMatchFile(file);
    setIssueSearch('');
    setTargetIssueId(suggestInitialIssueId(file, series.issues));
    setReplaceExisting(false);
    setRenameAndSync(false); // Explicitly unchecked by default (Komga / BookOrbit safe).
    setModalError(null);
  }

  async function handleConfirmMatch() {
    if (!matchFile || !targetIssueId) return;
    setSubmitting(true);
    setModalError(null);
    try {
      const res = await api.matchBookFile(matchFile.id, {
        issue_id: targetIssueId,
        replace_existing: replaceExisting,
        rename_and_sync: renameAndSync,
      });
      setSelectedIds((prev) => {
        const next = new Set(prev);
        next.delete(matchFile.id);
        return next;
      });
      setMatchFile(null);

      const parts = [
        `Matched "${res.book_file.relative_path}" to #${res.issue.number}${res.issue.title ? ` (${res.issue.title})` : ''}.`,
      ];
      if (res.replaced_count > 0) {
        parts.push(
          recycleBinEnabled
            ? `Replaced ${res.replaced_count} existing file(s) (moved to Recycle Bin).`
            : `Replaced ${res.replaced_count} existing file(s).`,
        );
      }
      if (res.renamed) parts.push('Renamed.');
      if (res.comicinfo_synced) parts.push('ComicInfo.xml synced.');
      if (res.warnings && res.warnings.length > 0) {
        parts.push(`Warnings: ${res.warnings.join('; ')}`);
      }
      await onChanged(parts.join(' '));
    } catch (err) {
      setModalError(err instanceof Error ? err.message : 'Failed to match file');
    } finally {
      setSubmitting(false);
    }
  }

  function openDeleteModal(targets: BookFile[]) {
    setDeleteModalError(null);
    setDeleteTargets(targets);
  }

  async function handleConfirmDelete() {
    if (!deleteTargets || deleteTargets.length === 0) return;
    setSubmitting(true);
    setDeleteModalError(null);
    try {
      if (deleteTargets.length === 1) {
        const target = deleteTargets[0];
        await api.deleteUnmatchedBookFile(target.id);
        setSelectedIds((prev) => {
          const next = new Set(prev);
          next.delete(target.id);
          return next;
        });
        setDeleteTargets(null);
        await onChanged(
          recycleBinEnabled
            ? `Moved unmatched file "${target.relative_path}" to Recycle Bin.`
            : `Deleted unmatched file "${target.relative_path}" from disk.`,
        );
      } else {
        const ids = deleteTargets.map((f) => f.id);
        const res = await api.bulkDeleteUnmatchedBookFiles(ids);
        setSelectedIds((prev) => {
          const next = new Set(prev);
          for (const id of ids) next.delete(id);
          return next;
        });
        setDeleteTargets(null);
        if (res.errors && res.errors.length > 0) {
          await onChanged(`Deleted ${res.deleted} unmatched file(s).`);
          onError(
            `Deleted ${res.deleted} file(s) with ${res.errors.length} error(s): ${res.errors.slice(0, 3).join('; ')}`,
          );
        } else {
          await onChanged(
            recycleBinEnabled
              ? `Moved ${res.deleted} unmatched file(s) to Recycle Bin.`
              : `Deleted ${res.deleted} unmatched file(s) from disk.`,
          );
        }
      }
    } catch (err) {
      setDeleteModalError(err instanceof Error ? err.message : 'Failed to delete unmatched file(s)');
    } finally {
      setSubmitting(false);
    }
  }

  const chosenIssue = matchFile ? series.issues.find((i) => i.id === targetIssueId) : undefined;
  const existingIssueFiles = getIssueAttachedFiles(chosenIssue);
  const hasConflict = existingIssueFiles.length > 0;
  const canConfirmMatch = Boolean(chosenIssue && (!hasConflict || replaceExisting) && !submitting);

  const renderIssuePickerGroup = (label: string, items: Issue[]) => {
    if (items.length === 0) return null;
    return (
      <div>
        <div className="sticky top-0 z-10 border-b border-zinc-800 bg-zinc-900 px-3 py-1.5 text-[10px] font-bold uppercase tracking-wider text-zinc-400">
          {label}
        </div>
        {items.map((iss) => {
          const selected = targetIssueId === iss.id;
          const attachedFiles = getIssueAttachedFiles(iss);
          return (
            <label
              key={iss.id}
              className={`flex cursor-pointer items-center justify-between gap-3 border-b border-zinc-800/60 px-3 py-2 text-xs last:border-b-0 ${
                selected ? 'bg-amber-500/15' : 'hover:bg-zinc-900/70'
              }`}
            >
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <input
                  type="radio"
                  name="match-target-issue"
                  checked={selected}
                  onChange={() => {
                    setTargetIssueId(iss.id);
                    setReplaceExisting(false);
                    setModalError(null);
                  }}
                  className="h-3.5 w-3.5 shrink-0 cursor-pointer accent-amber-500"
                />
                <div className="min-w-0">
                  <div className="truncate font-medium text-white">
                    <span className="font-mono font-semibold">#{iss.number}</span>
                    {iss.title ? ` · ${iss.title}` : ''}
                  </div>
                  {attachedFiles.length > 0 && (
                    <div className="truncate font-mono text-[10px] text-zinc-400">
                      Current:{' '}
                      {attachedFiles
                        .map((af) => `${af.relative_path} (${formatBytes(af.size_bytes)})`)
                        .join(', ')}
                    </div>
                  )}
                </div>
              </div>
              {attachedFiles.length > 0 ? (
                <span className="shrink-0 rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 text-[10px] font-semibold text-amber-300">
                  {attachedFiles.length > 1 ? `${attachedFiles.length} files` : 'Has file'}
                </span>
              ) : (
                <span
                  className={`shrink-0 rounded-full px-2 py-0.5 font-mono text-[10px] capitalize ${
                    iss.status === 'wanted'
                      ? 'bg-sky-500/15 text-sky-300'
                      : 'bg-zinc-800 text-zinc-400'
                  }`}
                >
                  {iss.status}
                </span>
              )}
            </label>
          );
        })}
      </div>
    );
  };

  return (
    <div
      id="unmatched-files-section"
      className="overflow-hidden rounded-2xl border border-amber-500/35 bg-zinc-900/75"
    >
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-amber-500/25 bg-amber-500/8 px-4 py-3 text-xs">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="font-semibold text-amber-300">⚠ Unmatched Files on Disk</h2>
          <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 font-mono text-[11px] font-semibold text-amber-200">
            {unmatchedFiles.length}
          </span>
          <span className="font-mono text-[11px] text-zinc-400">{formatBytes(totalBytes)}</span>
        </div>
        {(unmatchedFiles.length >= 4 || filterQuery.length > 0) && (
          <input
            type="search"
            aria-label="Filter unmatched files"
            value={filterQuery}
            onChange={(e) => setFilterQuery(e.target.value)}
            placeholder="Filter filenames…"
            className="w-48 rounded-lg border border-zinc-700 bg-zinc-950 px-2.5 py-1 text-xs text-white focus:border-amber-500 focus:outline-none"
          />
        )}
      </div>

      {/* Bulk action strip */}
      {isAdmin && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 bg-zinc-950/50 px-4 py-2 text-xs">
          <label className="flex cursor-pointer items-center gap-2 text-zinc-300">
            <input
              type="checkbox"
              aria-label="Select all unmatched files"
              checked={allVisibleSelected}
              onChange={(e) => toggleSelectAllVisible(e.target.checked)}
              className="h-4 w-4 cursor-pointer accent-amber-500"
            />
            <span>Select all ({visibleFiles.length})</span>
          </label>
          <div className="flex flex-wrap items-center gap-2">
            {validSelectedIds.length > 0 ? (
              <>
                <span className="font-medium text-amber-300">
                  {validSelectedIds.length} selected
                </span>
                <button
                  type="button"
                  disabled={submitting}
                  onClick={() =>
                    openDeleteModal(
                      unmatchedFiles.filter((f) => validSelectedIds.includes(f.id)),
                    )
                  }
                  className="cursor-pointer rounded-lg border border-red-500/40 bg-red-500/10 px-2.5 py-1 text-xs font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50"
                >
                  🗑️ Delete Selected ({validSelectedIds.length})
                </button>
              </>
            ) : (
              <span className="text-[11px] text-zinc-500">
                Archives found in this folder that could not be auto-matched to an issue.
              </span>
            )}
          </div>
        </div>
      )}

      {/* Desktop Table */}
      <div className="hidden overflow-x-auto sm:block">
        <table className="w-full text-left text-xs">
          <thead className="border-b border-zinc-800 text-zinc-400">
            <tr>
              {isAdmin && <th className="w-10 px-4 py-2.5">Sel</th>}
              <th className="px-3 py-2.5">File Path (Relative)</th>
              <th className="px-3 py-2.5">Format &amp; Size</th>
              {isAdmin && <th className="px-4 py-2.5 text-right">Actions</th>}
            </tr>
          </thead>
          <tbody className="divide-y divide-zinc-800">
            {visibleFiles.map((f) => {
              const checked = selectedIds.has(f.id);
              return (
                <tr key={f.id} className={checked ? 'bg-amber-500/10' : ''}>
                  {isAdmin && (
                    <td className="px-4 py-2.5">
                      <input
                        type="checkbox"
                        aria-label={`Select unmatched file ${f.relative_path}`}
                        checked={checked}
                        onChange={() => toggleSelected(f.id)}
                        className="h-4 w-4 cursor-pointer accent-amber-500"
                      />
                    </td>
                  )}
                  <td className="break-all px-3 py-2.5 font-mono text-zinc-100">
                    {f.relative_path}
                  </td>
                  <td className="whitespace-nowrap px-3 py-2.5">
                    <span className="rounded-full bg-zinc-800 px-2.5 py-0.5 font-mono text-zinc-300">
                      {f.format.toUpperCase()} · {formatBytes(f.size_bytes)}
                      {f.page_count && f.page_count > 0 ? ` · ${f.page_count}p` : ''}
                    </span>
                  </td>
                  {isAdmin && (
                    <td className="whitespace-nowrap px-4 py-2.5 text-right">
                      <div className="inline-flex items-center gap-1.5">
                        <button
                          type="button"
                          disabled={submitting}
                          onClick={() => openMatchModal(f)}
                          className="cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-amber-300 hover:bg-amber-500/20 disabled:opacity-50"
                        >
                          🔗 Match to Issue
                        </button>
                        <button
                          type="button"
                          disabled={submitting}
                          aria-label={`Delete unmatched file ${f.relative_path}`}
                          onClick={() => openDeleteModal([f])}
                          className="cursor-pointer rounded-lg border border-red-500/40 px-2.5 py-1 text-xs font-medium text-red-400 hover:bg-red-500/10 disabled:opacity-50"
                        >
                          🗑️ Delete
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

      {/* Mobile Stacked Cards */}
      <div className="space-y-2 p-3 sm:hidden">
        {visibleFiles.map((f) => {
          const checked = selectedIds.has(f.id);
          return (
            <div
              key={`mob-${f.id}`}
              className={`space-y-2 rounded-xl border p-3 text-xs ${
                checked
                  ? 'border-amber-500/40 bg-amber-500/10'
                  : 'border-zinc-800 bg-zinc-950/60'
              }`}
            >
              <div className="flex items-start gap-2.5">
                {isAdmin && (
                  <input
                    type="checkbox"
                    aria-label={`Select ${f.relative_path}`}
                    checked={checked}
                    onChange={() => toggleSelected(f.id)}
                    className="mt-0.5 h-4 w-4 shrink-0 cursor-pointer accent-amber-500"
                  />
                )}
                <div className="min-w-0 flex-1">
                  <div className="break-all font-mono text-zinc-100">{f.relative_path}</div>
                  <div className="mt-1">
                    <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[11px] text-zinc-300">
                      {f.format.toUpperCase()} · {formatBytes(f.size_bytes)}
                    </span>
                  </div>
                </div>
              </div>
              {isAdmin && (
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    disabled={submitting}
                    onClick={() => openMatchModal(f)}
                    className="flex-1 cursor-pointer rounded-lg border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs font-medium text-amber-300 hover:bg-amber-500/20 disabled:opacity-50"
                  >
                    🔗 Match to Issue
                  </button>
                  <button
                    type="button"
                    disabled={submitting}
                    onClick={() => openDeleteModal([f])}
                    className="cursor-pointer rounded-lg border border-red-500/40 px-2.5 py-1.5 text-xs font-medium text-red-400 hover:bg-red-500/10 disabled:opacity-50"
                  >
                    🗑️ Delete
                  </button>
                </div>
              )}
            </div>
          );
        })}
      </div>

      {/* Match File to Issue Modal */}
      {matchFile && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4">
          <div
            role="dialog"
            aria-modal="true"
            aria-labelledby="match-file-modal-title"
            className="flex max-h-[88vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900 shadow-2xl"
          >
            <div className="flex items-start justify-between gap-3 border-b border-zinc-800 px-5 py-4">
              <div>
                <h3 id="match-file-modal-title" className="text-base font-semibold text-white">
                  Match File to Issue
                </h3>
                <p className="mt-0.5 text-xs text-zinc-400">
                  Assign this file to an issue in <strong className="text-white">{series.title}</strong>.
                </p>
              </div>
              <button
                type="button"
                onClick={() => setMatchFile(null)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <div className="flex-1 space-y-3 overflow-y-auto px-5 py-4 text-xs">
              <div className="rounded-xl border border-zinc-800 bg-zinc-950 p-3">
                <div className="text-[10px] font-bold uppercase tracking-wider text-zinc-500">
                  Unmatched File
                </div>
                <div className="mt-1 break-all font-mono text-zinc-100">
                  {matchFile.relative_path}
                </div>
                <div className="mt-1 font-mono text-[11px] text-zinc-400">
                  {matchFile.format.toUpperCase()} · {formatBytes(matchFile.size_bytes)}
                  {matchFile.page_count && matchFile.page_count > 0
                    ? ` · ${matchFile.page_count} pages`
                    : ''}
                </div>
              </div>

              <input
                type="search"
                aria-label="Filter target issues"
                value={issueSearch}
                onChange={(e) => setIssueSearch(e.target.value)}
                placeholder="Filter issues by number or title (e.g. 32, HS, Intégrale)…"
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-white focus:border-amber-500 focus:outline-none"
              />

              <div className="max-h-56 overflow-y-auto rounded-xl border border-zinc-800 bg-zinc-950">
                {renderIssuePickerGroup('Volumes / Issues', regularIssues)}
                {renderIssuePickerGroup('Specials & Omnibuses (HS / Intégrales)', extraIssues)}
                {filteredIssues.length === 0 && (
                  <p className="p-4 text-center text-zinc-500">
                    No issues match &ldquo;{issueSearch}&rdquo;.
                  </p>
                )}
              </div>

              {hasConflict && chosenIssue && (
                <div className="space-y-2 rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-amber-200">
                  <div className="font-semibold">
                    ⚠ Issue #{chosenIssue.number} already has {existingIssueFiles.length} file
                    {existingIssueFiles.length > 1 ? 's' : ''} on disk
                  </div>
                  <div className="space-y-1 text-[11px]">
                    <div className="space-y-0.5">
                      <div className="text-amber-300/90">
                        Existing ({existingIssueFiles.length}):
                      </div>
                      <ul className="space-y-0.5 pl-3">
                        {existingIssueFiles.map((ef) => (
                          <li key={ef.id} className="break-all">
                            <span className="font-mono text-white">{ef.relative_path}</span> (
                            {formatBytes(ef.size_bytes)})
                          </li>
                        ))}
                      </ul>
                    </div>
                    <div className="break-all pt-0.5">
                      Incoming:{' '}
                      <span className="font-mono text-white">{matchFile.relative_path}</span> (
                      {formatBytes(matchFile.size_bytes)})
                    </div>
                  </div>
                  <label className="flex cursor-pointer items-center gap-2 pt-1 font-semibold text-white">
                    <input
                      type="checkbox"
                      checked={replaceExisting}
                      onChange={(e) => setReplaceExisting(e.target.checked)}
                      className="h-4 w-4 cursor-pointer accent-amber-500"
                    />
                    <span>
                      Replace{' '}
                      {existingIssueFiles.length > 1
                        ? `all ${existingIssueFiles.length} existing files`
                        : 'existing file'}{' '}
                      (
                      {recycleBinEnabled
                        ? 'moves old file(s) to Recycle Bin'
                        : 'permanently deletes old file(s)'}
                      )
                    </span>
                  </label>
                </div>
              )}

              <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-zinc-800 bg-zinc-950/70 p-3">
                <input
                  type="checkbox"
                  checked={renameAndSync}
                  onChange={(e) => setRenameAndSync(e.target.checked)}
                  className="mt-0.5 h-4 w-4 shrink-0 cursor-pointer accent-amber-500"
                />
                <span>
                  <span className="block font-semibold text-zinc-100">
                    Rename file &amp; sync ComicInfo.xml after matching
                  </span>
                  <span className="mt-0.5 block text-[11px] text-zinc-400">
                    Unchecked by default to keep the current filename intact (preserves Komga /
                    BookOrbit reading progress). You can rename or sync anytime via{' '}
                    <em>Organize / Tag</em>.
                  </span>
                </span>
              </label>

              {modalError && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {modalError}
                </p>
              )}
            </div>

            <div className="flex justify-end gap-2 border-t border-zinc-800 bg-zinc-950/60 px-5 py-3 text-xs">
              <button
                type="button"
                disabled={submitting}
                onClick={() => setMatchFile(null)}
                className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300 hover:bg-zinc-800"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={!canConfirmMatch}
                onClick={() => void handleConfirmMatch()}
                className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 hover:bg-amber-400 disabled:cursor-not-allowed disabled:opacity-45"
              >
                {submitting
                  ? 'Matching…'
                  : hasConflict
                    ? 'Replace & Match File'
                    : 'Match File'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Confirm Delete Unmatched File(s) Modal */}
      {deleteTargets && deleteTargets.length > 0 && (() => {
        const delBytes = deleteTargets.reduce((acc, f) => acc + (f.size_bytes ?? 0), 0);
        return (
          <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4">
            <div
              role="dialog"
              aria-modal="true"
              className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
            >
              <div className="flex items-start justify-between gap-3">
                <div>
                  <h3 className="text-base font-semibold text-white">
                    Delete {deleteTargets.length} Unmatched File
                    {deleteTargets.length > 1 ? 's' : ''}?
                  </h3>
                  <p className="mt-0.5 text-xs text-zinc-400">
                    {series.title} · {formatBytes(delBytes)}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setDeleteTargets(null)}
                  className="cursor-pointer text-xs text-zinc-400 hover:text-white"
                >
                  Close ✕
                </button>
              </div>

              <div className="rounded-xl border border-red-500/35 bg-red-500/10 p-3 text-xs text-red-200">
                {recycleBinEnabled ? (
                  <>
                    <strong>Recycle Bin enabled:</strong> {deleteTargets.length} file(s) will be
                    moved to <code className="font-mono text-white">{recycleBinPath || 'Recycle Bin'}</code>.
                  </>
                ) : (
                  <>
                    <strong>Permanent deletion:</strong> Recycle Bin is disabled — these file(s)
                    will be permanently deleted from disk.
                  </>
                )}
              </div>

              <div className="max-h-44 space-y-1.5 overflow-y-auto rounded-xl border border-zinc-800 bg-zinc-950 p-3">
                {deleteTargets.map((f) => (
                  <div
                    key={f.id}
                    className="flex items-center justify-between gap-3 border-b border-zinc-900 pb-1.5 text-[11px] last:border-b-0 last:pb-0"
                  >
                    <span className="break-all font-mono text-zinc-200">{f.relative_path}</span>
                    <span className="shrink-0 font-mono text-zinc-500">
                      {formatBytes(f.size_bytes)}
                    </span>
                  </div>
                ))}
              </div>

              <p className="text-[11px] text-zinc-500">
                Hardlink-safe: unlinking removes only the library copy and never touches seeded
                torrents.
              </p>

              {deleteModalError && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {deleteModalError}
                </p>
              )}

              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3 text-xs">
                <button
                  type="button"
                  disabled={submitting}
                  onClick={() => {
                    setDeleteModalError(null);
                    setDeleteTargets(null);
                  }}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300 hover:bg-zinc-800"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={submitting}
                  onClick={() => void handleConfirmDelete()}
                  className="cursor-pointer rounded-lg bg-red-600 px-4 py-2 font-semibold text-white hover:bg-red-500 disabled:opacity-50"
                >
                  {submitting
                    ? 'Deleting…'
                    : recycleBinEnabled
                      ? 'Move to Recycle Bin'
                      : 'Delete Permanently'}
                </button>
              </div>
            </div>
          </div>
        );
      })()}
    </div>
  );
}
