import { useCallback, useEffect, useState } from 'react';
import { api, formatBytes, type RenamePreviewItem, type SeriesDetail } from '../lib/api';
import { ReleaseSearchModal } from './ReleaseSearchModal';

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
  } | null>(null);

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

  async function handleDelete() {
    if (!detail) return;
    await api.deleteSeries(detail.id);
    onBack();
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

  const renderIssueTable = (title: string, items: typeof visibleIssues) => (
    <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70">
      <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 text-xs">
        <h2 className="font-semibold text-white">{title}</h2>
        <span className="font-mono text-zinc-500">{items.length}</span>
      </div>
      <div className="overflow-x-auto">
        <table className="w-full text-left text-xs">
          <thead className="border-b border-zinc-800 text-zinc-400">
            <tr>
              <th className="w-10 px-4 py-2.5">Mon</th>
              <th className="w-20 px-3 py-2.5">#</th>
              <th className="px-3 py-2.5">Title</th>
              <th className="px-3 py-2.5">Type</th>
              <th className="px-3 py-2.5">Release</th>
              <th className="px-3 py-2.5">File / Status</th>
              {isAdmin && <th className="px-3 py-2.5 text-right">Search</th>}
            </tr>
          </thead>
          <tbody className="divide-y divide-zinc-800">
            {items.map((iss) => (
              <tr key={iss.id} className={!iss.monitored && iss.status !== 'downloaded' ? 'opacity-55' : ''}>
                <td className="px-4 py-2.5">
                  <button
                    type="button"
                    disabled={!isAdmin}
                    aria-label={`Toggle monitor for ${iss.number}`}
                    onClick={() => void handleToggleIssue(iss.id, iss.monitored)}
                    className="cursor-pointer text-sm text-amber-400 disabled:cursor-default"
                  >
                    {iss.monitored ? '★' : '☆'}
                  </button>
                </td>
                <td className="px-3 py-2.5 font-mono font-semibold text-white">{iss.number}</td>
                <td className="px-3 py-2.5 text-zinc-200">{iss.title || '—'}</td>
                <td className="px-3 py-2.5 font-mono uppercase text-zinc-400">{iss.issue_type}</td>
                <td className="px-3 py-2.5 font-mono text-zinc-400">{iss.release_date || '—'}</td>
                <td className="px-3 py-2.5">
                  {iss.file ? (
                    <span className="rounded-full bg-emerald-500/15 px-2.5 py-0.5 font-mono text-emerald-300">
                      {iss.file.format.toUpperCase()} · {formatBytes(iss.file.size_bytes)}
                    </span>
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
                {isAdmin && (
                  <td className="px-3 py-2.5 text-right">
                    <button
                      type="button"
                      onClick={() =>
                        setSearchTarget({
                          query: `${detail.title} ${iss.number}`,
                          issueId: iss.id,
                          issueNumber: iss.number,
                        })
                      }
                      className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                    >
                      🔍 Search
                    </button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );

  return (
    <div className="max-w-6xl space-y-6">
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
            <img src={detail.cover_url} alt={detail.title} className="h-full w-full object-cover" />
          ) : (
            <span className="p-2">{detail.title}</span>
          )}
        </div>

        <div className="min-w-0 flex-1 space-y-3">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-xl font-bold tracking-tight text-white">{detail.title}</h1>
                <span className="rounded-full bg-zinc-800 px-2.5 py-0.5 text-xs capitalize text-zinc-300">
                  {detail.status}
                </span>
                <span className="rounded-full border border-zinc-700 px-2.5 py-0.5 font-mono text-xs text-amber-400">
                  {detail.primary_metadata_provider}
                </span>
              </div>
              <p className="mt-1 text-xs text-zinc-400">
                {detail.publisher || 'Unknown publisher'}
                {detail.start_year > 0 ? ` · ${detail.start_year}` : ''}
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
                  onClick={() => void handleDelete()}
                  className="cursor-pointer rounded-lg border border-red-500/40 px-3 py-1.5 text-xs font-medium text-red-400 hover:bg-red-500/10"
                >
                  Remove
                </button>
              </div>
            )}
          </div>

          {detail.synopsis && (
            <p className="text-xs leading-relaxed text-zinc-400">{detail.synopsis}</p>
          )}

          <div className="grid grid-cols-1 gap-3 border-t border-zinc-800 pt-3 text-xs sm:grid-cols-3">
            <div>
              <span className="block text-zinc-500">Root Folder &amp; Path</span>
              <code className="break-all font-mono text-zinc-200">
                {detail.root_folder_path}/{detail.folder_name}
              </code>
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

          {message && <p className="text-xs font-medium text-emerald-400">{message}</p>}
          {error && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {error}
            </p>
          )}
        </div>
      </div>

      {/* Filter Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div className="flex items-center gap-2">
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
      {searchTarget && (
        <ReleaseSearchModal
          initialQuery={searchTarget.query}
          seriesId={detail.id}
          issueId={searchTarget.issueId}
          issueNumber={searchTarget.issueNumber}
          onClose={() => setSearchTarget(null)}
          onGrabbed={() => void loadSeries(true)}
        />
      )}
    </div>
  );
}
