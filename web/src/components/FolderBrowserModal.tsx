import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { api, formatBytes, type FilesystemBrowseResult } from '../lib/api';

interface FolderBrowserModalProps {
  initialPath?: string;
  title?: string;
  confirmLabel?: string;
  onSelect: (path: string) => void;
  onClose: () => void;
}

export function FolderBrowserModal({
  initialPath = '',
  title = 'Browse Folders',
  confirmLabel = 'Select Folder',
  onSelect,
  onClose,
}: FolderBrowserModalProps) {
  const [result, setResult] = useState<FilesystemBrowseResult | null>(null);
  const [pathInput, setPathInput] = useState(initialPath);
  const [filter, setFilter] = useState('');
  const [includeHidden, setIncludeHidden] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const reqSeqRef = useRef(0);
  const breadcrumbsRef = useRef<HTMLDivElement | null>(null);

  const loadDirectory = useCallback(
    async (targetPath: string, hidden: boolean, fallbackToRootOnError = false) => {
      const seq = ++reqSeqRef.current;
      setLoading(true);
      setError(null);
      setFilter('');

      try {
        const res = await api.browseFilesystem(targetPath, hidden);
        if (seq !== reqSeqRef.current) return;
        setResult(res);
        setPathInput(res.path);
      } catch (err) {
        if (seq !== reqSeqRef.current) return;
        if (fallbackToRootOnError && targetPath.trim() !== '') {
          try {
            const fallback = await api.browseFilesystem('', hidden);
            if (seq !== reqSeqRef.current) return;
            setResult(fallback);
            setPathInput(fallback.path);
            return;
          } catch (fallbackErr) {
            if (seq !== reqSeqRef.current) return;
            setError(
              fallbackErr instanceof Error ? fallbackErr.message : 'Failed to browse directories',
            );
            return;
          }
        }
        setPathInput(targetPath);
        setError(err instanceof Error ? err.message : 'Failed to browse directories');
      } finally {
        if (seq === reqSeqRef.current) {
          setLoading(false);
        }
      }
    },
    [],
  );

  useEffect(() => {
    void loadDirectory(initialPath.trim(), false, true);
  }, [initialPath, loadDirectory]);

  useEffect(() => {
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    function handleKeyDown(e: KeyboardEvent) {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    }
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [onClose]);

  useEffect(() => {
    if (breadcrumbsRef.current) {
      breadcrumbsRef.current.scrollLeft = breadcrumbsRef.current.scrollWidth;
    }
  }, [result?.path]);

  const currentPath = result?.path ?? '';

  const breadcrumbs = useMemo(() => {
    if (!currentPath) return [];
    const segments = currentPath.split('/').filter(Boolean);
    const items: Array<{ label: string; path: string }> = [{ label: '/', path: '/' }];
    let acc = '';
    for (const seg of segments) {
      acc += `/${seg}`;
      items.push({ label: seg, path: acc });
    }
    return items;
  }, [currentPath]);

  const visibleDirectories = useMemo(() => {
    const dirs = result?.directories ?? [];
    const q = filter.trim().toLowerCase();
    if (!q) return dirs;
    return dirs.filter((d) => d.name.toLowerCase().includes(q));
  }, [result?.directories, filter]);

  function handlePathSubmit(e: FormEvent) {
    e.preventDefault();
    void loadDirectory(pathInput.trim(), includeHidden, false);
  }

  function handleToggleHidden(next: boolean) {
    setIncludeHidden(next);
    void loadDirectory(currentPath, next, false);
  }

  const canSelect = !loading && !error && currentPath.length > 0;

  return (
    <div
      className="fixed inset-0 z-[60] flex items-center justify-center overflow-hidden overscroll-contain bg-black/75 p-3 backdrop-blur-xs sm:p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="folder-browser-title"
        onMouseDown={(e) => e.stopPropagation()}
        className="flex max-h-[90vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900 shadow-2xl"
      >
        {/* Header */}
        <div className="flex items-center justify-between gap-2 border-b border-zinc-800 px-4 py-3.5 sm:px-5">
          <div className="flex min-w-0 items-center gap-2.5">
            <svg
              className="h-4 w-4 shrink-0 text-amber-400"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
            </svg>
            <h2 id="folder-browser-title" className="truncate text-sm font-semibold text-white">
              {title}
            </h2>
            {result && result.free_space_bytes > 0 && !error && (
              <span className="shrink-0 rounded-full bg-emerald-500/15 px-2 py-0.5 font-mono text-[11px] text-emerald-400">
                {formatBytes(result.free_space_bytes)} free
              </span>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            className="cursor-pointer rounded-lg px-2 py-1 text-xs text-zinc-400 transition hover:bg-zinc-800 hover:text-white"
          >
            Close ✕
          </button>
        </div>

        {/* Path bar, breadcrumbs, filter */}
        <div className="space-y-2.5 border-b border-zinc-800 bg-zinc-950/60 px-4 py-3 sm:px-5">
          <form onSubmit={handlePathSubmit} className="flex gap-2">
            <input
              type="text"
              aria-label="Directory path"
              value={pathInput}
              onChange={(e) => setPathInput(e.target.value)}
              placeholder="/datas/medias"
              className="min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-1.5 font-mono text-xs text-white focus:border-amber-500 focus:outline-none sm:text-sm"
            />
            <button
              type="submit"
              disabled={loading}
              className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-semibold text-zinc-100 transition hover:bg-zinc-700 disabled:opacity-50"
            >
              Go
            </button>
          </form>

          {breadcrumbs.length > 0 && (
            <div
              ref={breadcrumbsRef}
              aria-label="Breadcrumb navigation"
              className="flex items-center gap-1 overflow-x-auto pb-0.5"
            >
              {breadcrumbs.map((crumb, idx) => {
                const isLast = idx === breadcrumbs.length - 1;
                return (
                  <div key={crumb.path} className="flex shrink-0 items-center gap-1">
                    {idx > 0 && <span className="text-xs text-zinc-600">›</span>}
                    <button
                      type="button"
                      onClick={() => void loadDirectory(crumb.path, includeHidden, false)}
                      className={`cursor-pointer rounded-md border px-2 py-0.5 font-mono text-[11px] transition ${
                        isLast
                          ? 'border-amber-500/40 bg-amber-500/15 font-semibold text-amber-400'
                          : 'border-transparent bg-zinc-800/80 text-zinc-300 hover:border-zinc-700 hover:text-white'
                      }`}
                    >
                      {crumb.label}
                    </button>
                  </div>
                );
              })}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2">
            <input
              type="text"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder="Filter subfolders…"
              className="min-w-[140px] flex-1 rounded-lg border border-zinc-800 bg-zinc-950 px-2.5 py-1.5 text-xs text-white placeholder:text-zinc-500 focus:border-amber-500 focus:outline-none"
            />
            <label className="flex cursor-pointer items-center gap-1.5 text-xs text-zinc-400 select-none">
              <input
                type="checkbox"
                checked={includeHidden}
                onChange={(e) => handleToggleHidden(e.target.checked)}
                className="cursor-pointer accent-amber-500"
              />
              Show hidden folders
            </label>
          </div>
        </div>

        {/* Directory list */}
        <div
          role="listbox"
          aria-label="Subdirectories"
          className="min-h-[220px] flex-1 overflow-y-auto bg-zinc-950 p-1.5"
        >
          {loading ? (
            <div className="flex h-full min-h-[200px] items-center justify-center text-xs text-zinc-500">
              Loading directories…
            </div>
          ) : error ? (
            <div className="flex h-full min-h-[200px] items-center justify-center p-4">
              <div
                role="alert"
                className="w-full max-w-sm rounded-xl border border-red-500/40 bg-red-500/10 p-4 text-center text-xs text-red-300"
              >
                <p className="font-semibold text-red-200">Unable to browse directory</p>
                <p className="mt-1 break-words font-mono text-[11px]">{error}</p>
                <button
                  type="button"
                  onClick={() => void loadDirectory('', includeHidden, false)}
                  className="mt-3 cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-100 transition hover:bg-zinc-700"
                >
                  Return to default root
                </button>
              </div>
            </div>
          ) : (
            <div className="space-y-0.5">
              {result?.parent && !filter.trim() && (
                <button
                  type="button"
                  onClick={() => void loadDirectory(result.parent!, includeHidden, false)}
                  className="flex min-h-[40px] w-full cursor-pointer items-center gap-2.5 rounded-lg border border-transparent px-3 py-2 text-left text-xs text-zinc-400 transition hover:border-zinc-800 hover:bg-zinc-900 hover:text-zinc-200"
                >
                  <svg
                    className="h-4 w-4 shrink-0 text-zinc-500"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    aria-hidden="true"
                  >
                    <polyline points="15 14 20 9 15 4" />
                    <path d="M4 20v-7a4 4 0 0 1 4-4h12" />
                  </svg>
                  <span className="font-mono">.. (Parent directory)</span>
                </button>
              )}

              {visibleDirectories.length === 0 ? (
                <div className="flex min-h-[160px] flex-col items-center justify-center p-6 text-center">
                  <p className="text-xs font-semibold text-zinc-300">
                    {filter.trim() ? 'No matching subfolders' : 'No subdirectories here'}
                  </p>
                  <p className="mt-1 text-xs text-zinc-500">
                    {filter.trim()
                      ? 'Try clearing the filter.'
                      : 'You can still select this folder as your Root Folder.'}
                  </p>
                </div>
              ) : (
                visibleDirectories.map((dir) => {
                  const isHidden = dir.name.startsWith('.');
                  return (
                    <button
                      key={dir.path}
                      type="button"
                      onClick={() => void loadDirectory(dir.path, includeHidden, false)}
                      className="group flex min-h-[40px] w-full cursor-pointer items-center justify-between gap-2 rounded-lg border border-transparent px-3 py-2 text-left text-sm transition hover:border-zinc-800 hover:bg-zinc-900"
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <svg
                          className={`h-4 w-4 shrink-0 ${isHidden ? 'text-zinc-500' : 'text-amber-400'}`}
                          viewBox="0 0 24 24"
                          fill="none"
                          stroke="currentColor"
                          strokeWidth="2"
                          strokeLinecap="round"
                          strokeLinejoin="round"
                          aria-hidden="true"
                        >
                          <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
                        </svg>
                        <span
                          className={`truncate text-xs sm:text-sm ${
                            isHidden ? 'text-zinc-500' : 'text-zinc-100'
                          }`}
                        >
                          {dir.name}
                        </span>
                      </span>
                      <span className="shrink-0 text-zinc-600 transition group-hover:text-amber-400">
                        ›
                      </span>
                    </button>
                  );
                })
              )}
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex flex-col gap-3 border-t border-zinc-800 bg-zinc-900 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:px-5">
          <div className="min-w-0 flex-1">
            <div className="text-[10px] font-medium tracking-wider text-zinc-500 uppercase">
              Selected path
            </div>
            <div className="truncate font-mono text-xs text-white" title={currentPath}>
              {currentPath || 'Choose a root folder above'}
            </div>
          </div>
          <div className="flex shrink-0 justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              className="cursor-pointer rounded-lg border border-zinc-700 px-3 py-1.5 text-xs font-medium text-zinc-300 transition hover:bg-zinc-800 hover:text-white"
            >
              Cancel
            </button>
            <button
              type="button"
              disabled={!canSelect}
              onClick={() => canSelect && onSelect(currentPath)}
              className="cursor-pointer rounded-lg bg-amber-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 transition hover:bg-amber-400 disabled:cursor-not-allowed disabled:opacity-50"
            >
              {confirmLabel}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
