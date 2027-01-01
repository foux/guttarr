import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { api, formatBytes, type FileManagementSettings, type RecycleBinStats } from '../lib/api';
import { FolderBrowserModal } from './FolderBrowserModal';

interface FileManagementSettingsViewProps {
  isAdmin: boolean;
}

type NamingField = 'series_folder_template' | 'file_naming_template' | 'oneshot_naming_template';

function previewFolder(tpl = '') {
  return tpl
    .replaceAll('{Series Title}', 'Aldébaran')
    .replaceAll('{Year}', '1994')
    .replaceAll('{Publisher}', 'Dargaud');
}

function previewFile(
  tpl = '',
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

const NAMING_TOKENS_BY_FIELD: Record<NamingField, string[]> = {
  series_folder_template: ['{Series Title}', '{Year}', '{Publisher}'],
  file_naming_template: [
    '{Series Title}',
    '{Year}',
    '{Publisher}',
    'T{Issue:00}',
    '#{Issue:000}',
    '{Issue Title}',
    '{Ext}',
  ],
  oneshot_naming_template: ['{Series Title}', '{Year}', '{Publisher}', '{Issue Title}', '{Ext}'],
};

export function FileManagementSettingsView({ isAdmin }: FileManagementSettingsViewProps) {
  const [cfg, setCfg] = useState<FileManagementSettings | null>(null);
  const [rbStats, setRbStats] = useState<RecycleBinStats | null>(null);
  const [rbEnabled, setRbEnabled] = useState(false);
  const [rbBrowseOpen, setRbBrowseOpen] = useState(false);
  const [emptyingBin, setEmptyingBin] = useState(false);
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [activeField, setActiveField] = useState<NamingField>('series_folder_template');

  const folderInputRef = useRef<HTMLInputElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const oneShotInputRef = useRef<HTMLInputElement>(null);

  function getRefForField(field: NamingField) {
    if (field === 'file_naming_template') return fileInputRef;
    if (field === 'oneshot_naming_template') return oneShotInputRef;
    return folderInputRef;
  }

  function insertToken(token: string) {
    if (!cfg) return;
    const field = activeField;
    const ref = getRefForField(field);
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
      const rbPath = res.recycle_bin_path ?? '';
      const rbOn = res.recycle_bin_enabled ?? rbPath.trim() !== '';
      setCfg({
        ...res,
        recycle_bin_enabled: rbOn,
        recycle_bin_path: rbPath,
        recycle_bin_cleanup_days: res.recycle_bin_cleanup_days ?? 7,
      });
      setRbEnabled(rbOn);
      if (rbOn && rbPath.trim() !== '') {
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

  function handleToggleRecycleBin(checked: boolean) {
    setRbEnabled(checked);
    setError(null);
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    if (!cfg) return;
    setMessage(null);
    setError(null);
    const trimmedRbPath = (cfg.recycle_bin_path ?? '').trim();
    if (rbEnabled && trimmedRbPath === '') {
      setError('Enter a Recycle Bin folder path before enabling the Recycle Bin.');
      return;
    }
    setSaving(true);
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
        recycle_bin_enabled: rbEnabled,
        recycle_bin_path: trimmedRbPath,
        recycle_bin_cleanup_days: cfg.recycle_bin_cleanup_days ?? 7,
      });
      const updatedRbPath = updated.recycle_bin_path ?? '';
      const updatedRbOn = updated.recycle_bin_enabled ?? updatedRbPath.trim() !== '';
      setCfg({
        ...updated,
        recycle_bin_enabled: updatedRbOn,
        recycle_bin_path: updatedRbPath,
        recycle_bin_cleanup_days: updated.recycle_bin_cleanup_days ?? 7,
      });
      setRbEnabled(updatedRbOn);
      if (updatedRbOn && updatedRbPath.trim() !== '') {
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

  if (!cfg) return <p className="text-xs text-zinc-500">Loading file management settings…</p>;

  const cleanupDays = cfg.recycle_bin_cleanup_days ?? 7;

  return (
    <>
      <form onSubmit={handleSave} className="space-y-5">
        {/* Unified File & Folder Naming Card */}
        <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="text-sm font-semibold text-white">File &amp; Folder Naming</h2>
              <p className="mt-0.5 text-xs text-zinc-400">
                Click a field then insert tokens below. Volume template can be overridden per
                library.
              </p>
            </div>
            <div className="flex flex-wrap gap-1.5 text-xs">
              {NAMING_TOKENS_BY_FIELD[activeField].map((tok) => (
                <button
                  key={tok}
                  type="button"
                  disabled={!isAdmin}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => insertToken(tok)}
                  className="cursor-pointer rounded-md border border-zinc-700 bg-zinc-800 px-2 py-0.5 font-mono text-[11px] text-zinc-200 hover:border-amber-500/50 hover:text-amber-300 disabled:opacity-50"
                >
                  {tok}
                </button>
              ))}
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 lg:grid-cols-3">
            <div className="space-y-1">
              <label htmlFor="tpl-series-folder" className="block text-xs font-medium text-zinc-400">
                Series Folder
              </label>
              <input
                id="tpl-series-folder"
                ref={folderInputRef}
                aria-label="Series folder template"
                type="text"
                disabled={!isAdmin}
                value={cfg.series_folder_template}
                onFocus={() => setActiveField('series_folder_template')}
                onChange={(e) => setCfg({ ...cfg, series_folder_template: e.target.value })}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white focus:border-amber-500 focus:outline-none"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="tpl-issue-file" className="block text-xs font-medium text-zinc-400">
                Volume / Issue File
              </label>
              <input
                id="tpl-issue-file"
                ref={fileInputRef}
                aria-label="Issue file naming template"
                type="text"
                disabled={!isAdmin}
                value={cfg.file_naming_template}
                onFocus={() => setActiveField('file_naming_template')}
                onChange={(e) => setCfg({ ...cfg, file_naming_template: e.target.value })}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white focus:border-amber-500 focus:outline-none"
              />
            </div>

            <div className="space-y-1">
              <label htmlFor="tpl-oneshot-file" className="block text-xs font-medium text-zinc-400">
                One-Shot Album
              </label>
              <input
                id="tpl-oneshot-file"
                ref={oneShotInputRef}
                aria-label="One-Shot file naming template"
                type="text"
                disabled={!isAdmin}
                value={cfg.oneshot_naming_template ?? DEFAULT_ONESHOT_TEMPLATE}
                onFocus={() => setActiveField('oneshot_naming_template')}
                onChange={(e) => setCfg({ ...cfg, oneshot_naming_template: e.target.value })}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white focus:border-amber-500 focus:outline-none"
              />
            </div>
          </div>

          <div className="space-y-1 rounded-xl border border-zinc-800 bg-zinc-950/70 p-3 font-mono text-xs">
            <div className="truncate text-zinc-400">
              Folder:{' '}
              <span className="text-emerald-400">
                /datas/medias/BDs/{previewFolder(cfg.series_folder_template)}/
              </span>
            </div>
            <div className="truncate text-zinc-400">
              Volume:{' '}
              <span className="text-emerald-400">
                {previewFile(cfg.file_naming_template, 'Aldébaran', 1, 'La catastrophe', 1994)}
              </span>
            </div>
            <div className="truncate text-zinc-400">
              One-Shot:{' '}
              <span className="text-emerald-400">
                {previewFile(
                  cfg.oneshot_naming_template ?? DEFAULT_ONESHOT_TEMPLATE,
                  'Carbone & Silicium',
                  1,
                  'Carbone & Silicium',
                  2020,
                  'Ankama Éditions',
                )}
              </span>
            </div>
          </div>
        </section>

        {/* Imports & Conversion + ComicInfo.xml */}
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
          <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 text-xs">
            <h2 className="text-sm font-semibold text-white">Imports &amp; Conversion</h2>
            <label className="flex cursor-pointer items-start gap-2.5">
              <input
                type="checkbox"
                disabled={!isAdmin}
                checked={cfg.use_hardlinks}
                onChange={(e) => setCfg({ ...cfg, use_hardlinks: e.target.checked })}
                className="mt-0.5 accent-amber-500"
              />
              <span>
                <strong className="block text-zinc-200">Use hardlinks when possible</strong>
                <span className="text-zinc-400">
                  Zero-copy imports for torrent seeds. Tagging or converting always writes
                  atomically to a new inode so seeded files are never mutated.
                </span>
              </span>
            </label>
            <div className="space-y-1">
              <label htmlFor="auto-convert-mode" className="block font-medium text-zinc-400">
                Automatic format conversion
              </label>
              <select
                id="auto-convert-mode"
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
          </section>

          <section className="space-y-3.5 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 text-xs">
            <h2 className="text-sm font-semibold text-white">ComicInfo.xml (Anansi v2.0 / v2.1)</h2>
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
                  Writes full Anansi v2.0/v2.1 metadata (roles, genres, LanguageISO, StoryArc,
                  GTIN) for Komga and Kavita.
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
                <strong className="block text-zinc-200">Selective hash-based re-sync</strong>
                <span className="text-zinc-400">
                  Only rewrites CBZ archives whose embedded metadata changed.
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
                  Inspects image entries to emit FrontCover, DoublePage, ImageSize, and dimensions.
                </span>
              </span>
            </label>
          </section>
        </div>

        {/* Recycle Bin (Progressive Disclosure) */}
        <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 text-xs">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold text-white">Recycle Bin</h2>
                <span
                  className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${
                    rbEnabled
                      ? 'bg-emerald-500/15 text-emerald-300'
                      : 'bg-zinc-800 text-zinc-400'
                  }`}
                >
                  {rbEnabled
                    ? cleanupDays === 0
                      ? 'Enabled · Manual cleanup'
                      : `Enabled · ${cleanupDays}d`
                    : 'Disabled'}
                </span>
              </div>
              <p className="mt-0.5 text-xs text-zinc-400">
                Move replaced or deleted library files to a safety folder instead of erasing them
                permanently.
              </p>
              {!rbEnabled && (cfg.recycle_bin_path ?? '').trim() !== '' && (
                <p className="mt-1 text-[11px] text-zinc-500">
                  Saved folder:{' '}
                  <code className="font-mono text-zinc-400">{cfg.recycle_bin_path}</code>{' '}
                  (preserved while disabled)
                </p>
              )}
            </div>
            <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
              <input
                type="checkbox"
                aria-label="Enable Recycle Bin"
                disabled={!isAdmin}
                checked={rbEnabled}
                onChange={(e) => handleToggleRecycleBin(e.target.checked)}
                className="h-4 w-4 accent-amber-500"
              />
              <span className="text-zinc-300">{rbEnabled ? 'Enabled' : 'Disabled'}</span>
            </label>
          </div>

          {rbEnabled && (
            <div className="space-y-4 border-t border-zinc-800 pt-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-zinc-400">Recycle Bin Folder</label>
                  <div className="flex gap-1.5">
                    <input
                      type="text"
                      aria-label="Recycle Bin Folder"
                      disabled={!isAdmin}
                      value={cfg.recycle_bin_path ?? ''}
                      onChange={(e) => setCfg({ ...cfg, recycle_bin_path: e.target.value })}
                      placeholder="/datas/medias/.guttarr-recycle"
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
                    Must be a dedicated empty/new folder on your media volume.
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
                    value={cleanupDays}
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
                    {cleanupDays === 0
                      ? 'Automatic cleanup disabled — files stay until emptied manually.'
                      : `Purges recycled files older than ${cleanupDays} day(s) daily.`}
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
                            cleanupDays === preset.value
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
                        : 'Preserves <Series Folder>/<Filename> structure.'}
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
          )}

          {message && <p className="text-xs font-medium text-emerald-400">{message}</p>}
          {error && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {error}
            </p>
          )}

          {isAdmin && (
            <div className="flex justify-end border-t border-zinc-800 pt-3">
              <button
                type="submit"
                disabled={saving}
                className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
              >
                {saving ? 'Saving…' : 'Save File Management Settings'}
              </button>
            </div>
          )}
        </section>
      </form>

      {rbBrowseOpen && (
        <FolderBrowserModal
          initialPath={cfg.recycle_bin_path ?? ''}
          title="Select Recycle Bin Folder"
          confirmLabel="Use This Folder"
          onSelect={(selected) => {
            setCfg({ ...cfg, recycle_bin_path: selected });
            setRbEnabled(true);
            setRbBrowseOpen(false);
          }}
          onClose={() => setRbBrowseOpen(false)}
        />
      )}
    </>
  );
}
