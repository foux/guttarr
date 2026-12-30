import { useCallback, useEffect, useState } from 'react';
import { api, type Issue, type IssueComicInfoPreview, type SeriesDetail } from '../lib/api';

interface IssueComicInfoModalProps {
  series: SeriesDetail;
  issue: Issue;
  isAdmin: boolean;
  onClose: () => void;
  onUpdated: () => Promise<void>;
}

function MetaField({ label, value }: { label: string; value?: string | number }) {
  const str = value !== undefined && value !== null && value !== '' && value !== 0 ? String(value) : '';
  return (
    <div className="rounded-xl border border-zinc-800 bg-zinc-950/70 px-3 py-2">
      <div className="text-[10px] font-medium uppercase tracking-wider text-zinc-500">{label}</div>
      <div className="mt-0.5 break-words text-xs text-zinc-200">
        {str || <span className="text-zinc-600">—</span>}
      </div>
    </div>
  );
}

export function IssueComicInfoModal({
  series,
  issue,
  isAdmin,
  onClose,
  onUpdated,
}: IssueComicInfoModalProps) {
  const [tab, setTab] = useState<'meta' | 'xml'>('meta');
  const [preview, setPreview] = useState<IssueComicInfoPreview | null>(null);
  const [includePages, setIncludePages] = useState<boolean | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadPreview = useCallback(
    async (overridePages?: boolean) => {
      setLoading(true);
      setError(null);
      try {
        const res = await api.previewIssueComicInfo(issue.id, overridePages);
        setPreview(res);
        setIncludePages(res.include_pages);
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to load ComicInfo preview');
      } finally {
        setLoading(false);
      }
    },
    [issue.id],
  );

  useEffect(() => {
    void loadPreview();
  }, [loadPreview]);

  async function handleTogglePages(next: boolean) {
    setIncludePages(next);
    await loadPreview(next);
  }

  async function handleRefreshIssue() {
    setBusy(true);
    setError(null);
    setMessage(null);
    try {
      await api.refreshIssue(issue.id);
      await onUpdated();
      await loadPreview(includePages);
      setMessage(`Refreshed enriched issue metadata from ${series.primary_metadata_provider}.`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Issue metadata refresh failed');
    } finally {
      setBusy(false);
    }
  }

  const ci = preview?.comicinfo;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={`Issue metadata — ${series.title} #${issue.number}`}
        className="flex max-h-[88vh] w-full max-w-3xl flex-col overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900 shadow-2xl"
      >
        {/* Header */}
        <div className="flex flex-wrap items-start justify-between gap-3 border-b border-zinc-800 px-5 py-4">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base font-semibold text-white">
                {series.title} #{issue.number}
                {issue.title ? ` — ${issue.title}` : ''}
              </h2>
              <span className="rounded-full border border-zinc-700 px-2 py-0.5 font-mono text-[11px] uppercase text-zinc-300">
                {issue.issue_type}
              </span>
              {ci?.format && (
                <span className="rounded-full bg-purple-500/15 px-2 py-0.5 text-[11px] text-purple-300">
                  {ci.format}
                </span>
              )}
            </div>
            <p className="mt-1 text-xs text-zinc-400">
              {series.publisher || 'Unknown publisher'}
              {issue.release_date ? ` · ${issue.release_date}` : ''}
              {ci?.page_count ? ` · ${ci.page_count} pages` : ''}
              {ci?.language_iso ? ` · LanguageISO=${ci.language_iso}` : ''}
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

        {/* Tabs */}
        <div className="flex items-center gap-1 border-b border-zinc-800 bg-zinc-950/60 px-5 pt-2 text-xs">
          <button
            type="button"
            onClick={() => setTab('meta')}
            className={`cursor-pointer border-b-2 px-3 py-2 font-medium ${
              tab === 'meta'
                ? 'border-amber-500 text-amber-400'
                : 'border-transparent text-zinc-400 hover:text-zinc-200'
            }`}
          >
            Metadata Fields
          </button>
          <button
            type="button"
            onClick={() => setTab('xml')}
            className={`cursor-pointer border-b-2 px-3 py-2 font-medium ${
              tab === 'xml'
                ? 'border-amber-500 text-amber-400'
                : 'border-transparent text-zinc-400 hover:text-zinc-200'
            }`}
          >
            ComicInfo.xml Preview
          </button>
        </div>

        {/* Body */}
        <div className="flex-1 space-y-4 overflow-y-auto p-5">
          {message && <p className="text-xs font-medium text-emerald-400">{message}</p>}
          {error && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {error}
            </p>
          )}

          {loading ? (
            <p className="text-xs text-zinc-500">Loading ComicInfo.xml v2.0/v2.1 preview…</p>
          ) : !preview || !ci ? (
            <p className="text-xs text-zinc-500">No preview available.</p>
          ) : tab === 'xml' ? (
            <pre className="overflow-x-auto rounded-xl border border-zinc-800 bg-zinc-950 p-4 font-mono text-[11px] leading-relaxed text-zinc-200">
              {preview.xml}
            </pre>
          ) : (
            <div className="space-y-4">
              <div className="rounded-xl border border-zinc-800 bg-zinc-950/70 p-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[10px] font-medium uppercase tracking-wider text-zinc-500">
                    Summary
                  </span>
                  <span
                    className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                      preview.using_series_synopsis
                        ? 'border border-zinc-700 text-zinc-400'
                        : 'bg-emerald-500/15 text-emerald-300'
                    }`}
                  >
                    {preview.using_series_synopsis ? 'Series synopsis fallback' : 'Per-issue summary'}
                  </span>
                </div>
                <p className="mt-1 text-xs leading-relaxed text-zinc-200">
                  {ci.summary || <span className="text-zinc-600">—</span>}
                </p>
              </div>

              <div>
                <h3 className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-amber-400">
                  Creative Roles
                </h3>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <MetaField label="Writer" value={ci.writer} />
                  <MetaField label="Penciller" value={ci.penciller} />
                  <MetaField label="Inker" value={ci.inker} />
                  <MetaField label="Colorist" value={ci.colorist} />
                  <MetaField label="Letterer" value={ci.letterer} />
                  <MetaField label="CoverArtist" value={ci.cover_artist} />
                  <MetaField label="Editor" value={ci.editor} />
                  <MetaField label="Translator" value={ci.translator} />
                </div>
              </div>

              <div>
                <h3 className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-amber-400">
                  Taxonomy, Story &amp; Classification
                </h3>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <MetaField label="Genre" value={ci.genre} />
                  <MetaField label="Tags" value={ci.tags} />
                  <MetaField label="Imprint" value={ci.imprint} />
                  <MetaField label="AgeRating" value={ci.age_rating} />
                  <MetaField
                    label="StoryArc"
                    value={
                      ci.story_arc
                        ? ci.story_arc_number
                          ? `${ci.story_arc} (#${ci.story_arc_number})`
                          : ci.story_arc
                        : ''
                    }
                  />
                  <MetaField label="SeriesGroup" value={ci.series_group} />
                  <MetaField label="Characters" value={ci.characters} />
                  <MetaField label="Teams" value={ci.teams} />
                  <MetaField label="Locations" value={ci.locations} />
                  <MetaField
                    label="CommunityRating"
                    value={ci.community_rating ? `★ ${ci.community_rating} / 5` : ''}
                  />
                  <MetaField label="Count / Volume" value={`${ci.count ?? 0} / ${ci.volume ?? 0}`} />
                  <MetaField
                    label="Manga / LanguageISO"
                    value={`${ci.manga || 'No'} · ${ci.language_iso || '—'}`}
                  />
                  <MetaField label="Web" value={ci.web} />
                  <MetaField label="GTIN / ISBN" value={ci.gtin} />
                </div>
              </div>
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 bg-zinc-950/60 px-5 py-3 text-xs">
          <label className="inline-flex cursor-pointer items-center gap-2 text-zinc-300">
            <input
              type="checkbox"
              checked={Boolean(includePages)}
              onChange={(e) => void handleTogglePages(e.target.checked)}
              className="accent-amber-500"
            />
            <span>Include &lt;Pages&gt; index in preview</span>
          </label>
          <div className="flex flex-wrap items-center gap-2">
            {isAdmin &&
              (series.primary_metadata_provider === 'comicvine' ||
                series.primary_metadata_provider === 'bedetheque' ||
                series.primary_metadata_provider === 'metron') && (
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleRefreshIssue()}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
                >
                  {busy ? 'Refreshing…' : '↻ Refresh Issue Metadata'}
                </button>
              )}
            <button
              type="button"
              onClick={onClose}
              className="cursor-pointer rounded-lg bg-amber-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
            >
              Done
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
