import { useCallback, useState, type MouseEvent } from 'react';
import { routeToPath, type SettingsTab } from '../lib/router';
import { AuthSettingsView } from './AuthSettingsView';
import { AutomationSettingsView } from './AutomationSettingsView';
import { DownloadClientsSettingsView } from './DownloadClientsSettingsView';
import { FileManagementSettingsView } from './FileManagementSettingsView';
import { IndexersSettingsView } from './IndexersSettingsView';
import { NotificationsSettingsView } from './NotificationsSettingsView';
import { ProvidersSettingsView } from './ProvidersSettingsView';
import { RemotePathMappingsCard } from './RemotePathMappingsCard';
import { RootFoldersView } from './RootFoldersView';

interface SettingsViewProps {
  isAdmin: boolean;
  activeTab: SettingsTab;
  onSelectTab: (tab: SettingsTab) => void;
}

const SETTINGS_TABS: Array<{ id: SettingsTab; label: string }> = [
  { id: 'libraries', label: 'Libraries & Files' },
  { id: 'metadata', label: 'Metadata' },
  { id: 'downloads', label: 'Downloads' },
  { id: 'automation', label: 'Automation' },
  { id: 'security', label: 'Security' },
];

export function SettingsView({ isAdmin, activeTab, onSelectTab }: SettingsViewProps) {
  const [clientsVersion, setClientsVersion] = useState(0);

  const handleClientsChange = useCallback(() => {
    setClientsVersion((v) => v + 1);
  }, []);

  function handleTabClick(e: MouseEvent<HTMLAnchorElement>, tab: SettingsTab) {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
      return;
    }
    e.preventDefault();
    onSelectTab(tab);
  }

  return (
    <div className="mx-auto w-full max-w-5xl space-y-6">
      <div>
        <h1 className="text-2xl font-bold tracking-tight text-white">Settings</h1>
        <p className="mt-1 text-xs text-zinc-400">
          Manage libraries, file naming, metadata providers, downloaders, automation, and security.
        </p>
      </div>

      <nav
        aria-label="Settings sections"
        className="overflow-x-auto overflow-y-hidden border-b border-zinc-800 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
      >
        <div className="flex min-w-max gap-1">
          {SETTINGS_TABS.map((tab) => {
            const active = activeTab === tab.id;
            return (
              <a
                key={tab.id}
                aria-current={active ? 'page' : undefined}
                href={routeToPath({ section: 'settings', settingsTab: tab.id })}
                onClick={(e) => handleTabClick(e, tab.id)}
                className={`relative shrink-0 cursor-pointer border-b-2 px-3.5 py-2.5 text-sm transition ${
                  active
                    ? 'border-amber-500 font-semibold text-white'
                    : 'border-transparent font-medium text-zinc-400 hover:border-zinc-700 hover:text-zinc-200'
                }`}
              >
                {tab.label}
              </a>
            );
          })}
        </div>
      </nav>

      <div className="space-y-6">
        {activeTab === 'libraries' && (
          <>
            <RootFoldersView isAdmin={isAdmin} />
            <FileManagementSettingsView isAdmin={isAdmin} />
          </>
        )}

        {activeTab === 'metadata' && <ProvidersSettingsView isAdmin={isAdmin} />}

        {activeTab === 'downloads' && (
          <>
            <IndexersSettingsView isAdmin={isAdmin} clientsVersion={clientsVersion} />
            <DownloadClientsSettingsView isAdmin={isAdmin} onClientsChange={handleClientsChange} />
            <RemotePathMappingsCard isAdmin={isAdmin} clientsVersion={clientsVersion} />
          </>
        )}

        {activeTab === 'automation' && (
          <>
            <AutomationSettingsView isAdmin={isAdmin} />
            <NotificationsSettingsView isAdmin={isAdmin} />
          </>
        )}

        {activeTab === 'security' && <AuthSettingsView isAdmin={isAdmin} />}
      </div>
    </div>
  );
}
