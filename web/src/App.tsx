import { useCallback, useEffect, useState } from 'react';
import { api, type AuthStatus } from './lib/api';
import { LoginScreen, SetupScreen } from './components/AuthScreens';
import { RootFoldersView } from './components/RootFoldersView';
import { AuthSettingsView } from './components/AuthSettingsView';
import { LibraryView } from './components/LibraryView';
import { SeriesDetailView } from './components/SeriesDetailView';
import { AddSeriesView } from './components/AddSeriesView';
import { ImportLibraryView } from './components/ImportLibraryView';
import { ProvidersSettingsView } from './components/ProvidersSettingsView';
import { FileManagementSettingsView } from './components/FileManagementSettingsView';
import { ReadingListsView } from './components/ReadingListsView';
import { IndexersSettingsView } from './components/IndexersSettingsView';
import { DownloadClientsSettingsView } from './components/DownloadClientsSettingsView';
import { ActivityQueueView } from './components/ActivityQueueView';
import { CalendarView } from './components/CalendarView';
import { AutomationSettingsView } from './components/AutomationSettingsView';
import { NotificationsSettingsView } from './components/NotificationsSettingsView';
import { JobProgressToast } from './components/JobProgressToast';

type Section =
  | 'library'
  | 'series-detail'
  | 'add-series'
  | 'import-library'
  | 'calendar'
  | 'reading-lists'
  | 'activity'
  | 'root-folders'
  | 'providers'
  | 'file-management'
  | 'indexers'
  | 'download-clients'
  | 'automation'
  | 'notifications'
  | 'auth-settings';

