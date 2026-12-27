import { useCallback, useEffect, useState, type ChangeEvent, type FormEvent } from 'react';
import { api, type ReadingListDetail, type ReadingListSummary } from '../lib/api';

interface ReadingListsViewProps {
  isAdmin: boolean;
}

export function ReadingListsView({ isAdmin }: ReadingListsViewProps) {
  const [lists, setLists] = useState<ReadingListSummary[]>([]);
  const [selected, setSelected] = useState<ReadingListDetail | null>(null);
  const [showImport, setShowImport] = useState(false);
  const [xmlText, setXmlText] = useState('');
  const [description, setDescription] = useState('');
  const [loading, setLoading] = useState(true);
  const [importing, setImporting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadLists = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.listReadingLists();
      setLists(res.reading_lists);
      if (res.reading_lists.length > 0 && !selected) {
        const detail = await api.getReadingList(res.reading_lists[0].id);
        setSelected(detail);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load reading lists');
    } finally {
      setLoading(false);
    }
  }, [selected]);

  useEffect(() => {
    void loadLists();
  }, [loadLists]);

  async function selectList(id: string) {
    const detail = await api.getReadingList(id);
    setSelected(detail);
  }

  async function handleFileUpload(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    const text = await file.text();
    setXmlText(text);
  }

  async function handleImport(e: FormEvent) {
    e.preventDefault();
    if (!xmlText.trim()) return;
    setImporting(true);
    setError(null);
    try {
      const created = await api.importReadingList(xmlText, description);
      setShowImport(false);
      setXmlText('');
      setDescription('');
      setSelected(created);
      const res = await api.listReadingLists();
      setLists(res.reading_lists);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Invalid CBL XML');
    } finally {
      setImporting(false);
    }
  }

  async function handleDelete(id: string) {
    await api.deleteReadingList(id);
    setSelected(null);
    const res = await api.listReadingLists();
    setLists(res.reading_lists);
  }

  return (
    <div className="max-w-6xl space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold tracking-tight text-white">Reading Lists (.cbl)</h1>
          <p className="mt-1 text-xs text-zinc-400">
            Import ComicBookLover (.cbl) reading orders, match entries against your library, and
            export updated lists.
          </p>
        </div>
        {isAdmin && (
          <button
            type="button"
            onClick={() => setShowImport(true)}
            className="cursor-pointer rounded-xl bg-amber-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-amber-400"
          >
            + Import .cbl
          </button>
        )}
      </div>

      {error && (
        <div role="alert" className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {loading ? (
        <p className="text-sm text-zinc-500">Loading reading lists…</p>
      ) : lists.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 p-10 text-center text-xs text-zinc-400">
          No reading lists imported yet. Click <strong>+ Import .cbl</strong> to upload a
          ComicBookLover XML reading list.
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
          <div className="space-y-2.5">
            {lists.map((l) => (
              <div
                key={l.id}
                onClick={() => void selectList(l.id)}
                className={`cursor-pointer space-y-1.5 rounded-2xl border p-4 transition ${
                  selected?.id === l.id
                    ? 'border-amber-500 bg-zinc-900'
                    : 'border-zinc-800 bg-zinc-900/60 hover:border-zinc-700'
                }`}
              >
                <div className="flex items-center justify-between gap-2">
                  <h2 className="truncate text-sm font-semibold text-white">{l.name}</h2>
                  <span className="shrink-0 rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-xs text-amber-400">
                    {l.owned_count}/{l.total_count}
                  </span>
                </div>
                {l.description && <p className="text-xs text-zinc-400">{l.description}</p>}
                <div className="flex items-center justify-between pt-1 text-xs">
                  <a
                    href={`/api/v1/reading-lists/${encodeURIComponent(l.id)}/export`}
                    onClick={(e) => e.stopPropagation()}
                    className="text-amber-400 hover:underline"
                  >
                    Export .cbl ↓
                  </a>
                  {isAdmin && (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleDelete(l.id);
                      }}
                      className="cursor-pointer text-red-400 hover:underline"
                    >
                      Delete
                    </button>
                  )}
                </div>
              </div>
            ))}
          </div>

          {selected && (
            <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/70 md:col-span-2">
              <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 text-xs">
                <span className="font-semibold text-white">{selected.name}</span>
                <span className="font-mono text-zinc-400">
                  {selected.owned_count} / {selected.total_count} owned
                </span>
              </div>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-zinc-800 text-zinc-400">
                    <tr>
                      <th className="w-10 px-4 py-2">#</th>
                      <th className="px-3 py-2">Series</th>
                      <th className="px-3 py-2">Issue</th>
                      <th className="px-3 py-2">Year</th>
                      <th className="px-3 py-2">Status</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-zinc-800">
                    {selected.entries.map((e) => (
                      <tr key={e.id}>
                        <td className="px-4 py-2 font-mono text-zinc-500">{e.position}</td>
                        <td className="px-3 py-2 font-medium text-zinc-200">{e.series_name}</td>
                        <td className="px-3 py-2 font-mono text-zinc-300">#{e.issue_number}</td>
                        <td className="px-3 py-2 font-mono text-zinc-400">{e.year || '—'}</td>
                        <td className="px-3 py-2">
                          <span
                            className={`rounded-full px-2 py-0.5 font-mono capitalize ${
                              e.status === 'owned'
                                ? 'bg-emerald-500/15 text-emerald-300'
                                : e.status === 'wanted'
                                  ? 'bg-amber-500/15 text-amber-300'
                                  : 'bg-zinc-800 text-zinc-400'
                            }`}
                          >
                            {e.status}
                          </span>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}
        </div>
      )}

      {showImport && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
          <div
            role="dialog"
            aria-modal="true"
            className="w-full max-w-lg space-y-4 rounded-2xl border border-zinc-800 bg-zinc-900 p-6 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <h2 className="text-base font-semibold text-white">Import Reading List (.cbl)</h2>
              <button
                type="button"
                onClick={() => setShowImport(false)}
                className="cursor-pointer text-xs text-zinc-400 hover:text-white"
              >
                Close ✕
              </button>
            </div>
            <form onSubmit={handleImport} className="space-y-3 text-xs">
              <div>
                <label className="mb-1 block font-medium text-zinc-400">Upload .cbl File</label>
                <input
                  type="file"
                  accept=".cbl,.xml"
                  onChange={(e) => void handleFileUpload(e)}
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-zinc-300"
                />
              </div>
              <div>
                <label className="mb-1 block font-medium text-zinc-400">Description (optional)</label>
                <input
                  type="text"
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  placeholder="Reading order notes..."
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-xs text-white"
                />
              </div>
              <div>
                <label className="mb-1 block font-medium text-zinc-400">CBL XML Content</label>
                <textarea
                  required
                  rows={6}
                  value={xmlText}
                  onChange={(e) => setXmlText(e.target.value)}
                  placeholder="<ReadingList><Name>...</Name><Books>...</Books></ReadingList>"
                  className="w-full rounded-lg border border-zinc-700 bg-zinc-950 p-3 font-mono text-xs text-white"
                />
              </div>
              <div className="flex justify-end gap-2 border-t border-zinc-800 pt-3">
                <button
                  type="button"
                  onClick={() => setShowImport(false)}
                  className="cursor-pointer rounded-lg border border-zinc-700 px-3.5 py-2 text-zinc-300"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={importing}
                  className="cursor-pointer rounded-lg bg-amber-500 px-4 py-2 font-semibold text-zinc-950 disabled:opacity-50"
                >
                  {importing ? 'Importing…' : 'Import CBL'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
