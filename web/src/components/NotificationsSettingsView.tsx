import { useCallback, useEffect, useState } from 'react';
import { api, type NotificationChannel, type NotificationCoverStyle } from '../lib/api';

interface Props {
  isAdmin?: boolean;
}

function coverStyleBadgeLabel(style: NotificationCoverStyle | string): string {
  switch (style) {
    case 'large':
      return 'Large Cover';
    case 'none':
      return 'No Cover';
    default:
      return 'Thumbnail';
  }
}

export function NotificationsSettingsView({ isAdmin = true }: Props) {
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [showForm, setShowForm] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [name, setName] = useState('');
  const [provider, setProvider] = useState<'discord' | 'gotify' | 'webhook'>('discord');
  const [url, setUrl] = useState('');
  const [originalUrl, setOriginalUrl] = useState('');
  const [token, setToken] = useState('');
  const [hasExistingToken, setHasExistingToken] = useState(false);
  const [username, setUsername] = useState('');
  const [avatarUrl, setAvatarUrl] = useState('');
  const [coverStyle, setCoverStyle] = useState<NotificationCoverStyle>('thumbnail');
  const [onGrab, setOnGrab] = useState(true);
  const [onImport, setOnImport] = useState(true);
  const [onNewIssue, setOnNewIssue] = useState(true);
  const [onError, setOnError] = useState(false);
  const [enabled, setEnabled] = useState(true);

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

  function resetForm() {
    setEditingId(null);
    setName('');
    setProvider('discord');
    setUrl('');
    setOriginalUrl('');
    setToken('');
    setHasExistingToken(false);
    setUsername('');
    setAvatarUrl('');
    setCoverStyle('thumbnail');
    setOnGrab(true);
    setOnImport(true);
    setOnNewIssue(true);
    setOnError(false);
    setEnabled(true);
  }

  function openCreateForm() {
    if (saving) return;
    setError(null);
    setFeedback(null);
    if (showForm && editingId === null) {
      setShowForm(false);
      return;
    }
    resetForm();
    setShowForm(true);
  }

  function openEditForm(ch: NotificationChannel) {
    if (saving) return;
    setError(null);
    setFeedback(null);
    setEditingId(ch.id);
    setName(ch.name);
    setProvider(ch.provider);
    setUrl(ch.url);
    setOriginalUrl(ch.url);
    setToken('');
    setHasExistingToken(ch.has_token);
    setUsername(ch.username || '');
    setAvatarUrl(ch.avatar_url || '');
    setCoverStyle(ch.cover_style || 'thumbnail');
    setOnGrab(ch.on_grab);
    setOnImport(ch.on_import);
    setOnNewIssue(ch.on_new_issue);
    setOnError(ch.on_error);
    setEnabled(ch.enabled);
    setShowForm(true);
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setFeedback(null);

    const trimmedName = name.trim();
    const trimmedUrl = url.trim();
    const trimmedAvatar = avatarUrl.trim();
    if (!trimmedName) {
      setError('Channel name is required.');
      return;
    }
    if (
      (!trimmedUrl && editingId === null) ||
      (trimmedUrl && !trimmedUrl.startsWith('http://') && !trimmedUrl.startsWith('https://'))
    ) {
      setError('Webhook / Server URL must start with http:// or https://.');
      return;
    }
    if (
      trimmedUrl.includes('••••••••') &&
      (editingId === null || trimmedUrl !== originalUrl.trim())
    ) {
      setError('Enter the full webhook URL when modifying a masked URL.');
      return;
    }
    if (
      provider === 'discord' &&
      trimmedAvatar &&
      !trimmedAvatar.startsWith('http://') &&
      !trimmedAvatar.startsWith('https://')
    ) {
      setError('Custom Avatar URL must start with http:// or https://.');
      return;
    }

    const payload = {
      name: trimmedName,
      provider,
      url: trimmedUrl,
      token: token.trim() || undefined,
      username: provider === 'discord' ? username.trim() : '',
      avatar_url: provider === 'discord' ? trimmedAvatar : '',
      cover_style: provider === 'discord' ? coverStyle : 'thumbnail',
      on_grab: onGrab,
      on_import: onImport,
      on_new_issue: onNewIssue,
      on_error: onError,
      enabled,
    };

    setSaving(true);
    try {
      if (editingId) {
        await api.updateNotification(editingId, payload);
        setFeedback('Notification channel updated');
      } else {
        await api.createNotification(payload);
        setFeedback('Notification channel saved');
      }
      resetForm();
      setShowForm(false);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save channel');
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
      if (editingId === id) {
        resetForm();
        setShowForm(false);
      }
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
            Receive rich alerts on Discord, Gotify, or custom Webhooks when releases are grabbed, imported, or discovered.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            disabled={saving}
            onClick={openCreateForm}
            className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {showForm && editingId === null ? 'Close Form' : '+ Add Notification'}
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
          onSubmit={(e) => void handleSubmit(e)}
          className="space-y-4 rounded-2xl border border-amber-500/40 bg-zinc-900/70 p-5"
        >
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-sm font-semibold text-amber-400">
              {editingId ? `Edit Channel — ${name || 'Notification'}` : 'Add Notification Channel'}
            </h2>
          </div>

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
                  placeholder={editingId && hasExistingToken ? 'Leave blank to keep existing token' : ''}
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
                />
              </label>
            )}
          </div>

          {provider === 'discord' && (
            <div className="space-y-3 rounded-xl border border-indigo-500/30 bg-indigo-500/5 p-4">
              <div className="text-xs font-semibold text-indigo-300">Discord Appearance &amp; Embed Options</div>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs text-zinc-400">
                  <span>Webhook Username</span>
                  <input
                    type="text"
                    placeholder="Guttarr"
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  />
                </label>
                <label className="space-y-1 text-xs text-zinc-400">
                  <span>Cover Display</span>
                  <select
                    value={coverStyle}
                    onChange={(e) => setCoverStyle(e.target.value as NotificationCoverStyle)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  >
                    <option value="thumbnail">Thumbnail (Top-Right)</option>
                    <option value="large">Large Cover (Banner)</option>
                    <option value="none">None (Text Only)</option>
                  </select>
                </label>
                <div className="space-y-1 sm:col-span-2">
                  <label className="block space-y-1 text-xs text-zinc-400">
                    <span>Custom Avatar URL (Optional)</span>
                    <input
                      type="text"
                      inputMode="url"
                      placeholder="Defaults to official Guttarr icon"
                      value={avatarUrl}
                      onChange={(e) => setAvatarUrl(e.target.value)}
                      className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
                    />
                  </label>
                  <p className="text-[11px] text-zinc-500">
                    Album covers are uploaded directly as webhook attachments to avoid hotlink issues.
                  </p>
                </div>
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-4">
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

            <label className="flex items-center gap-2 text-xs text-zinc-200">
              <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} className="accent-amber-500" />
              Enabled
            </label>
          </div>

          <div className="flex justify-end gap-2">
            <button
              type="button"
              disabled={saving}
              onClick={() => {
                if (saving) return;
                resetForm();
                setShowForm(false);
              }}
              className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-zinc-300 hover:bg-zinc-800 disabled:cursor-not-allowed disabled:opacity-50"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={saving}
              className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400 disabled:opacity-50"
            >
              {saving ? 'Saving…' : editingId ? 'Save Changes' : 'Save Channel'}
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
              className={`flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-zinc-800 bg-zinc-900/60 p-4 ${
                ch.enabled ? '' : 'opacity-60'
              }`}
            >
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-semibold text-white">{ch.name}</span>
                  <span
                    className={`rounded-full px-2 py-0.5 font-mono text-[11px] uppercase ${
                      ch.provider === 'discord'
                        ? 'bg-indigo-500/20 text-indigo-300'
                        : 'bg-sky-500/15 text-sky-300'
                    }`}
                  >
                    {ch.provider}
                  </span>
                  {ch.provider === 'discord' && (
                    <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-300">
                      Cover: {coverStyleBadgeLabel(ch.cover_style)}
                    </span>
                  )}
                  {ch.provider === 'discord' && ch.username && (
                    <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[11px] text-zinc-300">
                      User: {ch.username}
                    </span>
                  )}
                  {!ch.enabled && (
                    <span className="rounded-full bg-red-500/15 px-2 py-0.5 text-[11px] text-red-300">
                      Disabled
                    </span>
                  )}
                </div>
                <div className="flex flex-wrap gap-1.5 text-[11px] text-zinc-300">
                  {ch.on_grab && <span className="rounded bg-zinc-800 px-2 py-0.5">On Grab</span>}
                  {ch.on_import && <span className="rounded bg-zinc-800 px-2 py-0.5">On Import</span>}
                  {ch.on_new_issue && <span className="rounded bg-zinc-800 px-2 py-0.5">On New Issue</span>}
                  {ch.on_error && <span className="rounded bg-zinc-800 px-2 py-0.5">On Error</span>}
                </div>
              </div>
              {isAdmin && (
                <div className="flex flex-wrap gap-2">
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => openEditForm(ch)}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    Edit
                  </button>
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