export function App() {
  const [status, setStatus] = useState<AuthStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [section, setSection] = useState<Section>('library');
  const [selectedSeriesId, setSelectedSeriesId] = useState<string | null>(null);
  const [rfCount, setRfCount] = useState<number | null>(null);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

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
    setMobileMenuOpen(false);
    await api.logout();
    await refreshStatus();
  }

  function selectSection(next: Section) {
    setSection(next);
    setMobileMenuOpen(false);
  }

  function openSeries(id: string) {
    setSelectedSeriesId(id);
    setSection('series-detail');
    setMobileMenuOpen(false);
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

  const currentUser = status.user;
  const isAdmin = currentUser.role === 'admin';

  const navBtnClass = (active: boolean) =>
    `flex w-full cursor-pointer items-center justify-between rounded-lg px-3 py-2 text-left transition ${
      active ? 'bg-zinc-800 font-medium text-white' : 'text-zinc-400 hover:bg-zinc-800/50 hover:text-zinc-200'
    }`;

  const renderNav = (showClose: boolean) => (
    <>
      <div className="space-y-6">
        <div className="flex items-center justify-between px-2">
          <div className="flex items-center gap-2.5">
            <span className="inline-flex h-8 w-8 items-center justify-center rounded-xl bg-amber-500 font-bold text-zinc-950">
              G
            </span>
            <span className="text-base font-bold tracking-tight text-white">Guttarr</span>
          </div>
          {showClose && (
            <button
              type="button"
              onClick={() => setMobileMenuOpen(false)}
              aria-label="Close navigation menu"
              className="cursor-pointer rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-800 hover:text-white"
            >
              ✕
            </button>
          )}
        </div>

        <div className="space-y-2">
          <div className="px-2 text-xs font-semibold uppercase tracking-wider text-zinc-500">
            Library
          </div>
          <ul className="space-y-1 text-sm">
            <li>
              <button
                type="button"
                onClick={() => selectSection('library')}
                className={navBtnClass(section === 'library' || section === 'series-detail')}
              >
                <span>Series</span>
              </button>
            </li>
            {isAdmin && (
              <>
                <li>
                  <button
                    type="button"
                    onClick={() => selectSection('add-series')}
                    className={navBtnClass(section === 'add-series')}
                  >
                    <span>Add Series</span>
                  </button>
                </li>
                <li>
                  <button
                    type="button"
                    onClick={() => selectSection('import-library')}
                    className={navBtnClass(section === 'import-library')}
                  >
                    <span>Import Existing</span>
                  </button>
                </li>
              </>
            )}
            <li>
              <button
                type="button"
                onClick={() => selectSection('calendar')}
                className={navBtnClass(section === 'calendar')}
              >
                <span>Calendar</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('reading-lists')}
                className={navBtnClass(section === 'reading-lists')}
              >
                <span>Reading Lists</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('activity')}
                className={navBtnClass(section === 'activity')}
              >
                <span>Activity &amp; Queue</span>
              </button>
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
                onClick={() => selectSection('root-folders')}
                className={navBtnClass(section === 'root-folders')}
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
                onClick={() => selectSection('providers')}
                className={navBtnClass(section === 'providers')}
              >
                <span>Metadata Providers</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('file-management')}
                className={navBtnClass(section === 'file-management')}
              >
                <span>File Management</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('indexers')}
                className={navBtnClass(section === 'indexers')}
              >
                <span>Indexers &amp; Prowlarr</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('download-clients')}
                className={navBtnClass(section === 'download-clients')}
              >
                <span>Download Clients</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('automation')}
                className={navBtnClass(section === 'automation')}
              >
                <span>Automation &amp; Tasks</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('notifications')}
                className={navBtnClass(section === 'notifications')}
              >
                <span>Notifications</span>
              </button>
            </li>
            <li>
              <button
                type="button"
                onClick={() => selectSection('auth-settings')}
                className={navBtnClass(section === 'auth-settings')}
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
            {currentUser.display_name || currentUser.username}
          </div>
          <div className="text-xs uppercase text-zinc-500">{currentUser.role}</div>
        </div>
        <button
          type="button"
          onClick={() => void handleLogout()}
          className="cursor-pointer text-xs text-zinc-400 underline hover:text-white"
        >
          Sign out
        </button>
      </div>
    </>
  );

  return (
    <div className="flex min-h-screen flex-col bg-zinc-950 text-zinc-100 md:flex-row">
      {/* Mobile Top Header */}
      <header className="sticky top-0 z-30 flex items-center justify-between border-b border-zinc-800 bg-zinc-900/95 px-4 py-3 backdrop-blur md:hidden">
        <div className="flex items-center gap-3">
          <button
            type="button"
            onClick={() => setMobileMenuOpen(true)}
            aria-label="Open navigation menu"
            className="inline-flex h-9 w-9 cursor-pointer items-center justify-center rounded-lg border border-zinc-700 bg-zinc-800 text-zinc-100 hover:bg-zinc-700"
          >
            <svg className="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
              <path strokeLinecap="round" strokeLinejoin="round" d="M4 6h16M4 12h16M4 18h16" />
            </svg>
          </button>
          <div className="flex items-center gap-2">
            <span className="inline-flex h-7 w-7 items-center justify-center rounded-lg bg-amber-500 text-xs font-bold text-zinc-950">
              G
            </span>
            <span className="text-sm font-bold tracking-tight text-white">Guttarr</span>
          </div>
        </div>
        <button
          type="button"
          onClick={() => void handleLogout()}
          className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1 text-xs text-zinc-300 hover:bg-zinc-800"
        >
          Sign out
        </button>
      </header>

      {/* Mobile Slide-Over Drawer */}
      {mobileMenuOpen && (
        <div className="fixed inset-0 z-40 flex md:hidden" role="dialog" aria-modal="true" aria-label="Navigation menu">
          <div className="fixed inset-0 bg-black/70" onClick={() => setMobileMenuOpen(false)} />
          <aside className="relative z-50 flex w-64 max-w-[80vw] flex-col justify-between border-r border-zinc-800 bg-zinc-900 p-4 shadow-2xl">
            {renderNav(true)}
          </aside>
        </div>
      )}

      {/* Desktop Sidebar */}
      <aside className="hidden w-60 shrink-0 flex-col justify-between border-r border-zinc-800 bg-zinc-900/60 p-4 md:flex">
        {renderNav(false)}
      </aside>

      <main className="min-w-0 flex-1 p-5 sm:p-8">
        {section === 'library' && (
          <LibraryView
            isAdmin={isAdmin}
            onSelectSeries={openSeries}
            onAddSeries={() => selectSection('add-series')}
            onImportExisting={() => selectSection('import-library')}
          />
        )}
        {section === 'series-detail' && selectedSeriesId && (
          <SeriesDetailView
            seriesId={selectedSeriesId}
            isAdmin={isAdmin}
            onBack={() => selectSection('library')}
          />
        )}
        {section === 'add-series' && <AddSeriesView onAdded={openSeries} />}
        {section === 'import-library' && <ImportLibraryView onImported={openSeries} />}
        {section === 'calendar' && <CalendarView onOpenSeries={openSeries} />}
        {section === 'reading-lists' && <ReadingListsView isAdmin={isAdmin} />}
        {section === 'activity' && <ActivityQueueView />}
        {section === 'root-folders' && (
          <RootFoldersView isAdmin={isAdmin} onCountChange={setRfCount} />
        )}
        {section === 'providers' && <ProvidersSettingsView isAdmin={isAdmin} />}
        {section === 'file-management' && <FileManagementSettingsView isAdmin={isAdmin} />}
        {section === 'indexers' && <IndexersSettingsView isAdmin={isAdmin} />}
        {section === 'download-clients' && <DownloadClientsSettingsView isAdmin={isAdmin} />}
        {section === 'automation' && <AutomationSettingsView isAdmin={isAdmin} />}
        {section === 'notifications' && <NotificationsSettingsView isAdmin={isAdmin} />}
        {section === 'auth-settings' && <AuthSettingsView isAdmin={isAdmin} />}
      </main>
      <JobProgressToast />
    </div>
  );
}
