import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import {
  api,
  type DownloadClientInfo,
  type EMuleConfig,
  type GetComicsConfig,
  type IndexerInfo,
  type ProwlarrConfig,
} from '../lib/api';
import { FolderBrowserModal } from './FolderBrowserModal';
import { ModalDialog } from './ModalDialog';

interface IndexersSettingsViewProps {
  isAdmin: boolean;
  clientsVersion?: number;
}

function formatSpeedSummary(kbps: number): string {
  if (kbps <= 0) return 'Unlimited';
  if (kbps >= 1024) return `${(kbps / 1024).toFixed(1)} MB/s`;
  return `${kbps} KB/s`;
}

const EMULE_NETWORK_LABELS: Record<EMuleConfig['search_type'], string> = {
  all: 'All (eD2k + Kad)',
  global: 'Global (eD2k)',
  kad: 'Kad',
  local: 'Local (eD2k)',
};

export function IndexersSettingsView({ isAdmin, clientsVersion = 0 }: IndexersSettingsViewProps) {
  const [prowlarr, setProwlarr] = useState<ProwlarrConfig | null>(null);
  const [prowlarrModalOpen, setProwlarrModalOpen] = useState(false);
  const [prowlarrDraft, setProwlarrDraft] = useState<ProwlarrConfig | null>(null);
  const [prowlarrKey, setProwlarrKey] = useState('');
  const [prowlarrMsg, setProwlarrMsg] = useState<string | null>(null);
  const [prowlarrErr, setProwlarrErr] = useState<string | null>(null);

  const [getcomics, setGetcomics] = useState<GetComicsConfig | null>(null);
  const [gcModalOpen, setGcModalOpen] = useState(false);
  const [gcDraft, setGcDraft] = useState<GetComicsConfig | null>(null);
  const [gcLoadErr, setGcLoadErr] = useState<string | null>(null);
  const [gcMsg, setGcMsg] = useState<string | null>(null);
  const [gcErr, setGcErr] = useState<string | null>(null);
  const [gcTesting, setGcTesting] = useState(false);
  const [gcBrowseOpen, setGcBrowseOpen] = useState(false);

  const [emule, setEmule] = useState<EMuleConfig | null>(null);
  const [emuleLoadErr, setEmuleLoadErr] = useState<string | null>(null);
  const [amuleClients, setAmuleClients] = useState<DownloadClientInfo[]>([]);
  const [amuleClientsErr, setAmuleClientsErr] = useState<string | null>(null);
  const [emuleModalOpen, setEmuleModalOpen] = useState(false);
  const [emuleDraft, setEmuleDraft] = useState<EMuleConfig | null>(null);
  const [emuleMsg, setEmuleMsg] = useState<string | null>(null);
  const [emuleErr, setEmuleErr] = useState<string | null>(null);
  const [emuleTesting, setEmuleTesting] = useState(false);
  const emuleModalSessionRef = useRef(0);
  const emuleDraftRevRef = useRef(0);
  const amuleClientsReqIdRef = useRef(0);
  const emuleConfigVersionRef = useRef(0);
  const emuleWriteChainRef = useRef<Promise<unknown>>(Promise.resolve());

  const [indexers, setIndexers] = useState<IndexerInfo[]>([]);
  const [showAdd, setShowAdd] = useState(false);
  const [name, setName] = useState('');
  const [protocol, setProtocol] = useState<'torznab' | 'newznab'>('torznab');
  const [url, setUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [categories, setCategories] = useState('7030,7020');

  const loadGetComics = useCallback(async () => {
    setGcLoadErr(null);
    try {
      const gcCfg = await api.getGetComicsConfig();
      setGetcomics(gcCfg);
    } catch (err) {
      setGetcomics(null);
      setGcLoadErr(err instanceof Error ? err.message : 'Failed to load GetComics settings');
    }
  }, []);

  const loadEMule = useCallback(async () => {
    const clientsReqId = ++amuleClientsReqIdRef.current;
    const cfgVer = ++emuleConfigVersionRef.current;
    setEmuleLoadErr(null);
    setAmuleClientsErr(null);
    const [emRes, dlRes] = await Promise.allSettled([
      api.getEMuleConfig(),
      api.listDownloadClients(),
    ]);
    if (cfgVer === emuleConfigVersionRef.current) {
      if (emRes.status === 'fulfilled') {
        setEmule(emRes.value);
      } else {
        setEmule(null);
        setEmuleLoadErr(
          emRes.reason instanceof Error ? emRes.reason.message : 'Failed to load eMule settings',
        );
      }
    }
    if (clientsReqId === amuleClientsReqIdRef.current) {
      if (dlRes.status === 'fulfilled') {
        setAmuleClients(
          dlRes.value.clients.filter((c) => c.client_type === 'amule' && c.enabled),
        );
      } else {
        setAmuleClientsErr(
          dlRes.reason instanceof Error
            ? dlRes.reason.message
            : 'Failed to load aMule download clients',
        );
      }
    }
  }, []);

  const loadAll = useCallback(async () => {
    const [pCfg, ixRes] = await Promise.all([api.getProwlarrConfig(), api.listIndexers()]);
    setProwlarr(pCfg);
    setIndexers(ixRes.indexers);
    await Promise.all([loadGetComics(), loadEMule()]);
  }, [loadGetComics, loadEMule]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  useEffect(() => {
    if (clientsVersion > 0) {
      void loadEMule();
    }
  }, [clientsVersion, loadEMule]);

  function openProwlarrModal() {
    if (!prowlarr) return;
    setProwlarrDraft({ ...prowlarr });
    setProwlarrKey('');
    setProwlarrErr(null);
    setProwlarrMsg(null);
    setProwlarrModalOpen(true);
  }

  async function persistProwlarr(cfg: ProwlarrConfig, key: string) {
    const updated = await api.updateProwlarrConfig({
      enabled: cfg.enabled,
      url: cfg.url,
      api_key: key || undefined,
      categories: cfg.categories,
    });
    setProwlarr(updated);
    setProwlarrDraft(updated);
    setProwlarrKey('');
    return updated;
  }

  async function handleSaveProwlarr(e: FormEvent) {
    e.preventDefault();
    if (!prowlarrDraft) return;
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      await persistProwlarr(prowlarrDraft, prowlarrKey);
      setProwlarrMsg('Prowlarr settings saved.');
      setProwlarrModalOpen(false);
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleTestProwlarr() {
    const target = prowlarrDraft ?? prowlarr;
    if (!target) return;
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      await persistProwlarr(target, prowlarrKey);
      const res = await api.testProwlarr();
      setProwlarrMsg(`Connected: ${res.message}`);
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Connection failed');
    }
  }

  async function handleSyncProwlarr() {
    const target = prowlarrModalOpen && prowlarrDraft ? prowlarrDraft : prowlarr;
    if (!target) return;
    setProwlarrMsg(null);
    setProwlarrErr(null);
    try {
      if (prowlarrModalOpen) {
        await persistProwlarr(target, prowlarrKey);
      }
      const res = await api.syncProwlarr();
      setProwlarrMsg(`Synced ${res.count} enabled indexer(s) from Prowlarr.`);
      await loadAll();
    } catch (err) {
      setProwlarrErr(err instanceof Error ? err.message : 'Sync failed');
    }
  }

  function openGetComicsModal() {
    if (!getcomics) return;
    setGcDraft({ ...getcomics });
    setGcErr(null);
    setGcMsg(null);
    setGcModalOpen(true);
  }

  async function persistGetComics(cfg: GetComicsConfig) {
    const updated = await api.updateGetComicsConfig({
      enabled: cfg.enabled,
      base_url: cfg.base_url,
      download_dir: cfg.download_dir,
      remove_completed: cfg.remove_completed,
      pixeldrain_enabled: cfg.pixeldrain_enabled,
      speed_limit_kbps: cfg.speed_limit_kbps,
      max_concurrent: cfg.max_concurrent,
      max_retries: cfg.max_retries ?? 3,
    });
    setGetcomics(updated);
    setGcDraft(updated);
    return updated;
  }

  async function handleQuickToggleGetComics(nextEnabled: boolean) {
    if (!getcomics || !isAdmin) return;
    setGcMsg(null);
    setGcErr(null);
    try {
      await persistGetComics({ ...getcomics, enabled: nextEnabled });
      setGcMsg(nextEnabled ? 'GetComics enabled.' : 'GetComics disabled.');
    } catch (err) {
      setGcErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleSaveGetComics(e: FormEvent) {
    e.preventDefault();
    if (!gcDraft) return;
    setGcMsg(null);
    setGcErr(null);
    try {
      await persistGetComics(gcDraft);
      setGcMsg('GetComics settings saved.');
      setGcModalOpen(false);
    } catch (err) {
      setGcErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleTestGetComics() {
    const target = gcDraft ?? getcomics;
    if (!target) return;
    setGcMsg(null);
    setGcErr(null);
    setGcTesting(true);
    try {
      await persistGetComics(target);
      const res = await api.testGetComics();
      setGcMsg(`Connected: ${res.message}`);
    } catch (err) {
      setGcErr(err instanceof Error ? err.message : 'Connection failed');
    } finally {
      setGcTesting(false);
    }
  }

  function patchEmuleDraft(patch: Partial<EMuleConfig>) {
    emuleDraftRevRef.current += 1;
    setEmuleDraft((prev) => (prev ? { ...prev, ...patch } : prev));
  }

  function openEMuleModal() {
    if (!emule) return;
    emuleModalSessionRef.current += 1;
    emuleDraftRevRef.current += 1;
    setEmuleDraft({ ...emule });
    setEmuleErr(null);
    setEmuleMsg(null);
    setEmuleModalOpen(true);
  }

  function closeEMuleModal() {
    emuleModalSessionRef.current += 1;
    setEmuleModalOpen(false);
  }

  function persistEMule(cfg: EMuleConfig): Promise<EMuleConfig> {
    const session = emuleModalSessionRef.current;
    const rev = emuleDraftRevRef.current;
    const writeVer = ++emuleConfigVersionRef.current;
    const payload = {
      enabled: cfg.enabled,
      client_id: cfg.client_id,
      search_type: cfg.search_type,
      file_type: cfg.file_type,
      search_timeout_seconds: cfg.search_timeout_seconds,
      min_complete_sources: cfg.min_complete_sources,
      allowed_extensions: cfg.allowed_extensions,
      include_in_auto_search: cfg.include_in_auto_search,
    };
    const nextWrite = emuleWriteChainRef.current
      .catch(() => undefined)
      .then(async () => {
        const updated = await api.updateEMuleConfig(payload);
        if (writeVer === emuleConfigVersionRef.current) {
          setEmule(updated);
          if (emuleModalSessionRef.current === session && emuleDraftRevRef.current === rev) {
            setEmuleDraft(updated);
          }
        }
        return updated;
      });
    emuleWriteChainRef.current = nextWrite;
    return nextWrite;
  }

  async function handleQuickToggleEMule(nextEnabled: boolean) {
    if (!emule || !isAdmin) return;
    setEmuleMsg(null);
    setEmuleErr(null);
    try {
      await persistEMule({ ...emule, enabled: nextEnabled });
      setEmuleMsg(nextEnabled ? 'eMule search enabled.' : 'eMule search disabled.');
    } catch (err) {
      setEmuleErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleSaveEMule(e: FormEvent) {
    e.preventDefault();
    if (!emuleDraft) return;
    setEmuleMsg(null);
    setEmuleErr(null);
    const session = emuleModalSessionRef.current;
    const rev = emuleDraftRevRef.current;
    try {
      await persistEMule(emuleDraft);
      setEmuleMsg('eMule search settings saved.');
      if (emuleModalSessionRef.current === session && emuleDraftRevRef.current === rev) {
        closeEMuleModal();
      }
    } catch (err) {
      setEmuleErr(err instanceof Error ? err.message : 'Save failed');
    }
  }

  async function handleTestEMule() {
    const target = emuleDraft ?? emule;
    if (!target) return;
    setEmuleMsg(null);
    setEmuleErr(null);
    setEmuleTesting(true);
    try {
      await persistEMule(target);
      const res = await api.testEMule();
      setEmuleMsg(`Connected: ${res.message}`);
    } catch (err) {
      setEmuleErr(err instanceof Error ? err.message : 'Connection failed');
    } finally {
      setEmuleTesting(false);
    }
  }

  async function handleCreateIndexer(e: FormEvent) {
    e.preventDefault();
    await api.createIndexer({ name, protocol, url, api_key: apiKey, categories });
    setName('');
    setUrl('');
    setApiKey('');
    setShowAdd(false);
    await loadAll();
  }

  async function handleDeleteIndexer(id: string) {
    await api.deleteIndexer(id);
    await loadAll();
  }

  const prowlarrCount = indexers.filter((ix) => ix.prowlarr_id > 0).length;

  return (
    <section className="space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900/70 p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-sm font-semibold text-white">Search Sources &amp; Indexers</h2>
          <p className="mt-1 text-xs text-zinc-400">
            Prowlarr integration, optional direct download sources, and manual Torznab / Newznab
            indexers.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={() => setShowAdd(true)}
            className="cursor-pointer rounded-xl border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-semibold text-zinc-200 hover:bg-zinc-700"
          >
            + Manual Indexer
          </button>
        )}
      </div>

      {/* Built-in Sources List (Prowlarr + GetComics) */}
      <div className="divide-y divide-zinc-800 overflow-hidden rounded-xl border border-zinc-800 bg-zinc-950/50">
        {prowlarr && (
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-semibold text-white">Prowlarr</span>
                <span
                  className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${
                    prowlarr.enabled
                      ? 'bg-emerald-500/15 text-emerald-300'
                      : 'bg-zinc-800 text-zinc-400'
                  }`}
                >
                  {prowlarr.enabled ? 'Enabled' : 'Disabled'}
                </span>
                {prowlarrCount > 0 && (
                  <span className="rounded-full border border-zinc-700 bg-zinc-800 px-2 py-0.5 text-[10.5px] text-zinc-300">
                    {prowlarrCount} synced indexer(s)
                  </span>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-x-2 text-xs text-zinc-400">
                <code className="truncate font-mono text-zinc-300">{prowlarr.url}</code>
                <span className="text-zinc-600">·</span>
                <span>
                  Categories: <code className="font-mono text-zinc-300">{prowlarr.categories}</code>
                </span>
              </div>
              {prowlarrMsg && !prowlarrModalOpen && (
                <p className="text-xs font-medium text-emerald-400">{prowlarrMsg}</p>
              )}
              {prowlarrErr && !prowlarrModalOpen && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {prowlarrErr}
                </p>
              )}
            </div>
            {isAdmin && (
              <div className="flex shrink-0 items-center gap-2">
                <button
                  type="button"
                  onClick={() => void handleSyncProwlarr()}
                  className="cursor-pointer rounded-lg border border-zinc-800 px-2.5 py-1.5 text-xs font-medium text-zinc-300 hover:bg-zinc-800 hover:text-white"
                >
                  Sync
                </button>
                <button
                  type="button"
                  aria-label="Configure Prowlarr"
                  onClick={openProwlarrModal}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Configure
                </button>
              </div>
            )}
          </div>
        )}

        {gcLoadErr && !getcomics && (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-3 bg-red-500/10 px-4 py-3 text-xs text-red-200"
          >
            <div>
              <p className="font-semibold text-red-100">Failed to load GetComics settings</p>
              <p className="mt-0.5 text-red-200/80">{gcLoadErr}</p>
            </div>
            <button
              type="button"
              onClick={() => void loadGetComics()}
              className="cursor-pointer rounded-lg border border-red-400/40 bg-red-500/20 px-3 py-1.5 text-xs font-semibold text-red-100 hover:bg-red-500/30"
            >
              Retry
            </button>
          </div>
        )}

        {getcomics && (
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-semibold text-white">GetComics</span>
                <span className="rounded-full border border-teal-500/35 bg-teal-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-teal-300">
                  Direct / DDL
                </span>
                <span
                  className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${
                    getcomics.enabled
                      ? 'bg-emerald-500/15 text-emerald-300'
                      : 'bg-zinc-800 text-zinc-400'
                  }`}
                >
                  {getcomics.enabled ? 'Enabled' : 'Disabled'}
                </span>
              </div>
              <div className="text-xs text-zinc-400">
                {getcomics.enabled ? (
                  <span>
                    {getcomics.max_concurrent} concurrent ·{' '}
                    {formatSpeedSummary(getcomics.speed_limit_kbps)} · Pixeldrain{' '}
                    {getcomics.pixeldrain_enabled ? 'ON' : 'OFF'} ·{' '}
                    {getcomics.remove_completed ? 'Remove after import' : 'Keep files'}
                  </span>
                ) : (
                  <span>
                    Optional US comics direct download source with built-in downloader.
                  </span>
                )}
              </div>
              {gcMsg && !gcModalOpen && (
                <p className="text-xs font-medium text-emerald-400">{gcMsg}</p>
              )}
              {gcErr && !gcModalOpen && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {gcErr}
                </p>
              )}
            </div>
            {isAdmin && (
              <div className="flex shrink-0 items-center gap-3">
                <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs">
                  <input
                    type="checkbox"
                    aria-label="Enable GetComics"
                    checked={getcomics.enabled}
                    onChange={(e) => void handleQuickToggleGetComics(e.target.checked)}
                    className="h-4 w-4 accent-amber-500"
                  />
                </label>
                <button
                  type="button"
                  aria-label="Configure GetComics"
                  onClick={openGetComicsModal}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                >
                  Configure
                </button>
              </div>
            )}
          </div>
        )}

        {emuleLoadErr && !emule && (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-3 bg-red-500/10 px-4 py-3 text-xs text-red-200"
          >
            <div>
              <p className="font-semibold text-red-100">Failed to load eMule settings</p>
              <p className="mt-0.5 text-red-200/80">{emuleLoadErr}</p>
            </div>
            <button
              type="button"
              onClick={() => void loadEMule()}
              className="cursor-pointer rounded-lg border border-red-400/40 bg-red-500/20 px-3 py-1.5 text-xs font-semibold text-red-100 hover:bg-red-500/30"
            >
              Retry
            </button>
          </div>
        )}

        {emule &&
          (() => {
            const explicitClient = emule.client_id
              ? amuleClients.find((c) => c.id === emule.client_id)
              : undefined;
            const explicitMissing = Boolean(emule.client_id) && !explicitClient;
            const resolvedClientName = emule.client_id
              ? explicitClient?.name
              : amuleClients[0]?.name;
            return (
              <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold text-white">eMule (aMule)</span>
                    <span className="rounded-full border border-violet-500/35 bg-violet-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-violet-300">
                      eD2k / Kad
                    </span>
                    <span
                      className={`rounded-full px-2 py-0.5 text-[10.5px] font-medium ${
                        amuleClients.length > 0 && emule.enabled && !explicitMissing
                          ? 'bg-emerald-500/15 text-emerald-300'
                          : 'bg-zinc-800 text-zinc-400'
                      }`}
                    >
                      {amuleClients.length > 0 && emule.enabled && !explicitMissing
                        ? 'Enabled'
                        : 'Disabled'}
                    </span>
                    <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[10.5px] text-zinc-400">
                      No RSS
                    </span>
                  </div>
                  <div className="text-xs text-zinc-400">
                    {amuleClientsErr ? (
                      <div
                        role="alert"
                        className="mt-1 flex flex-wrap items-center gap-2 rounded-lg border border-red-500/30 bg-red-500/10 px-2.5 py-1.5 text-red-200"
                      >
                        <span>Failed to load aMule download clients: {amuleClientsErr}</span>
                        <button
                          type="button"
                          onClick={() => void loadEMule()}
                          className="cursor-pointer rounded border border-red-400/40 bg-red-500/20 px-2 py-0.5 text-[11px] font-semibold text-red-100 hover:bg-red-500/30"
                        >
                          Retry
                        </button>
                      </div>
                    ) : amuleClients.length === 0 ? (
                      <span>
                        Optional eD2k / Kad search — add an aMule client in Download Clients to
                        enable.
                      </span>
                    ) : explicitMissing ? (
                      <span className="text-amber-300">
                        Linked client unavailable — click Configure to select a replacement.
                      </span>
                    ) : emule.enabled ? (
                      <span>
                        via <code className="font-mono text-zinc-300">{resolvedClientName}</code> ·{' '}
                        {EMULE_NETWORK_LABELS[emule.search_type]} · {emule.search_timeout_seconds}s
                        timeout · Min {emule.min_complete_sources} src ·{' '}
                        {emule.include_in_auto_search ? 'Auto-Search ON' : 'Auto-Search OFF'}
                      </span>
                    ) : (
                      <span>
                        Optional eD2k / Kad search via your configured aMule client (no RSS feed).
                      </span>
                    )}
                  </div>
                  {emuleMsg && !emuleModalOpen && (
                    <p className="text-xs font-medium text-emerald-400">{emuleMsg}</p>
                  )}
                  {emuleErr && !emuleModalOpen && (
                    <p role="alert" className="text-xs font-medium text-red-400">
                      {emuleErr}
                    </p>
                  )}
                </div>
                {isAdmin && (
                  <div className="flex shrink-0 items-center gap-3">
                    <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs">
                      <input
                        type="checkbox"
                        aria-label="Enable eMule Search"
                        title={
                          amuleClientsErr
                            ? 'Retry loading aMule download clients first'
                            : amuleClients.length === 0
                              ? 'Add an enabled aMule client in Download Clients first'
                              : explicitMissing
                                ? 'Select an available aMule client first'
                                : undefined
                        }
                        disabled={Boolean(amuleClientsErr) || amuleClients.length === 0 || explicitMissing}
                        checked={
                          !amuleClientsErr &&
                          amuleClients.length > 0 &&
                          emule.enabled &&
                          !explicitMissing
                        }
                        onChange={(e) => void handleQuickToggleEMule(e.target.checked)}
                        className="h-4 w-4 accent-amber-500 disabled:cursor-not-allowed disabled:opacity-40"
                      />
                    </label>
                    <button
                      type="button"
                      aria-label="Configure eMule"
                      title={
                        amuleClientsErr
                          ? 'Retry loading aMule download clients first'
                          : amuleClients.length === 0
                            ? 'Add an enabled aMule client in Download Clients first'
                            : undefined
                      }
                      disabled={Boolean(amuleClientsErr) || amuleClients.length === 0}
                      onClick={openEMuleModal}
                      className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:cursor-not-allowed disabled:opacity-40"
                    >
                      Configure
                    </button>
                  </div>
                )}
              </div>
            );
          })()}
      </div>

      {/* Active Indexers */}
      {indexers.length > 0 && (
        <div className="space-y-2">
          <div className="text-xs font-medium text-zinc-400">
            Active Indexers ({indexers.length})
          </div>
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            {indexers.map((ix) => (
              <div
                key={ix.id}
                className="flex items-center justify-between rounded-xl border border-zinc-800 bg-zinc-950/50 px-3.5 py-2.5 text-xs"
              >
                <div className="min-w-0 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-semibold text-white">{ix.name}</span>
                    <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[10px] uppercase text-amber-400">
                      {ix.protocol}
                    </span>
                    {ix.prowlarr_id > 0 && (
                      <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[10px] text-zinc-400">
                        Prowlarr
                      </span>
                    )}
                  </div>
                  <div className="truncate font-mono text-[11px] text-zinc-500">{ix.url}</div>
                </div>
                {isAdmin && (
                  <button
                    type="button"
                    onClick={() => void handleDeleteIndexer(ix.id)}
                    className="ml-3 shrink-0 cursor-pointer text-red-400 hover:underline"
                  >
                    Delete
                  </button>
                )}
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Prowlarr Configure Modal */}
      <ModalDialog
        open={prowlarrModalOpen && Boolean(prowlarrDraft)}
        onClose={() => setProwlarrModalOpen(false)}
        ariaLabel="Configure Prowlarr"
        maxWidthClass="max-w-md"
      >
        {prowlarrDraft && (
          <>
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">Configure Prowlarr</h3>
              <button
                type="button"
                onClick={() => setProwlarrModalOpen(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleSaveProwlarr} className="space-y-3 text-xs">
              <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-200">
                <input
                  type="checkbox"
                  checked={prowlarrDraft.enabled}
                  onChange={(e) =>
                    setProwlarrDraft({ ...prowlarrDraft, enabled: e.target.checked })
                  }
                  className="h-4 w-4 accent-amber-500"
                />
                <span className="font-medium">Enabled</span>
              </label>

              <div>
                <label className="mb-1 block text-zinc-400">Prowlarr URL</label>
                <input
                  type="url"
                  value={prowlarrDraft.url}
                  onChange={(e) => setProwlarrDraft({ ...prowlarrDraft, url: e.target.value })}
                  placeholder="http://prowlarr:9696"
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              <div>
                <label className="mb-1 block text-zinc-400">
                  API Key {prowlarrDraft.has_api_key ? '(stored — leave blank to keep)' : ''}
                </label>
                <input
                  type="password"
                  value={prowlarrKey}
                  onChange={(e) => setProwlarrKey(e.target.value)}
                  placeholder={prowlarrDraft.has_api_key ? '••••••••••••••••' : 'Prowlarr API Key'}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              <div>
                <label className="mb-1 block text-zinc-400">Categories (Comics / Ebooks)</label>
                <input
                  type="text"
                  value={prowlarrDraft.categories}
                  onChange={(e) =>
                    setProwlarrDraft({ ...prowlarrDraft, categories: e.target.value })
                  }
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              {prowlarrMsg && <p className="text-xs font-medium text-emerald-400">{prowlarrMsg}</p>}
              {prowlarrErr && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {prowlarrErr}
                </p>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 pt-3">
                <div className="flex flex-wrap gap-2">
                  <button
                    type="button"
                    onClick={() => void handleTestProwlarr()}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Test Connection
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleSyncProwlarr()}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Sync Indexers
                  </button>
                </div>
                <button
                  type="submit"
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                >
                  Save Prowlarr
                </button>
              </div>
            </form>
          </>
        )}
      </ModalDialog>

      {/* GetComics Configure Modal */}
      <ModalDialog
        open={gcModalOpen && Boolean(gcDraft)}
        onClose={() => setGcModalOpen(false)}
        ariaLabel="Configure GetComics"
        maxWidthClass="max-w-xl"
      >
        {gcDraft && (
          <>
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <h3 className="text-base font-semibold text-white">Configure GetComics</h3>
                <span className="rounded-full border border-teal-500/35 bg-teal-500/15 px-2 py-0.5 font-mono text-[10px] font-semibold uppercase text-teal-300">
                  Direct / DDL
                </span>
              </div>
              <button
                type="button"
                onClick={() => setGcModalOpen(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>

            <form onSubmit={handleSaveGetComics} className="space-y-4 text-xs">
              <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-200">
                <input
                  type="checkbox"
                  aria-label="Enable GetComics Direct Download"
                  checked={gcDraft.enabled}
                  onChange={(e) => setGcDraft({ ...gcDraft, enabled: e.target.checked })}
                  className="h-4 w-4 accent-amber-500"
                />
                <span className="font-medium">Enabled</span>
              </label>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-zinc-400">Base URL</label>
                  <input
                    type="url"
                    aria-label="GetComics Base URL"
                    value={gcDraft.base_url}
                    onChange={(e) => setGcDraft({ ...gcDraft, base_url: e.target.value })}
                    placeholder="https://getcomics.org"
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-zinc-400">Max Concurrent Downloads</label>
                  <select
                    aria-label="Max Concurrent Direct Downloads"
                    value={gcDraft.max_concurrent}
                    onChange={(e) =>
                      setGcDraft({ ...gcDraft, max_concurrent: Number(e.target.value) || 1 })
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
                  >
                    <option value={1}>1 (Recommended)</option>
                    <option value={2}>2 simultaneous</option>
                    <option value={3}>3 simultaneous</option>
                    <option value={4}>4 simultaneous</option>
                  </select>
                </div>
              </div>

              <div>
                <label className="mb-1 block text-zinc-400">Download Directory (optional)</label>
                <div className="flex gap-1.5">
                  <input
                    type="text"
                    aria-label="GetComics Download Directory"
                    value={gcDraft.download_dir}
                    onChange={(e) => setGcDraft({ ...gcDraft, download_dir: e.target.value })}
                    placeholder="(default: <data_dir>/downloads/direct)"
                    className="min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <button
                    type="button"
                    onClick={() => setGcBrowseOpen(true)}
                    className="shrink-0 cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-2 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                  >
                    Browse…
                  </button>
                </div>
                <p className="mt-1 text-[11px] text-zinc-500">
                  Pick a folder on your media volume to avoid cross-filesystem copies.
                </p>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-zinc-400">Speed Limit (KB/s)</label>
                  <input
                    type="number"
                    min={0}
                    step={1}
                    aria-label="Direct Download Speed Limit (KB/s)"
                    value={gcDraft.speed_limit_kbps}
                    onChange={(e) => {
                      const raw = e.target.value.trim();
                      if (raw === '') {
                        setGcDraft({ ...gcDraft, speed_limit_kbps: 0 });
                        return;
                      }
                      const parsed = Number(raw);
                      setGcDraft({
                        ...gcDraft,
                        speed_limit_kbps:
                          Number.isFinite(parsed) && parsed >= 0 ? Math.floor(parsed) : 0,
                      });
                    }}
                    placeholder="0 (unlimited)"
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <div className="mt-1.5 flex flex-wrap gap-1.5">
                    {[
                      { label: 'Unlimited', value: 0 },
                      { label: '1 MB/s', value: 1024 },
                      { label: '5 MB/s', value: 5120 },
                      { label: '10 MB/s', value: 10240 },
                    ].map((preset) => (
                      <button
                        key={preset.value}
                        type="button"
                        onClick={() => setGcDraft({ ...gcDraft, speed_limit_kbps: preset.value })}
                        className={`cursor-pointer rounded-md border px-2 py-0.5 text-[10.5px] transition-colors ${
                          gcDraft.speed_limit_kbps === preset.value
                            ? 'border-amber-500/60 bg-amber-500/15 text-amber-300'
                            : 'border-zinc-800 bg-zinc-950 text-zinc-400 hover:border-amber-500/50 hover:text-amber-300'
                        }`}
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                </div>

                <div>
                  <label className="mb-1 block text-zinc-400">Max Automatic Retries</label>
                  <input
                    type="number"
                    min={0}
                    max={10}
                    step={1}
                    aria-label="Max Automatic Retries"
                    value={gcDraft.max_retries ?? 3}
                    onChange={(e) => {
                      const raw = e.target.value.trim();
                      if (raw === '') {
                        setGcDraft({ ...gcDraft, max_retries: 0 });
                        return;
                      }
                      const parsed = Number(raw);
                      const clamped =
                        Number.isFinite(parsed) && parsed >= 0
                          ? Math.min(10, Math.floor(parsed))
                          : 0;
                      setGcDraft({ ...gcDraft, max_retries: clamped });
                    }}
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <div className="mt-1.5 flex flex-wrap gap-1.5">
                    {[
                      { label: 'Disabled (0)', value: 0 },
                      { label: '3 (Default)', value: 3 },
                      { label: '5', value: 5 },
                    ].map((preset) => (
                      <button
                        key={preset.value}
                        type="button"
                        onClick={() => setGcDraft({ ...gcDraft, max_retries: preset.value })}
                        className={`cursor-pointer rounded-md border px-2 py-0.5 text-[10.5px] transition-colors ${
                          (gcDraft.max_retries ?? 3) === preset.value
                            ? 'border-amber-500/60 bg-amber-500/15 text-amber-300'
                            : 'border-zinc-800 bg-zinc-950 text-zinc-400 hover:border-amber-500/50 hover:text-amber-300'
                        }`}
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                </div>
              </div>

              <div className="space-y-2">
                <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5">
                  <input
                    type="checkbox"
                    aria-label="Use Pixeldrain fallback"
                    checked={gcDraft.pixeldrain_enabled}
                    onChange={(e) =>
                      setGcDraft({ ...gcDraft, pixeldrain_enabled: e.target.checked })
                    }
                    className="mt-0.5 accent-amber-500"
                  />
                  <span>
                    <span className="font-medium text-zinc-100">Use Pixeldrain fallback</span>
                    <span className="mt-0.5 block text-[11px] text-zinc-400">
                      Fall back to the Pixeldrain mirror via Pixeldrain&apos;s official public API
                      when the primary GetComics link fails.
                    </span>
                  </span>
                </label>

                <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-zinc-800 bg-zinc-950/60 px-3.5 py-2.5">
                  <input
                    type="checkbox"
                    aria-label="Remove completed direct downloads after import"
                    checked={gcDraft.remove_completed}
                    onChange={(e) =>
                      setGcDraft({ ...gcDraft, remove_completed: e.target.checked })
                    }
                    className="mt-0.5 accent-amber-500"
                  />
                  <span>
                    <span className="font-medium text-zinc-100">
                      Remove completed downloads after import
                    </span>
                    <span className="mt-0.5 block text-[11px] text-zinc-400">
                      Deletes the temporary direct-download folder from disk and clears the queue
                      entry once every matched file has been imported.
                    </span>
                  </span>
                </label>
              </div>

              {gcMsg && <p className="text-xs font-medium text-emerald-400">{gcMsg}</p>}
              {gcErr && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {gcErr}
                </p>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  disabled={gcTesting}
                  onClick={() => void handleTestGetComics()}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
                >
                  {gcTesting ? 'Testing…' : 'Test GetComics'}
                </button>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setGcModalOpen(false)}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-zinc-300"
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                  >
                    Save GetComics
                  </button>
                </div>
              </div>
            </form>
          </>
        )}
      </ModalDialog>

      {gcBrowseOpen && gcDraft && (
        <FolderBrowserModal
          initialPath={gcDraft.download_dir}
          title="Select Direct Download Directory"
          confirmLabel="Use This Folder"
          onSelect={(selected) => {
            setGcDraft({ ...gcDraft, download_dir: selected });
            setGcBrowseOpen(false);
          }}
          onClose={() => setGcBrowseOpen(false)}
        />
      )}

      {/* eMule Configure Modal */}
      <ModalDialog
        open={emuleModalOpen && Boolean(emuleDraft)}
        onClose={closeEMuleModal}
        ariaLabel="Configure eMule Search"
        maxWidthClass="max-w-md"
      >
        {emuleDraft && (
          <>
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">Configure eMule Search</h3>
              <button
                type="button"
                onClick={closeEMuleModal}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>
            <form onSubmit={handleSaveEMule} className="space-y-3 text-xs">
              <label className="inline-flex cursor-pointer items-center gap-2 font-medium text-zinc-200">
                <input
                  type="checkbox"
                  checked={emuleDraft.enabled}
                  onChange={(e) => patchEmuleDraft({ enabled: e.target.checked })}
                  className="h-4 w-4 accent-amber-500"
                />
                Enable eMule Search
              </label>

              <div className="space-y-1">
                <label htmlFor="emule-client" className="block font-medium text-zinc-300">
                  Linked aMule Client
                </label>
                <select
                  id="emule-client"
                  value={emuleDraft.client_id}
                  onChange={(e) => patchEmuleDraft({ client_id: e.target.value })}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
                >
                  <option value="">Auto (highest priority enabled aMule)</option>
                  {emuleDraft.client_id &&
                    !amuleClients.some((c) => c.id === emuleDraft.client_id) && (
                      <option value={emuleDraft.client_id} disabled>
                        Unavailable client (select replacement)
                      </option>
                    )}
                  {amuleClients.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name} ({c.url})
                    </option>
                  ))}
                </select>
                <p className="text-[11px] text-zinc-500">
                  Reuses the URL and password from Download Clients (no duplicate credentials).
                </p>
              </div>

              <div className="space-y-1">
                <label htmlFor="emule-network" className="block font-medium text-zinc-300">
                  Search Network
                </label>
                <select
                  id="emule-network"
                  value={emuleDraft.search_type}
                  onChange={(e) =>
                    patchEmuleDraft({
                      search_type: e.target.value as EMuleConfig['search_type'],
                    })
                  }
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
                >
                  <option value="all">All (eD2k + Kad) — auto-fallback to Global</option>
                  <option value="global">Global (eD2k servers)</option>
                  <option value="kad">Kad (DHT)</option>
                  <option value="local">Local (connected eD2k server)</option>
                </select>
              </div>

              <div className="space-y-1">
                <label htmlFor="emule-file-type" className="block font-medium text-zinc-300">
                  File Type Filter
                </label>
                <select
                  id="emule-file-type"
                  value={emuleDraft.file_type}
                  onChange={(e) =>
                    patchEmuleDraft({
                      file_type: e.target.value as EMuleConfig['file_type'],
                    })
                  }
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
                >
                  <option value="archive">
                    Archives (.cbz, .cbr, .zip, .rar, .7z) — Recommended
                  </option>
                  <option value="">Any file type (includes .pdf)</option>
                  <option value="text">Documents (.pdf, .epub)</option>
                </select>
              </div>

              <div className="grid grid-cols-2 gap-2.5">
                <div className="space-y-1">
                  <label htmlFor="emule-timeout" className="block font-medium text-zinc-300">
                    Search Timeout (sec)
                  </label>
                  <input
                    id="emule-timeout"
                    type="number"
                    min={5}
                    max={45}
                    value={emuleDraft.search_timeout_seconds}
                    onChange={(e) =>
                      patchEmuleDraft({
                        search_timeout_seconds: Number(e.target.value),
                      })
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                </div>
                <div className="space-y-1">
                  <label htmlFor="emule-min-sources" className="block font-medium text-zinc-300">
                    Min Sources
                  </label>
                  <input
                    id="emule-min-sources"
                    type="number"
                    min={0}
                    max={50}
                    value={emuleDraft.min_complete_sources}
                    onChange={(e) =>
                      patchEmuleDraft({
                        min_complete_sources: Number(e.target.value),
                      })
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                  />
                  <p className="text-[11px] text-zinc-500">
                    Uses complete or total sources (Kad reports total only).
                  </p>
                </div>
              </div>

              <div className="space-y-1">
                <label htmlFor="emule-extensions" className="block font-medium text-zinc-300">
                  Allowed File Extensions
                </label>
                <input
                  id="emule-extensions"
                  type="text"
                  value={emuleDraft.allowed_extensions}
                  onChange={(e) => patchEmuleDraft({ allowed_extensions: e.target.value })}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
                />
              </div>

              <div className="rounded-xl border border-zinc-800 bg-zinc-950/70 p-3">
                <div className="mb-1.5 text-[10.5px] font-semibold uppercase tracking-wide text-amber-400">
                  Automation Scope
                </div>
                <label className="flex cursor-pointer items-start gap-2.5">
                  <input
                    type="checkbox"
                    checked={emuleDraft.include_in_auto_search}
                    onChange={(e) =>
                      patchEmuleDraft({
                        include_in_auto_search: e.target.checked,
                      })
                    }
                    className="mt-0.5 h-4 w-4 accent-amber-500"
                  />
                  <div>
                    <div className="font-medium text-zinc-200">
                      Include in Auto-Search (Wanted)
                    </div>
                    <p className="mt-0.5 text-[11px] text-zinc-500">
                      Off by default because eD2k/Kad searches take several seconds per query.
                      eMule has no RSS feed, so RSS Sync skips it automatically.
                    </p>
                  </div>
                </label>
              </div>

              {emuleMsg && <p className="text-xs font-medium text-emerald-400">{emuleMsg}</p>}
              {emuleErr && (
                <p role="alert" className="text-xs font-medium text-red-400">
                  {emuleErr}
                </p>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  disabled={emuleTesting}
                  onClick={() => void handleTestEMule()}
                  className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
                >
                  {emuleTesting ? 'Testing…' : 'Test Search & Status'}
                </button>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={closeEMuleModal}
                    className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs text-zinc-300"
                  >
                    Cancel
                  </button>
                  <button
                    type="submit"
                    className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
                  >
                    Save
                  </button>
                </div>
              </div>
            </form>
          </>
        )}
      </ModalDialog>

      {/* Add Manual Indexer Modal */}
      <ModalDialog
        open={showAdd}
        onClose={() => setShowAdd(false)}
        ariaLabel="Add Manual Indexer"
        maxWidthClass="max-w-md"
      >
        <div className="flex items-center justify-between">
          <h3 className="text-base font-semibold text-white">Add Manual Indexer</h3>
          <button
            type="button"
            onClick={() => setShowAdd(false)}
            className="cursor-pointer text-xs text-zinc-400 hover:text-white"
          >
            Close ✕
          </button>
        </div>
        <form onSubmit={handleCreateIndexer} className="space-y-3 text-xs">
          <input
            type="text"
            required
            placeholder="Indexer Name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
          />
          <select
            value={protocol}
            onChange={(e) => setProtocol(e.target.value as 'torznab' | 'newznab')}
            className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-white"
          >
            <option value="torznab">Torznab (Torrent)</option>
            <option value="newznab">Newznab (Usenet)</option>
          </select>
          <input
            type="url"
            required
            placeholder="https://indexer.example/api"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
          />
          <input
            type="password"
            placeholder="API Key"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
          />
          <input
            type="text"
            placeholder="Categories (7030,7020)"
            value={categories}
            onChange={(e) => setCategories(e.target.value)}
            className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 font-mono text-white"
          />
          <div className="flex justify-end gap-2 pt-2">
            <button
              type="button"
              onClick={() => setShowAdd(false)}
              className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-zinc-300"
            >
              Cancel
            </button>
            <button
              type="submit"
              className="cursor-pointer rounded-lg bg-amber-500 px-4 py-1.5 font-semibold text-zinc-950"
            >
              Add Indexer
            </button>
          </div>
        </form>
      </ModalDialog>
    </section>
  );
}
