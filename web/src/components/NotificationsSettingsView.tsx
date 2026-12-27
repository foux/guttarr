import { useCallback, useEffect, useState } from 'react';
import { api, type NotificationChannel } from '../lib/api';

interface Props {
  isAdmin: boolean;
}

export function NotificationsSettingsView({ isAdmin }: Props) {
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [showForm, setShowForm] = useState(false);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [name, setName] = useState('');
  const [provider, setProvider] = useState<'discord' | 'gotify' | 'webhook'>('discord');
  const [url, setUrl] = useState('');
  const [token, setToken] = useState('');
  const [onGrab, setOnGrab] = useState(true);
  const [onImport, setOnImport] = useState(true);
  const [onNewIssue, setOnNewIssue] = useState(true);
  const [onError, setOnError] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.listNotifications();
      setChannels(res.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load notifications');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setFeedback(null);

    const trimmedName = name.trim();
    const trimmedUrl = url.trim();
    if (!trimmedName) {
      setError('Channel name is required.');
      return;
    }
    if (!trimmedUrl || (!trimmedUrl.startsWith('http://') && !trimmedUrl.startsWith('https://'))) {
      setError('Webhook / Server URL must start with http:// or https://.');
      return;
    }

    setSaving(true);
    try {
      await api.createNotification({
        name: trimmedName,
        provider,
        url: trimmedUrl,
        token: token.trim() || undefined,
        on_grab: onGrab,
        on_import: onImport,
        on_new_issue: onNewIssue,
        on_error: onError,
        enabled: true,
      });
      setName('');
      setUrl('');
      setToken('');
      setShowForm(false);
      setFeedback('Notification channel saved');
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create channel');
    } finally {
      setSaving(false);
    }
  }

  async function handleTest(ch: NotificationChannel) {
    setError(null);
    setFeedback(null);
    try {
      const res = await api.testNotification(ch.id);
      if (res.ok) {
        setFeedback(`${ch.name}: ${res.message}`);
      } else {
        setError(`${ch.name}: ${res.message}`);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Test failed');
    }
  }

  async function handleDelete(id: string) {
    setError(null);
    try {
      await api.deleteNotification(id);
      setChannels((prev) => prev.filter((c) => c.id !== id));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Delete failed');
    }
  }

  return (
    <div className="max-w-4xl space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight text-white">Notifications</h1>
          <p className="mt-1 text-sm text-zinc-400">
            Receive alerts on Discord, Gotify, or custom Webhooks when releases are grabbed, imported, or discovered.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={() => setShowForm((v) => !v)}
            className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
          >
            {showForm ? 'Close Form' : '+ Add Notification'}
          </button>
        )}
      </div>

      {feedback && (
        <div className="rounded-xl border border-emerald-500/40 bg-emerald-500/10 p-3 text-xs text-emerald-300">
          {feedback}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {showForm && isAdmin && (
        <form
          noValidate
          onSubmit={(e) => void handleCreate(e)}
          className="space-y-4 rounded-2xl border border-amber-500/40 bg-zinc-900/70 p-5"
        >
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs text-zinc-400">
              <span>Name</span>
              <input
                type="text"
                required
                placeholder="Discord #comics"
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
              />
            </label>
            <label className="space-y-1 text-xs text-zinc-400">
              <span>Provider</span>
              <select
                value={provider}
                onChange={(e) => setProvider(e.target.value as 'discord' | 'gotify' | 'webhook')}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
              >
                <option value="discord">Discord Webhook</option>
                <option value="gotify">Gotify</option>
                <option value="webhook">Generic Webhook (JSON POST)</option>
              </select>
            </label>
            <label className="space-y-1 text-xs text-zinc-400 sm:col-span-2">
              <span>Webhook / Server URL</span>
              <input
                type="text"
                inputMode="url"
                placeholder={
                  provider === 'discord'
                    ? 'https://discord.com/api/webhooks/...'
                    : provider === 'gotify'
                      ? 'https://gotify.example.com'
                      : 'https://hooks.example.com/guttarr'
                }
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
              />
            </label>
            {provider !== 'discord' && (
              <label className="space-y-1 text-xs text-zinc-400 sm:col-span-2">
                <span>{provider === 'gotify' ? 'App Token' : 'Optional Bearer Token'}</span>
                <input
                  type="password"
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
                />
              </label>
            )}
          </div>

          <div className="space-y-1.5">
            <div className="text-xs text-zinc-400">Trigger Events</div>
            <div className="flex flex-wrap gap-4 text-xs text-zinc-200">
              <label className="flex items-center gap-1.5">
                <input type="checkbox" checked={onGrab} onChange={(e) => setOnGrab(e.target.checked)} className="accent-amber-500" />
                On Grab
              </label>
              <label className="flex items-center gap-1.5">
                <input type="checkbox" checked={onImport} onChange={(e) => setOnImport(e.target.checked)} className="accent-amber-500" />
                On Import
              </label>
              <label className="flex items-center gap-1.5">
                <input type="checkbox" checked={onNewIssue} onChange={(e) => setOnNewIssue(e.target.checked)} className="accent-amber-500" />
                On New Issue
              </label>
              <label className="flex items-center gap-1.5">
                <input type="checkbox" checked={onError} onChange={(e) => setOnError(e.target.checked)} className="accent-amber-500" />
                On Error
              </label>
            </div>
          </div>

          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setShowForm(false)}
              className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-zinc-300 hover:bg-zinc-800"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={saving}
              className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
            >
              {saving ? 'Saving…' : 'Save Channel'}
            </button>
          </div>
        </form>
      )}

      {loading ? (
        <div className="text-sm text-zinc-500">Loading notification channels…</div>
      ) : channels.length === 0 ? (
        <div className="rounded-2xl border border-zinc-800 bg-zinc-900/50 p-10 text-center text-sm text-zinc-500">
          No notification channels configured yet.
        </div>
      ) : (
        <div className="space-y-3">
          {channels.map((ch) => (
            <div
              key={ch.id}
              className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-zinc-800 bg-zinc-900/60 p-4"
            >
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-semibold text-white">{ch.name}</span>
                  <span className="rounded-full bg-sky-500/15 px-2 py-0.5 font-mono text-[11px] uppercase text-sky-300">
                    {ch.provider}
                  </span>
                </div>
                <div className="flex flex-wrap gap-1.5 text-[11px] text-zinc-300">
                  {ch.on_grab && <span className="rounded bg-zinc-800 px-2 py-0.5">On Grab</span>}
                  {ch.on_import && <span className="rounded bg-zinc-800 px-2 py-0.5">On Import</span>}
                  {ch.on_new_issue && <span className="rounded bg-zinc-800 px-2 py-0.5">On New Issue</span>}
                  {ch.on_error && <span className="rounded bg-zinc-800 px-2 py-0.5">On Error</span>}
                </div>
              </div>
              {isAdmin && (
                <div className="flex gap-2">
                  <button
                    type="button"
                    onClick={() => void handleTest(ch)}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Test
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDelete(ch.id)}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-red-300 hover:bg-red-500/10"
                  >
                    Delete
                  </button>
                </div>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
