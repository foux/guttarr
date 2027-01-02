import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { api, type DownloadClientInfo } from '../lib/api';

interface DownloadClientsSettingsViewProps {
  isAdmin: boolean;
  onClientsChange?: () => void;
}

export function DownloadClientsSettingsView({
  isAdmin,
  onClientsChange,
}: DownloadClientsSettingsViewProps) {
  const [clients, setClients] = useState<DownloadClientInfo[]>([]);
  const [testMsg, setTestMsg] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [showModal, setShowModal] = useState(false);
  const [editingClient, setEditingClient] = useState<DownloadClientInfo | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [pageError, setPageError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const modalSessionRef = useRef(0);

  const [name, setName] = useState('qBittorrent');
  const [clientType, setClientType] = useState<'qbittorrent' | 'sabnzbd' | 'nzbget' | 'amule'>(
    'qbittorrent',
  );
  const [url, setUrl] = useState('http://qbittorrent:8080');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [category, setCategory] = useState('guttarr');
  const [postImportCategory, setPostImportCategory] = useState('');
  const [removeCompleted, setRemoveCompleted] = useState(true);
  const [postImportAction, setPostImportAction] = useState<'clear_completed' | 'delete' | 'keep'>(
    'clear_completed',
  );
  const [priority, setPriority] = useState(1);

  const load = useCallback(async () => {
    const res = await api.listDownloadClients();
    setClients(res.clients);
    setPageError(null);
  }, []);

  useEffect(() => {
    void load().catch((err) => {
      setPageError(err instanceof Error ? err.message : 'Failed to load download clients');
    });
  }, [load]);

  function closeModal() {
    if (saving) return;
    modalSessionRef.current += 1;
    setShowModal(false);
    setEditingClient(null);
    setFormError(null);
  }

  function openAddModal() {
    if (saving) return;
    modalSessionRef.current += 1;
    setEditingClient(null);
    setFormError(null);
    setClientType('qbittorrent');
    setName('qBittorrent');
    setUrl('http://qbittorrent:8080');
    setUsername('');
    setPassword('');
    setApiKey('');
    setCategory('guttarr');
    setPostImportCategory('');
    setRemoveCompleted(true);
    setPostImportAction('clear_completed');
    setPriority(clients.length + 1);
    setShowModal(true);
  }

  function openEditModal(client: DownloadClientInfo) {
    if (saving) return;
    modalSessionRef.current += 1;
    setEditingClient(client);
    setFormError(null);
    setClientType(client.client_type);
    setName(client.name);
    setUrl(client.url);
    setUsername(client.username || '');
    setPassword('');
    setApiKey('');
    setCategory(client.category || 'guttarr');
    setPostImportCategory(client.post_import_category || '');
    setRemoveCompleted(
      client.client_type === 'sabnzbd' || client.client_type === 'nzbget'
        ? Boolean(client.remove_completed)
        : false,
    );
    setPostImportAction(
      client.post_import_action === 'delete' || client.post_import_action === 'keep'
        ? client.post_import_action
        : 'clear_completed',
    );
    setPriority(client.priority || 1);
    setShowModal(true);
  }

  function onTypeChange(next: 'qbittorrent' | 'sabnzbd' | 'nzbget' | 'amule') {
    setClientType(next);
    if (next === 'qbittorrent') {
      setName('qBittorrent');
      setUrl('http://qbittorrent:8080');
      setRemoveCompleted(false);
    } else if (next === 'sabnzbd') {
      setName('SABnzbd');
      setUrl('http://sabnzbd:8080');
      setPostImportCategory('');
      setRemoveCompleted(true);
    } else if (next === 'amule') {
      setName('aMule');
      setUrl('http://amule:4711');
      setPostImportCategory('');
      setRemoveCompleted(false);
      setPostImportAction('clear_completed');
    } else {
      setName('NZBGet');
      setUrl('http://nzbget:6789');
      setPostImportCategory('');
      setRemoveCompleted(true);
    }
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    const sessionId = modalSessionRef.current;
    setFormError(null);
    setPageError(null);
    setSaving(true);
    try {
      let saved: DownloadClientInfo;
      const isUsenet = clientType === 'sabnzbd' || clientType === 'nzbget';
      if (editingClient) {
        saved = await api.updateDownloadClient(editingClient.id, {
          name,
          url,
          username,
          password,
          api_key: apiKey,
          category,
          post_import_category: clientType === 'qbittorrent' ? postImportCategory : '',
          remove_completed: isUsenet ? removeCompleted : false,
          post_import_action: clientType === 'amule' ? postImportAction : '',
          priority,
          enabled: editingClient.enabled,
        });
      } else {
        saved = await api.createDownloadClient({
          name,
          client_type: clientType,
          url,
          username,
          password,
          api_key: apiKey,
          category,
          post_import_category: clientType === 'qbittorrent' ? postImportCategory : '',
          remove_completed: isUsenet ? removeCompleted : false,
          post_import_action: clientType === 'amule' ? postImportAction : '',
          priority,
          enabled: true,
        });
      }
      if (modalSessionRef.current !== sessionId) return;
      setClients((prev) =>
        editingClient
          ? prev.map((c) => (c.id === saved.id ? saved : c))
          : [...prev, saved],
      );
      setShowModal(false);
      setEditingClient(null);
      setPassword('');
      setApiKey('');
      onClientsChange?.();
      try {
        await load();
      } catch (refreshErr) {
        setPageError(
          refreshErr instanceof Error
            ? `Saved client, but failed to refresh list: ${refreshErr.message}`
            : 'Saved client, but failed to refresh list',
        );
      }
    } catch (err) {
      if (modalSessionRef.current !== sessionId) return;
      setFormError(err instanceof Error ? err.message : 'Failed to save download client');
    } finally {
      if (modalSessionRef.current === sessionId) {
        setSaving(false);
      }
    }
  }

  async function handleTest(id: string) {
    try {
      const res = await api.testDownloadClient(id);
      setTestMsg((prev) => ({ ...prev, [id]: { ok: true, text: res.message } }));
    } catch (err) {
      setTestMsg((prev) => ({
        ...prev,
        [id]: { ok: false, text: err instanceof Error ? err.message : 'Test failed' },
      }));
    }
  }

  async function handleDelete(id: string) {
    await api.deleteDownloadClient(id);
    onClientsChange?.();
    await load();
  }

  return (
    <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-white">Download Clients</h2>
            <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[10.5px] text-zinc-300">
              {clients.length}
            </span>
          </div>
          <p className="mt-1 text-xs text-zinc-400">
            Configure qBittorrent, SABnzbd, NZBGet, and aMule (amuleapi v1) connections with
            post-import handling.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            disabled={saving}
            onClick={openAddModal}
            className="cursor-pointer rounded-xl bg-amber-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:cursor-not-allowed disabled:opacity-50"
          >
            + Add Client
          </button>
        )}
      </div>

      {pageError && (
        <div className="rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-2.5 text-xs text-red-300">
          {pageError}
        </div>
      )}

      {clients.length === 0 ? (
        <div className="rounded-xl border border-dashed border-zinc-800 bg-zinc-950/40 p-8 text-center text-xs text-zinc-400">
          No download clients configured yet. Add qBittorrent, SABnzbd, NZBGet, or aMule.
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {clients.map((c) => (
            <div
              key={c.id}
              className="flex flex-col space-y-2.5 rounded-xl border border-zinc-800 bg-zinc-950/60 p-4 text-xs"
            >
              <div className="flex items-center justify-between gap-2">
                <h3 className="truncate text-sm font-semibold text-white">{c.name}</h3>
                <span
                  className={`shrink-0 rounded-full px-2 py-0.5 font-mono text-[10.5px] uppercase ${
                    c.client_type === 'amule'
                      ? 'border border-violet-500/35 bg-violet-500/15 text-violet-300'
                      : 'bg-zinc-800 text-amber-400'
                  }`}
                >
                  {c.client_type}
                </span>
              </div>
              <div className="truncate font-mono text-zinc-400">{c.url}</div>
              <div className="text-zinc-400">
                Category: <code className="font-mono text-zinc-200">{c.category}</code> · Priority:{' '}
                <strong className="text-zinc-200">{c.priority}</strong>
              </div>
              <div>
                {c.client_type === 'qbittorrent' ? (
                  c.post_import_category ? (
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-sky-500/35 bg-sky-500/15 px-2.5 py-1 text-[11px] font-medium text-sky-300">
                      Post-import →{' '}
                      <code className="font-mono text-sky-200">{c.post_import_category}</code>
                    </span>
                  ) : (
                    <span className="inline-flex items-center rounded-lg border border-zinc-700 bg-zinc-800/70 px-2.5 py-1 text-[11px] text-zinc-400">
                      Post-import category: none
                    </span>
                  )
                ) : c.client_type === 'amule' ? (
                  c.post_import_action === 'delete' ? (
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-orange-500/35 bg-orange-500/15 px-2.5 py-1 text-[11px] font-medium text-orange-300">
                      ⚠ Remove &amp; delete from Incoming
                    </span>
                  ) : c.post_import_action === 'keep' ? (
                    <span className="inline-flex items-center rounded-lg border border-zinc-700 bg-zinc-800/70 px-2.5 py-1 text-[11px] text-zinc-400">
                      Keep in completed queue
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-emerald-500/35 bg-emerald-500/15 px-2.5 py-1 text-[11px] font-medium text-emerald-300">
                      ✓ Clear completed (keep sharing)
                    </span>
                  )
                ) : c.remove_completed ? (
                  <span className="inline-flex items-center gap-1.5 rounded-lg border border-emerald-500/35 bg-emerald-500/15 px-2.5 py-1 text-[11px] font-medium text-emerald-300">
                    ✓ Remove completed NZB &amp; folder
                  </span>
                ) : (
                  <span className="inline-flex items-center rounded-lg border border-zinc-700 bg-zinc-800/70 px-2.5 py-1 text-[11px] text-zinc-400">
                    Keep completed NZB in client history
                  </span>
                )}
              </div>
              {testMsg[c.id] && (
                <p className={testMsg[c.id].ok ? 'text-emerald-400' : 'text-red-400'}>
                  {testMsg[c.id].text}
                </p>
              )}
              {isAdmin && (
                <div className="mt-auto flex items-center justify-between border-t border-zinc-800 pt-2.5">
                  <button
                    type="button"
                    onClick={() => void handleTest(c.id)}
                    className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1 text-xs font-medium text-zinc-300 hover:bg-zinc-800 hover:text-white"
                  >
                    Test
                  </button>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      disabled={saving}
                      onClick={() => openEditModal(c)}
                      className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      Edit
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleDelete(c.id)}
                      className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1 text-xs text-red-400 hover:bg-red-500/10"
                    >
                      Delete
                    </button>
                  </div>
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
            className="max-h-[90vh] w-full max-w-md space-y-4 overflow-y-auto rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">
                {editingClient ? `Edit ${editingClient.name}` : 'Add Download Client'}
              </h3>
              <button
                type="button"
                disabled={saving}
                onClick={closeModal}
                className="cursor-pointer text-xs text-zinc-400 disabled:cursor-not-allowed disabled:opacity-40"
              >
                Close ✕
              </button>
            </div>
            {formError && (
              <div className="rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300">
                {formError}
              </div>
            )}
            <form onSubmit={handleSave} className="space-y-3 text-xs">
              <select
                aria-label="Client Type"
                value={clientType}
                disabled={Boolean(editingClient)}
                onChange={(e) =>
                  onTypeChange(e.target.value as 'qbittorrent' | 'sabnzbd' | 'nzbget' | 'amule')
                }
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white disabled:cursor-not-allowed disabled:opacity-60"
              >
                <option value="qbittorrent">qBittorrent (Torrent)</option>
                <option value="sabnzbd">SABnzbd (Usenet)</option>
                <option value="nzbget">NZBGet (Usenet)</option>
                <option value="amule">aMule (eD2k — amuleapi v1)</option>
              </select>
              <input
                type="text"
                required
                placeholder="Client Name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
              />
              <div className="space-y-1">
                <input
                  type="url"
                  required
                  placeholder={clientType === 'amule' ? 'http://amule:4711' : 'http://qbittorrent:8080'}
                  value={url}
                  onChange={(e) => setUrl(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
                {clientType === 'amule' && (
                  <p className="text-[11px] text-zinc-500">
                    Base URL of the <code className="font-mono text-zinc-400">amuleapi</code> v1
                    REST service (default port 4711 on aMule 3.1+).
                  </p>
                )}
              </div>
              {clientType === 'sabnzbd' ? (
                <input
                  type="password"
                  required={!editingClient}
                  placeholder={editingClient ? 'Leave blank to keep existing API key' : 'SABnzbd API Key'}
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              ) : clientType === 'amule' ? (
                <div className="space-y-1">
                  <input
                    type="password"
                    required={!editingClient}
                    placeholder={
                      editingClient
                        ? 'Leave blank to keep password'
                        : 'aMule WebUI / amuleapi password'
                    }
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <p className="text-[11px] text-zinc-500">
                    amuleapi v1 authenticates with a single admin password (no username required).
                  </p>
                </div>
              ) : (
                <div className="grid grid-cols-2 gap-2">
                  <input
                    type="text"
                    placeholder="Username (optional)"
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
                  />
                  <input
                    type="password"
                    placeholder={editingClient ? 'Leave blank to keep password' : 'Password (optional)'}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
                  />
                </div>
              )}
              <div className="grid grid-cols-2 gap-2">
                <input
                  type="text"
                  placeholder="Category"
                  value={category}
                  onChange={(e) => setCategory(e.target.value)}
                  className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
                <input
                  type="number"
                  min={1}
                  placeholder="Priority"
                  value={priority}
                  onChange={(e) => setPriority(Number(e.target.value))}
                  className="rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              <div className="space-y-2 rounded-xl border border-zinc-800 bg-zinc-950/70 p-3">
                <div className="text-[11px] font-semibold uppercase tracking-wide text-amber-400">
                  Post-Import Handling
                </div>
                {clientType === 'qbittorrent' ? (
                  <div className="space-y-1.5">
                    <label htmlFor="dl-post-import-cat" className="block text-[11px] font-medium text-zinc-300">
                      Post-Import Category (optional)
                    </label>
                    <input
                      id="dl-post-import-cat"
                      type="text"
                      placeholder="e.g. guttarr-imported"
                      value={postImportCategory}
                      onChange={(e) => setPostImportCategory(e.target.value)}
                      className="w-full rounded-lg border border-zinc-700 bg-zinc-900 px-3 py-2 font-mono text-white"
                    />
                    <p className="text-[11px] text-zinc-500">
                      Moves completed torrents to this qBittorrent category after a clean import so
                      they keep seeding outside Guttarr&apos;s queue.
                    </p>
                  </div>
                ) : clientType === 'amule' ? (
                  <div className="space-y-2">
                    {[
                      {
                        value: 'clear_completed' as const,
                        title: 'Clear completed & keep sharing (Recommended)',
                        desc: 'Acknowledges the completed transfer in aMule queue while preserving the file in Incoming (hardlink-safe).',
                      },
                      {
                        value: 'delete' as const,
                        title: 'Remove & delete file from Incoming',
                        desc: 'Stops sharing and deletes the completed file from aMule after a clean import (requires aMule 3.2+).',
                      },
                      {
                        value: 'keep' as const,
                        title: 'Keep in completed queue',
                        desc: 'Leaves completed entries untouched in aMule.',
                      },
                    ].map((opt) => (
                      <label
                        key={opt.value}
                        className={`flex cursor-pointer items-start gap-2.5 rounded-lg border p-2.5 transition ${
                          postImportAction === opt.value
                            ? 'border-violet-500/40 bg-violet-500/10'
                            : 'border-zinc-800 bg-zinc-900/50 hover:border-zinc-700'
                        }`}
                      >
                        <input
                          type="radio"
                          name="amule-post-import"
                          value={opt.value}
                          checked={postImportAction === opt.value}
                          onChange={() => setPostImportAction(opt.value)}
                          className="mt-0.5 accent-amber-500"
                        />
                        <div>
                          <div className="font-medium text-zinc-200">{opt.title}</div>
                          <p className="mt-0.5 text-[11px] text-zinc-500">{opt.desc}</p>
                        </div>
                      </label>
                    ))}
                  </div>
                ) : (
                  <label className="flex cursor-pointer items-start gap-2.5">
                    <input
                      type="checkbox"
                      checked={removeCompleted}
                      onChange={(e) => setRemoveCompleted(e.target.checked)}
                      className="mt-0.5 h-4 w-4 accent-amber-500"
                    />
                    <div>
                      <div className="font-medium text-zinc-200">
                        Remove completed downloads after import
                      </div>
                      <p className="mt-0.5 text-[11px] text-zinc-500">
                        Deletes the downloaded NZB folder on disk and removes the entry from client
                        history once all comic files are imported cleanly.
                      </p>
                    </div>
                  </label>
                )}
              </div>

              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  disabled={saving}
                  onClick={closeModal}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-zinc-300 disabled:cursor-not-allowed disabled:opacity-40"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 font-semibold text-zinc-950 disabled:opacity-50"
                >
                  {saving ? 'Saving…' : editingClient ? 'Save Changes' : 'Save Client'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </section>
  );
}
