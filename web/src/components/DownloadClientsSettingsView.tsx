import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, type DownloadClientInfo } from '../lib/api';

interface DownloadClientsSettingsViewProps {
  isAdmin: boolean;
}

export function DownloadClientsSettingsView({ isAdmin }: DownloadClientsSettingsViewProps) {
  const [clients, setClients] = useState<DownloadClientInfo[]>([]);
  const [testMsg, setTestMsg] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [showAdd, setShowAdd] = useState(false);

  const [name, setName] = useState('qBittorrent');
  const [clientType, setClientType] = useState<'qbittorrent' | 'sabnzbd' | 'nzbget'>('qbittorrent');
  const [url, setUrl] = useState('http://qbittorrent:8080');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [category, setCategory] = useState('guttarr');
  const [priority, setPriority] = useState(1);

  const load = useCallback(async () => {
    const res = await api.listDownloadClients();
    setClients(res.clients);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  function onTypeChange(next: 'qbittorrent' | 'sabnzbd' | 'nzbget') {
    setClientType(next);
    if (next === 'qbittorrent') {
      setName('qBittorrent');
      setUrl('http://qbittorrent:8080');
    } else if (next === 'sabnzbd') {
      setName('SABnzbd');
      setUrl('http://sabnzbd:8080');
    } else {
      setName('NZBGet');
      setUrl('http://nzbget:6789');
    }
  }

  async function handleCreate(e: FormEvent) {
    e.preventDefault();
    await api.createDownloadClient({
      name,
      client_type: clientType,
      url,
      username,
      password,
      api_key: apiKey,
      category,
      priority,
      enabled: true,
    });
    setShowAdd(false);
    setPassword('');
    setApiKey('');
    await load();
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
    await load();
  }

  return (
    <div className="max-w-5xl space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Download Clients</h1>
          <p className="mt-1 text-xs text-zinc-400">
            Configure qBittorrent, SABnzbd, and NZBGet on your Docker network.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={() => setShowAdd(true)}
            className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
          >
            + Add Download Client
          </button>
        )}
      </div>

      {clients.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 p-10 text-center text-xs text-zinc-400">
          No download clients configured yet. Add qBittorrent, SABnzbd, or NZBGet.
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
          {clients.map((c) => (
            <div key={c.id} className="space-y-3 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5 text-xs">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold text-white">{c.name}</h2>
                <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono uppercase text-amber-400">
                  {c.client_type}
                </span>
              </div>
              <div className="truncate font-mono text-zinc-400">{c.url}</div>
              <div className="text-zinc-400">
                Category: <code className="font-mono text-zinc-200">{c.category}</code> · Priority:{' '}
                <strong className="text-zinc-200">{c.priority}</strong>
              </div>
              {testMsg[c.id] && (
                <p className={testMsg[c.id].ok ? 'text-emerald-400' : 'text-red-400'}>
                  {testMsg[c.id].text}
                </p>
              )}
              {isAdmin && (
                <div className="flex items-center justify-between border-t border-zinc-800 pt-2.5">
                  <button
                    type="button"
                    onClick={() => void handleTest(c.id)}
                    className="cursor-pointer text-amber-400 hover:underline"
                  >
                    Test Connection
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDelete(c.id)}
                    className="cursor-pointer text-red-400 hover:underline"
                  >
                    Delete
                  </button>
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {showAdd && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
          <div role="dialog" aria-modal="true" className="w-full max-w-md space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6">
            <div className="flex items-center justify-between">
              <h2 className="text-base font-semibold text-white">Add Download Client</h2>
              <button type="button" onClick={() => setShowAdd(false)} className="cursor-pointer text-xs text-zinc-400">
                Close ✕
              </button>
            </div>
            <form onSubmit={handleCreate} className="space-y-3 text-xs">
              <select
                value={clientType}
                onChange={(e) => onTypeChange(e.target.value as 'qbittorrent' | 'sabnzbd' | 'nzbget')}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
              >
                <option value="qbittorrent">qBittorrent (Torrent)</option>
                <option value="sabnzbd">SABnzbd (Usenet)</option>
                <option value="nzbget">NZBGet (Usenet)</option>
              </select>
              <input
                type="text"
                required
                placeholder="Client Name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
              />
              <input
                type="url"
                required
                placeholder="http://qbittorrent:8080"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
              />
              {clientType === 'sabnzbd' ? (
                <input
                  type="password"
                  required
                  placeholder="SABnzbd API Key"
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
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
                    placeholder="Password (optional)"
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
              <div className="flex justify-end gap-2 pt-2">
                <button type="button" onClick={() => setShowAdd(false)} className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-zinc-300">
                  Cancel
                </button>
                <button type="submit" className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 font-semibold text-zinc-950">
                  Save Client
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
