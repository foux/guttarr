import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { api, formatBytes, type FileManagementSettings, type RecycleBinStats } from '../lib/api';
import { FolderBrowserModal } from './FolderBrowserModal';

interface FileManagementSettingsViewProps {
  isAdmin: boolean;
}

function previewFolder(tpl: string) {
  return tpl
    .replaceAll('{Series Title}', 'Aldébaran')
    .replaceAll('{Year}', '1994')
    .replaceAll('{Publisher}', 'Dargaud');
}

function previewFile(
  tpl: string,
  series: string,
  num: number,
  title: string,
  year: number,
  publisher = 'Dargaud',
) {
  return tpl
    .replaceAll('{Series Title}', series)
    .replaceAll('{Publisher}', publisher)
    .replaceAll('{Issue:000}', String(num).padStart(3, '0'))
    .replaceAll('{Issue:00}', String(num).padStart(2, '0'))
    .replaceAll('{Issue}', String(num))
    .replaceAll('{Issue Title}', title)
    .replaceAll('{Year}', String(year))
    .replaceAll('{Ext}', 'cbz');
}

const DEFAULT_ONESHOT_TEMPLATE = '{Series Title} ({Year}).{Ext}';

export function FileManagementSettingsView({ isAdmin }: FileManagementSettingsViewProps) {
  const [cfg, setCfg] = useState<FileManagementSettings | null>(null);
  const [rbStats, setRbStats] = useState<RecycleBinStats | null>(null);
  const [rbBrowseOpen, setRbBrowseOpen] = useState(false);
  const [emptyingBin, setEmptyingBin] = useState(false);
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const folderInputRef = useRef<HTMLInputElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const oneShotInputRef = useRef<HTMLInputElement>(null);

  function insertToken(
    field: 'series_folder_template' | 'file_naming_template' | 'oneshot_naming_template',
    ref: React.RefObject<HTMLInputElement | null>,
    token: string,
  ) {
    if (!cfg) return;
    const current =
      field === 'oneshot_naming_template'
        ? (cfg.oneshot_naming_template ?? DEFAULT_ONESHOT_TEMPLATE)
        : cfg[field];
    const el = ref.current;
    const start = el?.selectionStart ?? current.length;
    const end = el?.selectionEnd ?? current.length;
    const next = current.slice(0, start) + token + current.slice(end);
    setCfg({ ...cfg, [field]: next });
    const caret = start + token.length;
    requestAnimationFrame(() => {
      if (el) {
        el.focus();
        el.setSelectionRange(caret, caret);
      }
    });
  }

  const loadRecycleStats = useCallback(async () => {
    try {
      const stats = await api.getRecycleBinStats();
      setRbStats(stats);
    } catch {
      // Optional stats call; keep settings form functional even if unavailable.
    }
  }, []);

  const load = useCallback(async () => {
    try {
      const res = await api.getFileSettings();
      setCfg({
        ...res,
        recycle_bin_path: res.recycle_bin_path ?? '',
        recycle_bin_cleanup_days: res.recycle_bin_cleanup_days ?? 7,
      });
      if ((res.recycle_bin_path ?? '').trim() !== '') {
        void loadRecycleStats();
      } else {
        setRbStats(null);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load settings');
    }
  }, [loadRecycleStats]);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    if (!cfg) return;
    setSaving(true);
    setMessage(null);
    setError(null);
    try {
      const updated = await api.updateFileSettings({
        series_folder_template: cfg.series_folder_template,
        file_naming_template: cfg.file_naming_template,
        oneshot_naming_template: cfg.oneshot_naming_template ?? DEFAULT_ONESHOT_TEMPLATE,
        use_hardlinks: cfg.use_hardlinks,
        auto_convert_mode: cfg.auto_convert_mode,
        embed_comicinfo: cfg.embed_comicinfo,
        auto_sync_comicinfo: cfg.auto_sync_comicinfo,
        embed_comicinfo_pages: Boolean(cfg.embed_comicinfo_pages),
        recycle_bin_path: cfg.recycle_bin_path ?? '',
        recycle_bin_cleanup_days: cfg.recycle_bin_cleanup_days ?? 7,
      });
      setCfg({
        ...updated,
        recycle_bin_path: updated.recycle_bin_path ?? '',
        recycle_bin_cleanup_days: updated.recycle_bin_cleanup_days ?? 7,
      });
      if ((updated.recycle_bin_path ?? '').trim() !== '') {
        void loadRecycleStats();
      } else {
        setRbStats(null);
      }
      setMessage('File management settings saved.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save settings');
    } finally {
      setSaving(false);
    }
  }

  async function handleEmptyRecycleBin() {
    setEmptyingBin(true);
    setMessage(null);
    setError(null);
    try {
      const res = await api.emptyRecycleBin();
      setMessage(
        `Emptied Recycle Bin (${res.removed_files} file(s) freed, ${formatBytes(res.freed_bytes)}).`,
      );
      await loadRecycleStats();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to empty Recycle Bin');
    } finally {
      setEmptyingBin(false);
    }
  }

  if (!cfg) return <p className="text-sm text-zinc-500">Loading file management settings…</p>;

  return (
    <>
    <form onSubmit={handleSave} className="max-w-4xl space-y-6">
      <div>
        <h1 className="text-xl font-bold tracking-tight text-white">
          File Management, Naming &amp; Conversion
        </h1>
        <p className="mt-1 text-xs text-zinc-400">
          Configure series folder naming, issue file naming, safe hardlinks, CBR/PDF conversion, and
          ComicInfo.xml metadata embedding.
        </p>
      </div>

      {/* Category 1: Series Folder Naming */}
      <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
        <div>
          <h2 className="text-sm font-semibold text-white">Series Folder Naming</h2>
          <p className="text-xs text-zinc-400">
            Template used when creating or organizing a series directory inside a Root Folder.
          </p>
        </div>

        <div className="flex flex-wrap gap-1.5 text-xs">
          {['{Series Title}', '{Year}', '{Publisher}'].map((tok) => (
            <button
              key={tok}
              type="button"
              disabled={!isAdmin}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => insertToken('series_folder_template', folderInputRef, tok)}
              className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-1 font-mono text-zinc-200 hover:bg-zinc-700"
            >
              {tok}
            </button>
          ))}
        </div>

        <input
          ref={folderInputRef}
          aria-label="Series folder template"
          type="text"
          disabled={!isAdmin}
          value={cfg.series_folder_template}
          onChange={(e) => setCfg({ ...cfg, series_folder_template: e.target.value })}
          className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
        />

        <div className="rounded-xl border border-zinc-800 bg-zinc-950/70 p-3 text-xs">
          <span className="text-zinc-500">Preview: </span>
          <code className="font-mono text-emerald-400">
            /datas/medias/BDs/Tous-publics/{previewFolder(cfg.series_folder_template)}
          </code>
        </div>
      </div>

      {/* Category 2: Issue / Volume File Naming */}
      <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
        <div>
          <h2 className="text-sm font-semibold text-white">Issue / Volume File Naming</h2>
          <p className="text-xs text-zinc-400">
            Default template for book files (can be overridden per Root Folder).
          </p>
        </div>

        <div className="flex flex-wrap gap-1.5 text-xs">
          {['{Series Title}', '{Year}', 'T{Issue:00}', '#{Issue:000}', '{Issue Title}', '{Ext}'].map(
            (tok) => (
              <button
                key={tok}
                type="button"
                disabled={!isAdmin}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => insertToken('file_naming_template', fileInputRef, tok)}
                className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-1 font-mono text-zinc-200 hover:bg-zinc-700"
              >
                {tok}
              </button>
            ),
          )}
        </div>

        <input
          ref={fileInputRef}
          aria-label="Issue file naming template"
          type="text"
          disabled={!isAdmin}
          value={cfg.file_naming_template}
          onChange={(e) => setCfg({ ...cfg, file_naming_template: e.target.value })}
          className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
        />

        <div className="space-y-1 rounded-xl border border-zinc-800 bg-zinc-950/70 p-3 font-mono text-xs">
          <div className="text-emerald-400">
            BD: {previewFile(cfg.file_naming_template, 'Aldébaran', 1, 'La catastrophe', 1994)}
          </div>
          <div className="text-zinc-400">
            Comic: {previewFile(cfg.file_naming_template, 'Saga', 1, 'Chapter One', 2012)}
          </div>
        </div>
      </div>

      {/* Category 3: Standalone One-Shot File Naming */}
      <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
        <div>
          <h2 className="text-sm font-semibold text-white">One-Shot File Naming</h2>
          <p className="text-xs text-zinc-400">
            Dedicated filename template for standalone one-shot albums (avoids artificial T01
            prefixes; ComicInfo.xml emits Format=One-Shot without a volume Number).
          </p>
        </div>

        <div className="flex flex-wrap gap-1.5 text-xs">
          {['{Series Title}', '{Year}', '{Publisher}', '{Issue Title}', '{Ext}'].map((tok) => (
            <button
              key={tok}
              type="button"
              disabled={!isAdmin}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => insertToken('oneshot_naming_template', oneShotInputRef, tok)}
              className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-1 font-mono text-zinc-200 hover:bg-zinc-700"
            >
              {tok}
            </button>
          ))}
        </div>

        <input
          ref={oneShotInputRef}
          aria-label="One-Shot file naming template"
          type="text"
          disabled={!isAdmin}
          value={cfg.oneshot_naming_template ?? DEFAULT_ONESHOT_TEMPLATE}
          onChange={(e) => setCfg({ ...cfg, oneshot_naming_template: e.target.value })}
          className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
        />

        <div className="rounded-xl border border-zinc-800 bg-zinc-950/70 p-3 font-mono text-xs">
          <div className="text-emerald-400">
            One-Shot:{' '}
            {previewFile(
              cfg.oneshot_naming_template ?? DEFAULT_ONESHOT_TEMPLATE,
              'Carbone & Silicium',
              1,
              'Carbone & Silicium',
              2020,
              'Ankama Éditions',
            )}
          </div>
        </div>
      </div>

      {/* Hardlinks, Conversion & ComicInfo.xml */}
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 text-xs">
          <h2 className="text-sm font-semibold text-white">Hardlinks &amp; Archive Conversion</h2>
          <label className="flex cursor-pointer items-start gap-2.5">
            <input
              type="checkbox"
              disabled={!isAdmin}
              checked={cfg.use_hardlinks}
              onChange={(e) => setCfg({ ...cfg, use_hardlinks: e.target.checked })}
              className="mt-0.5 accent-amber-500"
            />
            <span>
              <strong className="block text-zinc-200">Use Hardlinks when possible</strong>
              <span className="text-zinc-400">
                Zero-copy imports for torrent seeds. Embedding ComicInfo.xml or converting always
                writes atomically to a new inode so seeded files are never mutated.
              </span>
            </span>
          </label>
          <div className="space-y-1">
            <label className="block font-medium text-zinc-400">Automatic Format Conversion</label>
            <select
              disabled={!isAdmin}
              value={cfg.auto_convert_mode}
              onChange={(e) =>
                setCfg({
                  ...cfg,
                  auto_convert_mode: e.target.value as FileManagementSettings['auto_convert_mode'],
                })
              }
              className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-white"
            >
              <option value="cbr_pdf_to_cbz">Convert CBR &amp; PDF → CBZ</option>
              <option value="cbr_to_cbz">Convert CBR → CBZ only</option>
              <option value="none">Disabled (keep original format)</option>
            </select>
          </div>
        </div>

        <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 text-xs">
          <h2 className="text-sm font-semibold text-white">
            ComicInfo.xml (Anansi v2.0 / v2.1) Tagging
          </h2>
          <label className="flex cursor-pointer items-start gap-2.5">
            <input
              type="checkbox"
              disabled={!isAdmin}
              checked={cfg.embed_comicinfo}
              onChange={(e) => setCfg({ ...cfg, embed_comicinfo: e.target.checked })}
              className="mt-0.5 accent-amber-500"
            />
            <span>
              <strong className="block text-zinc-200">Embed ComicInfo.xml in CBZ archives</strong>
              <span className="text-zinc-400">
                Writes full Anansi v2.0/v2.1 metadata (Count, Volume, Web, PageCount, LanguageISO,
                Format, Manga, Roles, Genres, Tags, StoryArc, Rating &amp; GTIN) for Komga and
                Kavita.
              </span>
            </span>
          </label>
          <label className="flex cursor-pointer items-start gap-2.5">
            <input
              type="checkbox"
              disabled={!isAdmin}
              checked={cfg.auto_sync_comicinfo}
              onChange={(e) => setCfg({ ...cfg, auto_sync_comicinfo: e.target.checked })}
              className="mt-0.5 accent-amber-500"
            />
            <span>
              <strong className="block text-zinc-200">Track metadata hash for selective re-sync</strong>
              <span className="text-zinc-400">
                Only re-writes CBZ files whose embedded metadata is out of date.
              </span>
            </span>
          </label>
          <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-zinc-800 bg-zinc-950/60 p-3">
            <input
              type="checkbox"
              aria-label="Include Pages index in ComicInfo.xml"
              disabled={!isAdmin}
              checked={Boolean(cfg.embed_comicinfo_pages)}
              onChange={(e) => setCfg({ ...cfg, embed_comicinfo_pages: e.target.checked })}
              className="mt-0.5 accent-amber-500"
            />
            <span>
              <strong className="block text-zinc-200">
                Include &lt;Pages&gt; index in ComicInfo.xml
              </strong>
              <span className="text-zinc-400">
                Inspects image entries inside each CBZ to emit Image, Type (FrontCover/Story),
                DoublePage, ImageSize, ImageWidth, and ImageHeight.
              </span>
            </span>
          </label>
        </div>
      </div>

      {/* Recycle Bin */}
      <div className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 text-xs">
        <div>
          <h2 className="text-sm font-semibold text-white">Recycle Bin</h2>
          <p className="mt-0.5 text-xs text-zinc-400">
            Optional safety folder where replaced files (Manual Import) and deleted library files or
            series are moved instead of being permanently erased.
          </p>
        </div>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div>
            <label className="mb-1 block text-zinc-400">Recycle Bin Folder (optional)</label>
            <div className="flex gap-1.5">
              <input
                type="text"
                aria-label="Recycle Bin Folder"
                disabled={!isAdmin}
                value={cfg.recycle_bin_path ?? ''}
                onChange={(e) => setCfg({ ...cfg, recycle_bin_path: e.target.value })}
                placeholder="(disabled — files deleted permanently)"
                className="min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
              {isAdmin && (
                <button
                  type="button"
                  onClick={() => setRbBrowseOpen(true)}
                  className="shrink-0 cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Browse…
                </button>
              )}
            </div>
            <p className="mt-1 text-[11px] text-zinc-500">
              Leave empty to delete files permanently. Must be a dedicated empty/new folder on your
              media volume (non-empty folders without a Guttarr marker are rejected).
            </p>
          </div>

          <div>
            <label className="mb-1 block text-zinc-400">Cleanup After (days)</label>
            <input
              type="number"
              min={0}
              step={1}
              aria-label="Recycle Bin Cleanup Days"
              disabled={!isAdmin}
              value={cfg.recycle_bin_cleanup_days ?? 7}
              onChange={(e) => {
                const raw = e.target.value.trim();
                if (raw === '') {
                  setCfg({ ...cfg, recycle_bin_cleanup_days: 0 });
                  return;
                }
                const parsed = Number(raw);
                setCfg({
                  ...cfg,
                  recycle_bin_cleanup_days:
                    Number.isFinite(parsed) && parsed >= 0 ? Math.floor(parsed) : 0,
                });
              }}
              className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
            />
            <p className="mt-1 text-[11px] text-zinc-500">
              {(cfg.recycle_bin_cleanup_days ?? 7) === 0
                ? 'Automatic cleanup disabled — files stay in the Recycle Bin until emptied manually.'
                : `Silently purges recycled files older than ${cfg.recycle_bin_cleanup_days ?? 7} day(s) (runs daily in background).`}
            </p>
            {isAdmin && (
              <div className="mt-1.5 flex flex-wrap gap-1.5">
                {[
                  { label: 'Never (0)', value: 0 },
                  { label: '7 days', value: 7 },
                  { label: '14 days', value: 14 },
                  { label: '30 days', value: 30 },
                ].map((preset) => (
                  <button
                    key={preset.value}
                    type="button"
                    onClick={() => setCfg({ ...cfg, recycle_bin_cleanup_days: preset.value })}
                    className={`cursor-pointer rounded-md border px-2 py-0.5 text-[10.5px] transition-colors ${
                      (cfg.recycle_bin_cleanup_days ?? 7) === preset.value
                        ? 'border-amber-500/60 bg-amber-500/15 text-amber-300'
                        : 'border-zinc-800 bg-zinc-950 text-zinc-400 hover:border-amber-500/50 hover:text-amber-300'
                    }`}
                  >
                    {preset.label}
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>

        {rbStats?.enabled && (
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-semibold text-zinc-100">
                  {rbStats.file_count} file(s) · {formatBytes(rbStats.total_bytes)}
                </span>
                <code className="truncate rounded bg-zinc-900 px-1.5 py-0.5 font-mono text-[10.5px] text-zinc-400">
                  {rbStats.path}
                </code>
              </div>
              <div className="mt-0.5 text-[11px] text-zinc-400">
                {(cfg.recycle_bin_path ?? '').trim() !== rbStats.path
                  ? 'Save settings first before emptying — the folder field has unsaved changes.'
                  : 'Preserves <Series Folder>/<Filename> structure. Retention counts from the time each file was recycled.'}
              </div>
            </div>
            {isAdmin && (
              <button
                type="button"
                disabled={
                  emptyingBin ||
                  saving ||
                  rbStats.file_count === 0 ||
                  (cfg.recycle_bin_path ?? '').trim() !== rbStats.path
                }
                onClick={() => void handleEmptyRecycleBin()}
                className="cursor-pointer rounded-lg border border-red-500/40 bg-red-500/15 px-3 py-1.5 text-xs font-medium text-red-200 hover:bg-red-500/25 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {emptyingBin ? 'Emptying…' : 'Empty Recycle Bin Now'}
              </button>
            )}
          </div>
        )}
      </div>

      {message && <p className="text-xs font-medium text-emerald-400">{message}</p>}
      {error && (
        <p role="alert" className="text-xs font-medium text-red-400">
          {error}
        </p>
      )}

      {isAdmin && (
        <div className="flex justify-end">
          <button
            type="submit"
            disabled={saving}
            className="cursor-pointer rounded-xl bg-amber-500 px-5 py-2.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
          >
            {saving ? 'Saving…' : 'Save File Management Settings'}
          </button>
        </div>
      )}
    </form>

    {rbBrowseOpen && (
      <FolderBrowserModal
        initialPath={cfg.recycle_bin_path ?? ''}
        title="Select Recycle Bin Folder"
        confirmLabel="Use This Folder"
        onSelect={(selected) => {
          setCfg({ ...cfg, recycle_bin_path: selected });
          setRbBrowseOpen(false);
        }}
        onClose={() => setRbBrowseOpen(false)}
      />
    )}
    </>
  );
}
