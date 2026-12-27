import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, formatBytes, type RootFolder } from '../lib/api';

interface RootFoldersViewProps {
  isAdmin: boolean;
  onCountChange?: (count: number) => void;
}

export function RootFoldersView({ isAdmin, onCountChange }: RootFoldersViewProps) {
  const [folders, setFolders] = useState<RootFolder[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [showModal, setShowModal] = useState(false);

  const [name, setName] = useState('');
  const [path, setPath] = useState('');
  const [mediaType, setMediaType] = useState<RootFolder['media_type']>('bd');
  const [provider, setProvider] = useState('bedetheque');
  const [template, setTemplate] = useState('{Series Title} - T{Issue:00} - {Issue Title}.{Ext}');
  const [saving, setSaving] = useState(false);

  const loadFolders = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.listRootFolders();
      setFolders(res.root_folders);
      onCountChange?.(res.root_folders.length);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load root folders');
    } finally {
      setLoading(false);
    }
  }, [onCountChange]);

  useEffect(() => {
    void loadFolders();
  }, [loadFolders]);

  async function handleCreate(e: FormEvent) {
    e.preventDefault();
    setSaving(true);
    setError(null);
    try {
      await api.createRootFolder({
        name,
        path,
        media_type: mediaType,
        default_metadata_provider: provider,
        default_naming_template: template,
      });
      setName('');
      setPath('');
      setShowModal(false);
      await loadFolders();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create root folder');
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete(id: string) {
    setError(null);
    try {
      await api.deleteRootFolder(id);
      await loadFolders();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete root folder');
    }
  }

  return (
    <div className="max-w-5xl space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Root Folders (Libraries)</h1>
          <p className="mt-1 text-xs text-zinc-400">
            Each root folder defines a library directory with its own default metadata provider,
            media type, and naming template.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={() => setShowModal(true)}
            className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 transition hover:bg-amber-400"
          >
            + Add Root Folder
          </button>
        )}
      </div>

      {error && (
        <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {loading ? (
        <p className="text-sm text-zinc-500">Loading libraries…</p>
      ) : folders.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 p-10 text-center">
          <p className="text-sm font-medium text-zinc-300">No root folders configured yet</p>
          <p className="mt-1 text-xs text-zinc-500">
            Add your BD, Comics, or Manga library folders (e.g. /datas/medias/BDs).
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4">
          {folders.map((f) => (
            <div
              key={f.id}
              className="flex flex-col justify-between gap-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 sm:flex-row sm:items-center"
            >
              <div className="min-w-0 space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="text-sm font-semibold text-white">{f.name}</h2>
                  <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-xs uppercase text-amber-400">
                    {f.media_type}
                  </span>
                  <span className="rounded-full border border-zinc-700 px-2 py-0.5 text-xs text-zinc-400">
                    Provider: <strong className="text-zinc-200">{f.default_metadata_provider}</strong>
                  </span>
                  {!f.accessible && (
                    <span className="rounded-full bg-red-500/15 px-2 py-0.5 text-xs text-red-400">
                      Path not accessible
                    </span>
                  )}
                </div>
                <div className="truncate font-mono text-xs text-zinc-400">{f.path}</div>
                <div className="text-xs text-zinc-500">
                  Naming: <code className="font-mono text-zinc-300">{f.default_naming_template}</code>
                </div>
              </div>

              <div className="flex shrink-0 items-end justify-between gap-2 sm:flex-col">
                <div className="text-right text-xs text-zinc-400">
                  {f.accessible ? `${formatBytes(f.free_space_bytes)} free` : 'Offline'}
                </div>
                {isAdmin && (
                  <button
                    type="button"
                    onClick={() => void handleDelete(f.id)}
                    className="cursor-pointer text-xs text-red-400 hover:underline"
                  >
                    Delete
                  </button>
                )}
              </div>
            </div>
          ))}
        </div>
      )}

      {showModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
          <div
            role="dialog"
            aria-modal="true"
            aria-labelledby="add-rf-title"
            className="w-full max-w-lg space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h2 id="add-rf-title" className="text-base font-semibold text-white">
                Add Root Folder
              </h2>
              <button
                type="button"
                onClick={() => setShowModal(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleCreate} className="space-y-3 text-xs">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-1">
                  <label htmlFor="rf-name" className="block font-medium text-zinc-400">
                    Library Name
                  </label>
                  <input
                    id="rf-name"
                    type="text"
                    required
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder="BD Franco-Belge"
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  />
                </div>
                <div className="space-y-1">
                  <label htmlFor="rf-media-type" className="block font-medium text-zinc-400">
                    Media Type
                  </label>
                  <select
                    id="rf-media-type"
                    value={mediaType}
                    onChange={(e) => setMediaType(e.target.value as RootFolder['media_type'])}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  >
                    <option value="bd">BD (Franco-Belgian)</option>
                    <option value="comic">Comics</option>
                    <option value="manga">Manga</option>
                    <option value="mixed">Mixed</option>
                  </select>
                </div>
              </div>

              <div className="space-y-1">
                <label htmlFor="rf-path" className="block font-medium text-zinc-400">
                  Filesystem Path
                </label>
                <input
                  id="rf-path"
                  type="text"
                  required
                  value={path}
                  onChange={(e) => setPath(e.target.value)}
                  placeholder="/datas/medias/BDs"
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-sm text-white"
                />
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-1">
                  <label htmlFor="rf-provider" className="block font-medium text-zinc-400">
                    Default Metadata Provider
                  </label>
                  <select
                    id="rf-provider"
                    value={provider}
                    onChange={(e) => setProvider(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  >
                    <option value="bedetheque">Bedetheque</option>
                    <option value="comicvine">Comic Vine</option>
                  </select>
                </div>
                <div className="space-y-1">
                  <label htmlFor="rf-template" className="block font-medium text-zinc-400">
                    Default Naming Template
                  </label>
                  <input
                    id="rf-template"
                    type="text"
                    value={template}
                    onChange={(e) => setTemplate(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
                  />
                </div>
              </div>

              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  onClick={() => setShowModal(false)}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 font-medium text-zinc-300"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 disabled:opacity-50"
                >
                  {saving ? 'Saving…' : 'Save Library'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
