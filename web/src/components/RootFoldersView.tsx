import { useCallback, useEffect, useState, type FormEvent } from 'react';
import {
  api,
  formatBytes,
  type MetadataProviderConfig,
  type MonitorPolicy,
  type RootFolder,
} from '../lib/api';
import { formatMonitoringPolicy, policyBadgeClass } from '../lib/monitoring';
import { FolderBrowserModal } from './FolderBrowserModal';
import { MonitoringPolicyFields } from './MonitoringPolicyFields';

interface RootFoldersViewProps {
  isAdmin: boolean;
  onCountChange?: (count: number) => void;
}

const DEFAULT_NAMING_TEMPLATE = '{Series Title} - T{Issue:00} - {Issue Title}.{Ext}';

export function RootFoldersView({ isAdmin, onCountChange }: RootFoldersViewProps) {
  const [folders, setFolders] = useState<RootFolder[]>([]);
  const [providers, setProviders] = useState<MetadataProviderConfig[]>([]);
  const [providersLoaded, setProvidersLoaded] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [showModal, setShowModal] = useState(false);
  const [editingFolder, setEditingFolder] = useState<RootFolder | null>(null);
  const [showBrowser, setShowBrowser] = useState(false);

  const [name, setName] = useState('');
  const [path, setPath] = useState('');
  const [mediaType, setMediaType] = useState<RootFolder['media_type']>('bd');
  const [provider, setProvider] = useState('bedetheque');
  const [template, setTemplate] = useState(DEFAULT_NAMING_TEMPLATE);
  const [monitorPolicy, setMonitorPolicy] = useState<MonitorPolicy>('main_only');
  const [monitorSpecials, setMonitorSpecials] = useState(false);
  const [monitorOmnibuses, setMonitorOmnibuses] = useState(false);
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
    api
      .listProviders()
      .then((res) => {
        if (Array.isArray(res?.providers)) {
          setProviders(res.providers);
          setProvidersLoaded(true);
        }
      })
      .catch(() => {});
  }, [loadFolders]);

  const enabledProviders = providers.filter((p) => p.enabled);

  useEffect(() => {
    if (!showModal || editingFolder || !providersLoaded) return;
    if (!enabledProviders.some((p) => p.id === provider)) {
      setProvider(enabledProviders[0]?.id ?? '');
    }
  }, [showModal, editingFolder, providersLoaded, enabledProviders, provider]);

  function openAddModal() {
    setEditingFolder(null);
    setName('');
    setPath('');
    setMediaType('bd');
    setProvider(providersLoaded ? (enabledProviders[0]?.id ?? '') : 'bedetheque');
    setTemplate(DEFAULT_NAMING_TEMPLATE);
    setMonitorPolicy('main_only');
    setMonitorSpecials(false);
    setMonitorOmnibuses(false);
    setShowModal(true);
  }

  function openEditModal(folder: RootFolder) {
    setEditingFolder(folder);
    setName(folder.name);
    setPath(folder.path);
    setMediaType(folder.media_type);
    setProvider(folder.default_metadata_provider);
    setTemplate(folder.default_naming_template);
    setMonitorPolicy(folder.default_monitor_policy || 'main_only');
    setMonitorSpecials(Boolean(folder.default_monitor_specials));
    setMonitorOmnibuses(Boolean(folder.default_monitor_omnibuses));
    setShowModal(true);
  }

  function closeModal() {
    setShowBrowser(false);
    setShowModal(false);
    setEditingFolder(null);
  }

  function handleSelectFolderPath(selectedPath: string) {
    setPath(selectedPath);
    if (!editingFolder && !name.trim() && selectedPath !== '/') {
      const segments = selectedPath.split('/').filter(Boolean);
      const base = segments[segments.length - 1];
      if (base) {
        setName(base);
      }
    }
    setShowBrowser(false);
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    if (!editingFolder && providersLoaded && !enabledProviders.some((p) => p.id === provider)) {
      setError('Select an enabled metadata provider before creating a Root Folder.');
      return;
    }
    setSaving(true);
    setError(null);
    try {
      const payload = {
        name,
        path,
        media_type: mediaType,
        default_metadata_provider: provider,
        default_naming_template: template,
        default_monitor_policy: monitorPolicy,
        default_monitor_specials: monitorPolicy === 'none' ? false : monitorSpecials,
        default_monitor_omnibuses: monitorPolicy === 'none' ? false : monitorOmnibuses,
      };
      if (editingFolder) {
        await api.updateRootFolder(editingFolder.id, payload);
      } else {
        await api.createRootFolder(payload);
      }
      closeModal();
      await loadFolders();
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : editingFolder
            ? 'Failed to update root folder'
            : 'Failed to create root folder',
      );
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
    <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-white">Libraries (Root Folders)</h2>
            {!loading && (
              <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[10.5px] text-zinc-300">
                {folders.length}
              </span>
            )}
          </div>
          <p className="mt-1 text-xs text-zinc-400">
            Library directories with their default metadata provider, naming template, and
            monitoring policy.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={openAddModal}
            className="cursor-pointer rounded-xl bg-amber-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 transition hover:bg-amber-400"
          >
            + Add Library
          </button>
        )}
      </div>

      {error && (
        <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {loading ? (
        <p className="text-xs text-zinc-500">Loading libraries…</p>
      ) : folders.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-800 bg-zinc-950/40 p-8 text-center">
          <p className="text-sm font-medium text-zinc-300">No libraries configured yet</p>
          <p className="mt-1 text-xs text-zinc-500">
            Add your BD, Comics, or Manga library folders (e.g. /datas/medias/BDs).
          </p>
        </div>
      ) : (
        <div className="divide-y divide-zinc-800 overflow-hidden rounded-xl border border-zinc-800 bg-zinc-950/50">
          {folders.map((f) => (
            <div
              key={f.id}
              className="flex flex-col justify-between gap-3 px-4 py-3.5 sm:flex-row sm:items-center"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-semibold text-white">{f.name}</span>
                  <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[10.5px] uppercase text-amber-400">
                    {f.media_type}
                  </span>
                  <span className="rounded-full border border-zinc-700 px-2 py-0.5 text-[11px] text-zinc-300">
                    {f.default_metadata_provider}
                  </span>
                  <span
                    className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${policyBadgeClass(
                      f.default_monitor_policy || 'main_only',
                    )}`}
                  >
                    ★{' '}
                    {formatMonitoringPolicy(
                      f.default_monitor_policy || 'main_only',
                      Boolean(f.default_monitor_specials),
                      Boolean(f.default_monitor_omnibuses),
                    )}
                  </span>
                  {!f.accessible && (
                    <span className="rounded-full bg-red-500/15 px-2 py-0.5 text-[11px] text-red-400">
                      Path not accessible
                    </span>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-zinc-400">
                  <code className="truncate font-mono text-zinc-300">{f.path}</code>
                  <span className="text-zinc-600">·</span>
                  <span>{f.accessible ? `${formatBytes(f.free_space_bytes)} free` : 'Offline'}</span>
                </div>
              </div>

              {isAdmin && (
                <div className="flex shrink-0 items-center gap-2">
                  <button
                    type="button"
                    onClick={() => openEditModal(f)}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Edit
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDelete(f.id)}
                    className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1.5 text-xs text-red-400 hover:bg-red-500/10"
                  >
                    Delete
                  </button>
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {showModal && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) closeModal();
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-labelledby="add-rf-title"
            className="max-h-[90vh] w-full max-w-lg space-y-4 overflow-y-auto rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h2 id="add-rf-title" className="text-base font-semibold text-white">
                {editingFolder ? 'Edit Root Folder' : 'Add Root Folder'}
              </h2>
              <button
                type="button"
                onClick={closeModal}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleSave} className="space-y-3 text-xs">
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
                <div className="flex gap-2">
                  <input
                    id="rf-path"
                    type="text"
                    required
                    value={path}
                    onChange={(e) => setPath(e.target.value)}
                    placeholder="/datas/medias/BDs"
                    className="min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-sm text-white"
                  />
                  <button
                    type="button"
                    onClick={() => setShowBrowser(true)}
                    className="inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-lg border border-amber-500/40 bg-amber-500/15 px-3 py-2 text-xs font-semibold text-amber-400 transition hover:bg-amber-500/25"
                    title="Browse server directories"
                  >
                    <svg
                      className="h-3.5 w-3.5"
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      aria-hidden="true"
                    >
                      <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
                    </svg>
                    Browse
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-1">
                  <label htmlFor="rf-provider" className="block font-medium text-zinc-400">
                    Default Metadata Provider
                  </label>
                  <select
                    id="rf-provider"
                    required
                    value={provider}
                    onChange={(e) => setProvider(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  >
                    {!providersLoaded ? (
                      <>
                        <option value="bedetheque">Bedetheque</option>
                        <option value="comicvine">Comic Vine</option>
                      </>
                    ) : (
                      <>
                        {enabledProviders.length === 0 && !editingFolder && (
                          <option value="">No enabled providers</option>
                        )}
                        {enabledProviders.map((p) => (
                          <option key={p.id} value={p.id}>
                            {p.display_name}
                          </option>
                        ))}
                        {editingFolder &&
                          provider &&
                          !enabledProviders.some((p) => p.id === provider) && (
                            <option value={provider}>
                              {(providers.find((p) => p.id === provider)?.display_name ??
                                provider) + ' (disabled)'}
                            </option>
                          )}
                      </>
                    )}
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

              <div className="space-y-3 rounded-xl border border-zinc-800 bg-zinc-950/60 p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-white">Default Monitoring Policy</span>
                  <span
                    className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${policyBadgeClass(monitorPolicy)}`}
                  >
                    {formatMonitoringPolicy(monitorPolicy, monitorSpecials, monitorOmnibuses)}
                  </span>
                </div>
                <MonitoringPolicyFields
                  idPrefix="rf-mon"
                  policy={monitorPolicy}
                  specials={monitorSpecials}
                  omnibuses={monitorOmnibuses}
                  onChange={(next) => {
                    setMonitorPolicy(next.policy);
                    setMonitorSpecials(next.specials);
                    setMonitorOmnibuses(next.omnibuses);
                  }}
                />
              </div>

              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  onClick={closeModal}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 font-medium text-zinc-300"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 disabled:opacity-50"
                >
                  {saving ? 'Saving…' : editingFolder ? 'Update Library' : 'Save Library'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {showBrowser && (
        <FolderBrowserModal
          initialPath={path}
          onSelect={handleSelectFolderPath}
          onClose={() => setShowBrowser(false)}
        />
      )}
    </section>
  );
}
