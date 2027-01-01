export type SettingsTab =
  | 'libraries'
  | 'metadata'
  | 'downloads'
  | 'automation'
  | 'security';

export type Section =
  | 'library'
  | 'wanted'
  | 'series-detail'
  | 'add-series'
  | 'import-library'
  | 'calendar'
  | 'reading-lists'
  | 'activity'
  | 'settings';

export interface AppRoute {
  section: Section;
  seriesId?: string;
  settingsTab?: SettingsTab;
}

const SECTION_TO_PATH: Record<Exclude<Section, 'series-detail' | 'settings'>, string> = {
  library: '/series',
  wanted: '/wanted',
  'add-series': '/add-series',
  'import-library': '/import',
  calendar: '/calendar',
  'reading-lists': '/reading-lists',
  activity: '/activity',
};

const PATH_TO_SECTION: Record<string, Exclude<Section, 'series-detail' | 'settings'>> = {
  '/': 'library',
  '/series': 'library',
  '/wanted': 'wanted',
  '/add-series': 'add-series',
  '/import': 'import-library',
  '/calendar': 'calendar',
  '/reading-lists': 'reading-lists',
  '/activity': 'activity',
};

const PATH_TO_SETTINGS_TAB: Record<string, SettingsTab> = {
  '/settings': 'libraries',
  '/settings/libraries': 'libraries',
  '/settings/metadata': 'metadata',
  '/settings/downloads': 'downloads',
  '/settings/automation': 'automation',
  '/settings/security': 'security',
  // Legacy settings URLs mapped to their consolidated tab for bookmarks/history.
  '/settings/root-folders': 'libraries',
  '/settings/file-management': 'libraries',
  '/settings/providers': 'metadata',
  '/settings/indexers': 'downloads',
  '/settings/download-clients': 'downloads',
  '/settings/notifications': 'automation',
  '/settings/auth': 'security',
};

const SECTION_TITLES: Record<Exclude<Section, 'settings'>, string> = {
  library: 'Library',
  wanted: 'Wanted',
  'series-detail': 'Series',
  'add-series': 'Add Series',
  'import-library': 'Import Existing',
  calendar: 'Calendar',
  'reading-lists': 'Reading Lists',
  activity: 'Activity & Queue',
};

const SETTINGS_TAB_TITLES: Record<SettingsTab, string> = {
  libraries: 'Libraries & Files',
  metadata: 'Metadata',
  downloads: 'Downloads',
  automation: 'Automation',
  security: 'Security',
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

  const settingsTab = PATH_TO_SETTINGS_TAB[normalized];
  if (settingsTab) {
    return { section: 'settings', settingsTab };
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
  if (route.section === 'settings') {
    return `/settings/${route.settingsTab ?? 'libraries'}`;
  }
  return SECTION_TO_PATH[route.section];
}

export function routeTitle(route: AppRoute): string {
  if (route.section === 'settings') {
    const tab = route.settingsTab ?? 'libraries';
    return `${SETTINGS_TAB_TITLES[tab]} — Settings — Guttarr`;
  }
  return `${SECTION_TITLES[route.section]} — Guttarr`;
}
