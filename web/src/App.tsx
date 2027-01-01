import { useCallback, useEffect, useState, type MouseEvent } from 'react';
import { api, type AuthStatus } from './lib/api';
import {
  parseRoute,
  routeTitle,
  routeToPath,
  type AppRoute,
  type Section,
  type SettingsTab,
} from './lib/router';
import { LoginScreen, SetupScreen } from './components/AuthScreens';
import { LibraryView } from './components/LibraryView';
import { SeriesDetailView } from './components/SeriesDetailView';
import { AddSeriesView } from './components/AddSeriesView';
import { ImportLibraryView } from './components/ImportLibraryView';
import { ReadingListsView } from './components/ReadingListsView';
import { ActivityQueueView } from './components/ActivityQueueView';
import { WantedView } from './components/WantedView';
import { CalendarView } from './components/CalendarView';
import { SettingsView } from './components/SettingsView';
import { JobProgressToast } from './components/JobProgressToast';
import { GuttarrIcon } from './components/GuttarrIcon';

function currentBrowserRoute(): AppRoute {
  if (typeof window === 'undefined') {
    return { section: 'library' };
  }
  return parseRoute(window.location.pathname);
}

export function App() {
  const [status, setStatus] = useState<AuthStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [route, setRoute] = useState<AppRoute>(currentBrowserRoute);
  const [wantedCount, setWantedCount] = useState<number | null>(null);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  const section = route.section;
  const selectedSeriesId = route.seriesId ?? null;
  const activeSettingsTab: SettingsTab = route.settingsTab ?? 'libraries';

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

  // Sync browser Back / Forward navigation with React route state.
  useEffect(() => {
    const onPopState = () => {
      setRoute(currentBrowserRoute());
      setMobileMenuOpen(false);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  // Keep document title in sync with active route.
  useEffect(() => {
    document.title = routeTitle(route);
  }, [route]);

  const navigate = useCallback((next: AppRoute, opts?: { replace?: boolean }) => {
    const targetPath = routeToPath(next);
    if (typeof window !== 'undefined') {
      const currentPath = window.location.pathname;
      const sameLogicalRoute =
        currentPath === targetPath ||
        (currentPath === '/' && targetPath === '/series');
      if (opts?.replace || sameLogicalRoute) {
        if (currentPath !== targetPath) {
          window.history.replaceState(null, '', targetPath);
        }
      } else {
        window.history.pushState(null, '', targetPath);
      }
      if (typeof window.scrollTo === 'function' && !/jsdom/i.test(navigator.userAgent)) {
        window.scrollTo(0, 0);
      }
    }
    setRoute(next);
    setMobileMenuOpen(false);
  }, []);

  const selectSection = useCallback(
    (next: Exclude<Section, 'series-detail'>) => {
      if (next === 'settings') {
        navigate({ section: 'settings', settingsTab: 'libraries' });
        return;
      }
      navigate({ section: next });
    },
    [navigate],
  );

  const selectSettingsTab = useCallback(
    (tab: SettingsTab) => {
      navigate({ section: 'settings', settingsTab: tab });
    },
    [navigate],
  );

  const openSeries = useCallback(
    (id: string) => {
      navigate({ section: 'series-detail', seriesId: id });
    },
    [navigate],
  );

  const isAuthenticatedUser = Boolean(status?.authenticated && status.user);
  useEffect(() => {
    if (!isAuthenticatedUser) {
      setWantedCount(null);
      return;
    }
    let cancelled = false;
    api
      .listWanted({ release_filter: 'released' })
      .then((res) => {
        if (!cancelled && typeof res.counts?.released === 'number') {
          setWantedCount(res.counts.released);
        }
      })
      .catch(() => {
        // Non-fatal sidebar badge fetch.
      });
    return () => {
      cancelled = true;
    };
  }, [isAuthenticatedUser]);

  async function handleLogout() {
    setMobileMenuOpen(false);
    await api.logout();
    await refreshStatus();
  }

  function handleNavClick(
    e: MouseEvent<HTMLAnchorElement>,
    target: Exclude<Section, 'series-detail'>,
  ) {
    // Let Ctrl/Cmd/Shift/Alt/middle-click open in a new tab natively.
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
      return;
    }
    e.preventDefault();
    selectSection(target);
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

  if (status.needs_setup && (!status.oidc_enabled || !status.oidc_auto_register)) {
    return <SetupScreen oidcError={oidcError} onAuthenticated={refreshStatus} />;
  }

  if (!status.authenticated || !status.user) {
    return <LoginScreen status={status} oidcError={oidcError} onAuthenticated={refreshStatus} />;
  }

  const currentUser = status.user;
  const isAdmin = true;

  const navLinkClass = (active: boolean) =>
    `flex w-full cursor-pointer items-center justify-between rounded-lg px-3 py-2 text-left transition ${
      active ? 'bg-zinc-800 font-medium text-white' : 'text-zinc-400 hover:bg-zinc-800/50 hover:text-zinc-200'
    }`;

  const renderNav = (showClose: boolean) => (
    <>
      <div className="space-y-6">
        <div className="flex items-center justify-between px-2">
          <a
            href={routeToPath({ section: 'library' })}
            onClick={(e) => handleNavClick(e, 'library')}
            className="flex items-center gap-2.5"
          >
            <GuttarrIcon className="h-8 w-8 shrink-0" />
            <span className="text-base font-bold tracking-tight text-white">Guttarr</span>
          </a>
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
              <a
                href={routeToPath({ section: 'library' })}
                onClick={(e) => handleNavClick(e, 'library')}
                className={navLinkClass(section === 'library' || section === 'series-detail')}
              >
                <span>Series</span>
              </a>
            </li>
            <li>
              <a
                href={routeToPath({ section: 'wanted' })}
                onClick={(e) => handleNavClick(e, 'wanted')}
                className={navLinkClass(section === 'wanted')}
              >
                <span>Wanted</span>
                {wantedCount !== null && wantedCount > 0 && (
                  <span className="rounded-full border border-amber-500/35 bg-amber-500/15 px-1.5 py-0.5 font-mono text-[11px] text-amber-300">
                    {wantedCount}
                  </span>
                )}
              </a>
            </li>
            {isAdmin && (
              <>
                <li>
                  <a
                    href={routeToPath({ section: 'add-series' })}
                    onClick={(e) => handleNavClick(e, 'add-series')}
                    className={navLinkClass(section === 'add-series')}
                  >
                    <span>Add Series</span>
                  </a>
                </li>
                <li>
                  <a
                    href={routeToPath({ section: 'import-library' })}
                    onClick={(e) => handleNavClick(e, 'import-library')}
                    className={navLinkClass(section === 'import-library')}
                  >
                    <span>Import Existing</span>
                  </a>
                </li>
              </>
            )}
            <li>
              <a
                href={routeToPath({ section: 'calendar' })}
                onClick={(e) => handleNavClick(e, 'calendar')}
                className={navLinkClass(section === 'calendar')}
              >
                <span>Calendar</span>
              </a>
            </li>
            <li>
              <a
                href={routeToPath({ section: 'reading-lists' })}
                onClick={(e) => handleNavClick(e, 'reading-lists')}
                className={navLinkClass(section === 'reading-lists')}
              >
                <span>Reading Lists</span>
              </a>
            </li>
            <li>
              <a
                href={routeToPath({ section: 'activity' })}
                onClick={(e) => handleNavClick(e, 'activity')}
                className={navLinkClass(section === 'activity')}
              >
                <span>Activity &amp; Queue</span>
              </a>
            </li>
          </ul>
        </div>

        <div className="border-t border-zinc-800 pt-4">
          <ul className="space-y-1 text-sm">
            <li>
              <a
                href={routeToPath({ section: 'settings', settingsTab: 'libraries' })}
                onClick={(e) => handleNavClick(e, 'settings')}
                className={navLinkClass(section === 'settings')}
              >
                <span className="flex items-center gap-2">
                  <svg
                    className="h-4 w-4 shrink-0"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    aria-hidden="true"
                  >
                    <circle cx="12" cy="12" r="3" />
                    <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
                  </svg>
                  <span>Settings</span>
                </span>
              </a>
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
          <a
            href={routeToPath({ section: 'library' })}
            onClick={(e) => handleNavClick(e, 'library')}
            className="flex items-center gap-2"
          >
            <GuttarrIcon className="h-7 w-7 shrink-0" />
            <span className="text-sm font-bold tracking-tight text-white">Guttarr</span>
          </a>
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
        {section === 'wanted' && (
          <WantedView
            isAdmin={isAdmin}
            onOpenSeries={openSeries}
            onCountChange={setWantedCount}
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
        {section === 'activity' && <ActivityQueueView isAdmin={isAdmin} />}
        {section === 'settings' && (
          <SettingsView
            isAdmin={isAdmin}
            activeTab={activeSettingsTab}
            onSelectTab={selectSettingsTab}
          />
        )}
      </main>
      <JobProgressToast />
    </div>
  );
}
