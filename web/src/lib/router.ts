export type Section =
  | 'library'
  | 'wanted'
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

export interface AppRoute {
  section: Section;
  seriesId?: string;
}

const SECTION_TO_PATH: Record<Exclude<Section, 'series-detail'>, string> = {
  library: '/series',
  wanted: '/wanted',
  'add-series': '/add-series',
  'import-library': '/import',
  calendar: '/calendar',
  'reading-lists': '/reading-lists',
  activity: '/activity',
  'root-folders': '/settings/root-folders',
  providers: '/settings/providers',
  'file-management': '/settings/file-management',
  indexers: '/settings/indexers',
  'download-clients': '/settings/download-clients',
  automation: '/settings/automation',
  notifications: '/settings/notifications',
  'auth-settings': '/settings/auth',
};

const PATH_TO_SECTION: Record<string, Exclude<Section, 'series-detail'>> = {
  '/': 'library',
  '/series': 'library',
  '/wanted': 'wanted',
  '/add-series': 'add-series',
  '/import': 'import-library',
  '/calendar': 'calendar',
  '/reading-lists': 'reading-lists',
  '/activity': 'activity',
  '/settings/root-folders': 'root-folders',
  '/settings/providers': 'providers',
  '/settings/file-management': 'file-management',
  '/settings/indexers': 'indexers',
  '/settings/download-clients': 'download-clients',
  '/settings/automation': 'automation',
  '/settings/notifications': 'notifications',
  '/settings/auth': 'auth-settings',
};

const SECTION_TITLES: Record<Section, string> = {
  library: 'Library',
  wanted: 'Wanted',
  'series-detail': 'Series',
  'add-series': 'Add Series',
  'import-library': 'Import Existing',
  calendar: 'Calendar',
  'reading-lists': 'Reading Lists',
  activity: 'Activity & Queue',
  'root-folders': 'Root Folders',
  providers: 'Metadata Providers',
  'file-management': 'File Management',
  indexers: 'Indexers & Prowlarr',
  'download-clients': 'Download Clients',
  automation: 'Automation & Tasks',
  notifications: 'Notifications',
  'auth-settings': 'Auth & OIDC',
};

export function parseRoute(pathname: string): AppRoute {
  const normalized = pathname.replace(/\/+$/, '') || '/';

  if (normalized.startsWith('/series/')) {
    const rawId = normalized.slice('/series/'.length);
    if (rawId && !rawId.includes('/')) {
      try {
        return { section: 'series-detail', seriesId: decodeURIComponent(rawId) };
      } catch {
        return { section: 'series-detail', seriesId: rawId };
      }
    }
  }

  const matched = PATH_TO_SECTION[normalized];
  if (matched) {
    return { section: matched };
  }
  return { section: 'library' };
}

export function routeToPath(route: AppRoute): string {
  if (route.section === 'series-detail' && route.seriesId) {
    return `/series/${encodeURIComponent(route.seriesId)}`;
  }
  if (route.section === 'series-detail') {
    return '/series';
  }
  return SECTION_TO_PATH[route.section];
}

export function routeTitle(route: AppRoute): string {
  return `${SECTION_TITLES[route.section]} — Guttarr`;
}
