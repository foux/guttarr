import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, type APIKeyInfo, type OIDCConfig, type SessionInfo, type User } from '../lib/api';
import { ModalDialog } from './ModalDialog';

interface AuthSettingsViewProps {
  isAdmin?: boolean;
}

export function AuthSettingsView(_props: AuthSettingsViewProps = {}) {
  const [currentUser, setCurrentUser] = useState<User | null>(null);
  const [statusError, setStatusError] = useState<string | null>(null);

  const [oidc, setOIDC] = useState<OIDCConfig | null>(null);
  const [oidcDraft, setOIDCDraft] = useState<OIDCConfig | null>(null);
  const [oidcModalOpen, setOIDCModalOpen] = useState(false);
  const [clientSecret, setClientSecret] = useState('');
  const [redirectURI, setRedirectURI] = useState('');
  const [oidcMessage, setOIDCMessage] = useState<string | null>(null);
  const [oidcError, setOIDCError] = useState<string | null>(() =>
    typeof window !== 'undefined'
      ? new URLSearchParams(window.location.search).get('oidc_error')
      : null,
  );

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [pwdMessage, setPwdMessage] = useState<string | null>(null);
  const [pwdError, setPwdError] = useState<string | null>(null);

  const [keys, setKeys] = useState<APIKeyInfo[]>([]);
  const [newKeyName, setNewKeyName] = useState('Prowlarr');
  const [createdRawKey, setCreatedRawKey] = useState<string | null>(null);

  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [currentSessionID, setCurrentSessionID] = useState<string | undefined>();

  const refreshAccountAndSessions = useCallback(async () => {
    const [statusResult, sessRes] = await Promise.allSettled([
      api.getAuthStatus(),
      api.listSessions(),
    ]);
    if (statusResult.status === 'fulfilled' && statusResult.value.user) {
      setCurrentUser(statusResult.value.user);
      setStatusError(null);
    } else {
      setCurrentUser(null);
      setStatusError(
        statusResult.status === 'rejected' && statusResult.reason instanceof Error
          ? statusResult.reason.message
          : 'Failed to load current account status.',
      );
    }
    if (sessRes.status === 'fulfilled') {
      setSessions(sessRes.value.sessions);
      setCurrentSessionID(sessRes.value.current_session_id);
    }
  }, []);

  const loadAll = useCallback(async () => {
    const [, keysRes, oidcRes] = await Promise.all([
      refreshAccountAndSessions(),
      api.listAPIKeys(),
      api.getOIDCConfig(),
    ]);
    setKeys(keysRes.keys);
    setOIDC(oidcRes.config);
    setOIDCDraft(oidcRes.config);
    setRedirectURI(oidcRes.redirect_uri);
  }, [refreshAccountAndSessions]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  async function handleSaveOIDC(e: FormEvent) {
    e.preventDefault();
    if (!oidcDraft) return;
    setOIDCMessage(null);
    setOIDCError(null);
    try {
      const res = await api.updateOIDCConfig({
        enabled: oidcDraft.enabled,
        display_name: oidcDraft.display_name,
        issuer_url: oidcDraft.issuer_url,
        client_id: oidcDraft.client_id,
        client_secret: clientSecret || undefined,
        scopes: oidcDraft.scopes,
        admin_group: oidcDraft.admin_group,
        auto_register: oidcDraft.auto_register,
      });
      setOIDC(res.config);
      setOIDCDraft(res.config);
      setClientSecret('');
      setOIDCMessage('OIDC configuration saved.');
      setOIDCModalOpen(false);
    } catch (err) {
      setOIDCError(err instanceof Error ? err.message : 'Failed to save OIDC config');
    }
  }

  async function handleTestOIDC() {
    const issuer = (oidcModalOpen ? oidcDraft?.issuer_url : oidc?.issuer_url) ?? '';
    if (!issuer) return;
    setOIDCMessage(null);
    setOIDCError(null);
    try {
      const res = await api.testOIDC(issuer);
      setOIDCMessage(`Discovery OK (${res.authorization_endpoint})`);
    } catch (err) {
      setOIDCError(err instanceof Error ? err.message : 'OIDC discovery failed');
    }
  }

  async function handleUnlinkOIDC() {
    setOIDCMessage(null);
    setOIDCError(null);
    try {
      await api.unlinkOIDC();
      setOIDCMessage('OIDC identity unlinked from your account.');
      await refreshAccountAndSessions();
    } catch (err) {
      setOIDCError(err instanceof Error ? err.message : 'Failed to unlink OIDC identity');
    }
  }

  async function handleChangePassword(e: FormEvent) {
    e.preventDefault();
    setPwdMessage(null);
    setPwdError(null);
    if (newPassword.length < 8) {
      setPwdError('New password must be at least 8 characters long.');
      return;
    }
    if (newPassword !== confirmPassword) {
      setPwdError('New passwords do not match.');
      return;
    }
    try {
      await api.changePassword(currentPassword, newPassword);
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      setPwdMessage('Password updated. All other active sessions have been signed out.');
      await refreshAccountAndSessions();
    } catch (err) {
      setPwdError(err instanceof Error ? err.message : 'Failed to update password');
    }
  }

  async function handleCreateKey(e: FormEvent) {
    e.preventDefault();
    const res = await api.createAPIKey(newKeyName);
    setCreatedRawKey(res.raw_key);
    setNewKeyName('');
    const list = await api.listAPIKeys();
    setKeys(list.keys);
  }

  async function handleDeleteKey(id: string) {
    await api.deleteAPIKey(id);
    const list = await api.listAPIKeys();
    setKeys(list.keys);
  }

  async function handleRevokeSession(id: string) {
    await api.revokeSession(id);
    const res = await api.listSessions();
    setSessions(res.sessions);
  }

  const hasPassword = currentUser?.has_password ?? true;

  return (
    <div className="space-y-5">
      {statusError && (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs text-red-300"
        >
          <span>Account status unavailable: {statusError}</span>
          <button
            type="button"
            onClick={() => void refreshAccountAndSessions()}
            className="cursor-pointer rounded-lg border border-red-400/40 px-3 py-1 font-medium text-red-200 hover:bg-red-500/20"
          >
            Retry
          </button>
        </div>
      )}

      {/* Compact OIDC Summary Card */}
      {oidc && (
        <section className="space-y-3.5 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-sm font-semibold text-white">OpenID Connect (SSO)</h2>
                <span
                  className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${
                    oidc.enabled
                      ? 'bg-emerald-500/15 text-emerald-300'
                      : 'bg-zinc-800 text-zinc-400'
                  }`}
                >
                  {oidc.enabled ? 'Enabled' : 'Disabled'}
                </span>
              </div>
              <p className="mt-1 truncate text-xs text-zinc-400">
                {oidc.enabled && oidc.issuer_url ? (
                  <>
                    <span className="font-medium text-zinc-200">{oidc.display_name || 'OIDC'}</span>
                    {' · '}
                    <code className="font-mono text-zinc-400">{oidc.issuer_url}</code>
                  </>
                ) : (
                  'Authentik, Authelia, Keycloak, Pocket ID, or any OIDC-compliant IdP (PKCE S256).'
                )}
              </p>
            </div>

            <div className="flex shrink-0 flex-wrap items-center gap-2">
              {oidc.issuer_url && (
                <button
                  type="button"
                  onClick={() => void handleTestOIDC()}
                  className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1.5 text-xs font-medium text-zinc-300 hover:bg-zinc-800 hover:text-white"
                >
                  Test Discovery
                </button>
              )}
              <button
                type="button"
                onClick={() => setOIDCModalOpen(true)}
                className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
              >
                Configure OIDC
              </button>
            </div>
          </div>

          {currentUser && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5 text-xs">
              <div>
                <span className="font-medium text-zinc-300">Your OIDC Identity: </span>
                {currentUser.oidc_issuer ? (
                  <span className="font-mono text-emerald-400">
                    Linked ({currentUser.oidc_issuer})
                  </span>
                ) : (
                  <span className="text-zinc-500">Not linked</span>
                )}
              </div>
              <div>
                {currentUser.oidc_issuer ? (
                  <button
                    type="button"
                    disabled={!hasPassword}
                    title={
                      hasPassword
                        ? 'Detach OIDC identity from this account'
                        : 'Set a local password first before unlinking OIDC'
                    }
                    onClick={() => void handleUnlinkOIDC()}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1 text-xs text-red-300 hover:bg-red-500/10 disabled:cursor-not-allowed disabled:opacity-40"
                  >
                    Unlink OIDC
                  </button>
                ) : (
                  oidc.enabled &&
                  oidc.issuer_url &&
                  oidc.client_id && (
                    <a
                      href="/api/v1/auth/oidc/login?mode=link"
                      className="inline-flex items-center rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-1 text-xs font-medium text-amber-300 hover:bg-amber-500/20"
                    >
                      Link with {oidc.display_name || 'SSO'}
                    </a>
                  )
                )}
              </div>
            </div>
          )}

          {oidcMessage && !oidcModalOpen && (
            <p className="text-xs font-medium text-emerald-400">{oidcMessage}</p>
          )}
          {oidcError && !oidcModalOpen && (
            <p role="alert" className="text-xs font-medium text-red-400">
              {oidcError}
            </p>
          )}
        </section>
      )}

      {/* Local Password + API Keys side-by-side */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {currentUser && (
          <form
            onSubmit={handleChangePassword}
            className="flex flex-col space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5"
          >
            <div>
              <h2 className="text-sm font-semibold text-white">Local Password</h2>
              <p className="mt-0.5 text-xs text-zinc-400">
                {hasPassword
                  ? 'Updating your password revokes all other active sessions.'
                  : 'Set a local fallback password for this OIDC-created account.'}
              </p>
            </div>

            <div className="space-y-3 text-xs">
              {hasPassword && (
                <label className="block space-y-1 text-zinc-400">
                  <span className="font-medium">Current Password</span>
                  <input
                    type="password"
                    required
                    autoComplete="current-password"
                    value={currentPassword}
                    onChange={(e) => setCurrentPassword(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  />
                </label>
              )}
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-zinc-400">
                  <span className="font-medium">New Password</span>
                  <input
                    type="password"
                    required
                    minLength={8}
                    maxLength={256}
                    autoComplete="new-password"
                    value={newPassword}
                    onChange={(e) => setNewPassword(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  />
                </label>
                <label className="space-y-1 text-zinc-400">
                  <span className="font-medium">Confirm New Password</span>
                  <input
                    type="password"
                    required
                    minLength={8}
                    maxLength={256}
                    autoComplete="new-password"
                    value={confirmPassword}
                    onChange={(e) => setConfirmPassword(e.target.value)}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  />
                </label>
              </div>
            </div>

            {pwdMessage && <p className="text-xs font-medium text-emerald-400">{pwdMessage}</p>}
            {pwdError && (
              <p role="alert" className="text-xs font-medium text-red-400">
                {pwdError}
              </p>
            )}

            <div className="mt-auto flex justify-end pt-1">
              <button
                type="submit"
                className="cursor-pointer rounded-lg bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-100 hover:bg-zinc-700"
              >
                Update Password
              </button>
            </div>
          </form>
        )}

        {/* API Keys */}
        <section className="flex flex-col space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
          <div>
            <h2 className="text-sm font-semibold text-white">API Keys</h2>
            <p className="mt-0.5 text-xs text-zinc-400">
              Pass via <code className="font-mono text-amber-400">X-Api-Key</code> header for
              Prowlarr, webhooks, and scripts.
            </p>
          </div>

          <form onSubmit={handleCreateKey} className="flex gap-2">
            <input
              type="text"
              required
              value={newKeyName}
              onChange={(e) => setNewKeyName(e.target.value)}
              placeholder="Key label (e.g. Prowlarr)"
              className="min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-white"
            />
            <button
              type="submit"
              className="shrink-0 cursor-pointer rounded-lg bg-zinc-800 px-3.5 py-2 text-xs font-medium text-zinc-100 hover:bg-zinc-700"
            >
              Generate
            </button>
          </form>

          {createdRawKey && (
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-xs">
              <div className="font-semibold text-amber-300">
                Copy this API key now — it will not be shown again:
              </div>
              <code className="mt-1 block break-all font-mono text-zinc-100">{createdRawKey}</code>
            </div>
          )}

          {keys.length > 0 && (
            <ul className="divide-y divide-zinc-800 overflow-hidden rounded-xl border border-zinc-800 bg-zinc-950/50 text-xs">
              {keys.map((k) => (
                <li key={k.id} className="flex items-center justify-between px-3.5 py-2.5">
                  <div>
                    <span className="font-medium text-zinc-200">{k.name}</span>
                    <span className="ml-2 font-mono text-zinc-500">{k.key_prefix}</span>
                  </div>
                  <button
                    type="button"
                    onClick={() => void handleDeleteKey(k.id)}
                    className="cursor-pointer text-red-400 hover:underline"
                  >
                    Revoke
                  </button>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>

      {/* Active Sessions */}
      <section className="space-y-3 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
        <h2 className="text-sm font-semibold text-white">Active Sessions</h2>
        <div className="overflow-x-auto rounded-xl border border-zinc-800 bg-zinc-950/50">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-800 bg-zinc-950/70 text-zinc-400">
              <tr>
                <th className="px-4 py-2.5 font-medium">Client</th>
                <th className="px-4 py-2.5 font-medium">Method</th>
                <th className="px-4 py-2.5 font-medium">IP</th>
                <th className="px-4 py-2.5 text-right font-medium">Action</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-800">
              {sessions.map((s) => (
                <tr key={s.id}>
                  <td className="max-w-xs truncate px-4 py-2.5 text-zinc-200">
                    {s.user_agent || 'Browser'}
                    {s.id === currentSessionID && (
                      <span className="ml-2 rounded-full bg-emerald-500/15 px-2 py-0.5 text-emerald-400">
                        Current
                      </span>
                    )}
                  </td>
                  <td className="px-4 py-2.5 font-mono uppercase text-zinc-400">{s.auth_method}</td>
                  <td className="px-4 py-2.5 font-mono text-zinc-400">{s.ip_address}</td>
                  <td className="px-4 py-2.5 text-right">
                    {s.id === currentSessionID ? (
                      <span className="text-zinc-500">—</span>
                    ) : (
                      <button
                        type="button"
                        onClick={() => void handleRevokeSession(s.id)}
                        className="cursor-pointer text-red-400 hover:underline"
                      >
                        Revoke
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      {/* Configure OIDC Modal */}
      <ModalDialog
        open={oidcModalOpen && Boolean(oidcDraft)}
        onClose={() => setOIDCModalOpen(false)}
        ariaLabel="Configure OpenID Connect"
        maxWidthClass="max-w-lg"
      >
        {oidcDraft && (
          <>
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">Configure OpenID Connect (OIDC)</h3>
              <button
                type="button"
                onClick={() => setOIDCModalOpen(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleSaveOIDC} className="space-y-4 text-xs">
              <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-200">
                <input
                  type="checkbox"
                  checked={oidcDraft.enabled}
                  onChange={(e) => setOIDCDraft({ ...oidcDraft, enabled: e.target.checked })}
                  className="h-4 w-4 accent-amber-500"
                />
                <span className="font-medium">Enable OIDC SSO</span>
              </label>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-1">
                  <label className="block font-medium text-zinc-400">Display Name</label>
                  <input
                    type="text"
                    value={oidcDraft.display_name}
                    onChange={(e) => setOIDCDraft({ ...oidcDraft, display_name: e.target.value })}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
                  />
                </div>
                <div className="space-y-1">
                  <label className="block font-medium text-zinc-400">Client ID</label>
                  <input
                    type="text"
                    value={oidcDraft.client_id}
                    onChange={(e) => setOIDCDraft({ ...oidcDraft, client_id: e.target.value })}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-sm text-white"
                  />
                </div>
                <div className="space-y-1 sm:col-span-2">
                  <label className="block font-medium text-zinc-400">Issuer URL</label>
                  <input
                    type="url"
                    value={oidcDraft.issuer_url}
                    onChange={(e) => setOIDCDraft({ ...oidcDraft, issuer_url: e.target.value })}
                    placeholder="https://auth.example.com/application/o/guttarr/"
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-sm text-white"
                  />
                </div>
                <div className="space-y-1 sm:col-span-2">
                  <label className="block font-medium text-zinc-400">
                    Client Secret{' '}
                    {oidcDraft.has_secret ? '(stored — leave blank to keep)' : '(optional with PKCE)'}
                  </label>
                  <input
                    type="password"
                    value={clientSecret}
                    onChange={(e) => setClientSecret(e.target.value)}
                    placeholder={oidcDraft.has_secret ? '••••••••••••••••' : ''}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-sm text-white"
                  />
                </div>
                <div className="space-y-1 sm:col-span-2">
                  <label className="block font-medium text-zinc-400">Callback / Redirect URI</label>
                  <input
                    type="text"
                    readOnly
                    value={redirectURI}
                    className="w-full rounded-lg border border-zinc-800 bg-zinc-950 px-3 py-2 font-mono text-xs text-zinc-400"
                  />
                </div>
                <div className="space-y-1">
                  <label className="block font-medium text-zinc-400">Scopes</label>
                  <input
                    type="text"
                    value={oidcDraft.scopes}
                    onChange={(e) => setOIDCDraft({ ...oidcDraft, scopes: e.target.value })}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
                  />
                </div>
                <div className="space-y-1">
                  <label className="block font-medium text-zinc-400">
                    Required Group Claim (Optional)
                  </label>
                  <input
                    type="text"
                    value={oidcDraft.admin_group}
                    onChange={(e) => setOIDCDraft({ ...oidcDraft, admin_group: e.target.value })}
                    placeholder="guttarr-admins"
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-xs text-white"
                  />
                </div>
                <div className="space-y-1.5 sm:col-span-2">
                  <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-200">
                    <input
                      type="checkbox"
                      checked={oidcDraft.auto_register}
                      onChange={(e) =>
                        setOIDCDraft({ ...oidcDraft, auto_register: e.target.checked })
                      }
                      className="accent-amber-500"
                    />
                    <span className="font-medium">Auto-register new OIDC users</span>
                  </label>
                  <p className="text-[11px] text-zinc-500">
                    Disabled by default. Unknown OIDC subjects never implicitly bind to existing
                    local accounts.
                  </p>
                </div>
              </div>

              {oidcMessage && <p className="text-xs font-medium text-emerald-400">{oidcMessage}</p>}
              {oidcError && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {oidcError}
                </p>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  onClick={() => void handleTestOIDC()}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Test Discovery (.well-known)
                </button>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setOIDCModalOpen(false)}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-zinc-300"
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                  >
                    Save OIDC Settings
                  </button>
                </div>
              </div>
            </form>
          </>
        )}
      </ModalDialog>
    </div>
  );
}
