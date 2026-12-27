import { useCallback, useEffect, useState } from 'react';
import { api, type AuthStatus } from './lib/api';
import { LoginScreen, SetupScreen } from './components/AuthScreens';
import { RootFoldersView } from './components/RootFoldersView';
import { AuthSettingsView } from './components/AuthSettingsView';

type Section = 'root-folders' | 'auth-settings';

export function App() {
  const [status, setStatus] = useState<AuthStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [section, setSection] = useState<Section>('root-folders');
  const [rfCount, setRfCount] = useState<number | null>(null);

  const oidcError =
    typeof window !== 'undefined'
      ? new URLSearchParams(window.location.search).get('oidc_error')
      : null;

  const refreshStatus = useCallback(async () => {
    setError(null);
    try {
      const res = await api.getAuthStatus();
      setStatus(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to reach Guttarr API');
    }
  }, []);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  async function handleLogout() {
    await api.logout();
    await refreshStatus();
  }

  if (error) {
    return (
      <main className="flex min-h-screen items-center justify-center bg-zinc-950 p-6 text-zinc-100">
        <div role="alert" className="max-w-md rounded-2xl border border-red-500/40 bg-zinc-900 p-6 text-sm text-red-300">
          API unreachable: {error}
        </div>
      </main>
    );
  }

  if (!status) {
    return (
      <main className="flex min-h-screen items-center justify-center bg-zinc-950 text-sm text-zinc-500">
        Loading Guttarr…
      </main>
    );
  }

  if (status.needs_setup && !status.oidc_enabled) {
    return <SetupScreen onAuthenticated={refreshStatus} />;
  }

  if (!status.authenticated || !status.user) {
    return <LoginScreen status={status} oidcError={oidcError} onAuthenticated={refreshStatus} />;
  }

  const isAdmin = status.user.role === 'admin';

  return (
    <div className="flex min-h-screen bg-zinc-950 text-zinc-100">
      <aside className="hidden w-60 shrink-0 flex-col justify-between border-r border-zinc-800 bg-zinc-900/60 p-4 md:flex">
        <div className="space-y-6">
          <div className="flex items-center gap-2.5 px-2">
            <span className="inline-flex h-8 w-8 items-center justify-center rounded-xl bg-amber-500 font-bold text-zinc-950">
              G
            </span>
            <span className="text-base font-bold tracking-tight text-white">Guttarr</span>
          </div>

          <div className="space-y-2">
            <div className="px-2 text-xs font-semibold uppercase tracking-wider text-zinc-500">
              Library
            </div>
            <ul className="space-y-1 text-sm text-zinc-500">
              <li className="flex items-center justify-between rounded-lg px-3 py-2 opacity-60">
                <span>Series</span>
                <span className="font-mono text-xs">Phase 2</span>
              </li>
              <li className="flex items-center justify-between rounded-lg px-3 py-2 opacity-60">
                <span>Reading Lists</span>
                <span className="font-mono text-xs">Phase 3</span>
              </li>
              <li className="flex items-center justify-between rounded-lg px-3 py-2 opacity-60">
                <span>Activity &amp; Queue</span>
                <span className="font-mono text-xs">Phase 4</span>
              </li>
            </ul>
          </div>

          <div className="space-y-2 border-t border-zinc-800 pt-4">
            <div className="px-2 text-xs font-semibold uppercase tracking-wider text-zinc-500">
              Settings
            </div>
            <ul className="space-y-1 text-sm">
              <li>
                <button
                  type="button"
                  onClick={() => setSection('root-folders')}
                  className={`flex w-full cursor-pointer items-center justify-between rounded-lg px-3 py-2 text-left transition ${
                    section === 'root-folders'
                      ? 'bg-zinc-800 font-medium text-white'
                      : 'text-zinc-400 hover:bg-zinc-800/50 hover:text-zinc-200'
                  }`}
                >
                  <span>Root Folders</span>
                  {rfCount !== null && (
                    <span className="rounded bg-zinc-700 px-1.5 py-0.5 font-mono text-xs text-zinc-200">
                      {rfCount}
                    </span>
                  )}
                </button>
              </li>
              <li>
                <button
                  type="button"
                  onClick={() => setSection('auth-settings')}
                  className={`flex w-full cursor-pointer items-center justify-between rounded-lg px-3 py-2 text-left transition ${
                    section === 'auth-settings'
                      ? 'bg-zinc-800 font-medium text-white'
                      : 'text-zinc-400 hover:bg-zinc-800/50 hover:text-zinc-200'
                  }`}
                >
                  <span>Auth &amp; OIDC</span>
                  {status.oidc_enabled && <span className="h-2 w-2 rounded-full bg-emerald-400" />}
                </button>
              </li>
            </ul>
          </div>
        </div>

        <div className="flex items-center justify-between border-t border-zinc-800 pt-3">
          <div className="min-w-0">
            <div className="truncate text-xs font-semibold text-zinc-200">
              {status.user.display_name || status.user.username}
            </div>
            <div className="text-xs uppercase text-zinc-500">{status.user.role}</div>
          </div>
          <button
            type="button"
            onClick={() => void handleLogout()}
            className="cursor-pointer text-xs text-zinc-400 underline hover:text-white"
          >
            Sign out
          </button>
        </div>
      </aside>

      <main className="min-w-0 flex-1 p-6 sm:p-8">
        {section === 'root-folders' ? (
          <RootFoldersView isAdmin={isAdmin} onCountChange={setRfCount} />
        ) : (
          <AuthSettingsView isAdmin={isAdmin} />
        )}
      </main>
    </div>
  );
}
