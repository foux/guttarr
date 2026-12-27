import { useCallback, useEffect, useMemo, useState } from 'react';
import { api, type CalendarItem } from '../lib/api';

interface Props {
  onOpenSeries: (seriesId: string) => void;
}

function formatYMD(d: Date): string {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

export function CalendarView({ onOpenSeries }: Props) {
  const now = useMemo(() => new Date(), []);
  const [year, setYear] = useState(now.getFullYear());
  const [month, setMonth] = useState(now.getMonth()); // 0-indexed
  const [mode, setMode] = useState<'month' | 'agenda'>('month');
  const [monitoredOnly, setMonitoredOnly] = useState(true);
  const [items, setItems] = useState<CalendarItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const monthStart = useMemo(() => new Date(year, month, 1), [year, month]);
  const monthEnd = useMemo(() => new Date(year, month + 1, 0), [year, month]);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.listCalendar(formatYMD(monthStart), formatYMD(monthEnd));
      setItems(res.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load calendar');
    } finally {
      setLoading(false);
    }
  }, [monthStart, monthEnd]);

  useEffect(() => {
    void load();
  }, [load]);

  function shiftMonth(delta: number) {
    const next = new Date(year, month + delta, 1);
    setYear(next.getFullYear());
    setMonth(next.getMonth());
  }

  const filtered = useMemo(
    () => (monitoredOnly ? items.filter((i) => i.monitored) : items),
    [items, monitoredOnly],
  );

  const byDate = useMemo(() => {
    const map = new Map<string, CalendarItem[]>();
    for (const item of filtered) {
      const list = map.get(item.release_date) ?? [];
      list.push(item);
      map.set(item.release_date, list);
    }
    return map;
  }, [filtered]);

  // Build Monday-first calendar cells.
  const cells = useMemo(() => {
    const firstDow = (monthStart.getDay() + 6) % 7; // Mon=0..Sun=6
    const daysInMonth = monthEnd.getDate();
    const result: Array<{ date: Date | null; ymd: string }> = [];
    for (let i = 0; i < firstDow; i++) {
      result.push({ date: null, ymd: `pad-${i}` });
    }
    for (let day = 1; day <= daysInMonth; day++) {
      const d = new Date(year, month, day);
      result.push({ date: d, ymd: formatYMD(d) });
    }
    return result;
  }, [year, month, monthStart, monthEnd]);

  const todayYMD = formatYMD(now);
  const monthLabel = monthStart.toLocaleDateString('en-US', { month: 'long', year: 'numeric' });

  function badgeStyle(item: CalendarItem): string {
    if (item.has_file || item.status === 'downloaded') {
      return 'border-emerald-500 bg-emerald-500/15 text-emerald-300';
    }
    if (item.status === 'downloading') {
      return 'border-sky-500 bg-sky-500/15 text-sky-300';
    }
    if (item.release_date <= todayYMD && item.monitored) {
      return 'border-amber-500 bg-amber-500/15 text-amber-300';
    }
    return 'border-zinc-600 bg-zinc-800 text-zinc-300';
  }

  return (
    <div className="max-w-6xl space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight text-white">Release Calendar</h1>
          <p className="mt-1 text-sm text-zinc-400">
            Upcoming and recent releases for your tracked series.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <label className="flex cursor-pointer items-center gap-2 rounded-lg border border-zinc-800 bg-zinc-900 px-3 py-1.5 text-xs text-zinc-300">
            <input
              type="checkbox"
              checked={monitoredOnly}
              onChange={(e) => setMonitoredOnly(e.target.checked)}
              className="accent-amber-500"
            />
            Monitored only
          </label>
          <div className="inline-flex rounded-lg border border-zinc-800 bg-zinc-900 p-0.5 text-xs">
            <button
              type="button"
              onClick={() => setMode('month')}
              className={`cursor-pointer rounded-md px-3 py-1.5 font-medium ${
                mode === 'month' ? 'bg-zinc-800 text-white' : 'text-zinc-400 hover:text-zinc-200'
              }`}
            >
              Month
            </button>
            <button
              type="button"
              onClick={() => setMode('agenda')}
              className={`cursor-pointer rounded-md px-3 py-1.5 font-medium ${
                mode === 'agenda' ? 'bg-zinc-800 text-white' : 'text-zinc-400 hover:text-zinc-200'
              }`}
            >
              Agenda
            </button>
          </div>
          <button
            type="button"
            onClick={() => shiftMonth(-1)}
            className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1.5 text-xs text-zinc-200 hover:bg-zinc-700"
          >
            ◀
          </button>
          <button
            type="button"
            onClick={() => {
              setYear(now.getFullYear());
              setMonth(now.getMonth());
            }}
            className="cursor-pointer rounded-lg border border-zinc-800 bg-zinc-900 px-3 py-1.5 font-mono text-xs text-zinc-200 hover:bg-zinc-800"
          >
            {monthLabel}
          </button>
          <button
            type="button"
            onClick={() => shiftMonth(1)}
            className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1.5 text-xs text-zinc-200 hover:bg-zinc-700"
          >
            ▶
          </button>
        </div>
      </div>

      {error && (
        <div className="rounded-xl border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-300">
          {error}
        </div>
      )}

      {loading ? (
        <div className="rounded-2xl border border-zinc-800 bg-zinc-900/50 p-10 text-center text-sm text-zinc-500">
          Loading calendar…
        </div>
      ) : mode === 'month' ? (
        <div className="rounded-2xl border border-zinc-800 bg-zinc-900/60 p-4">
          <div className="mb-3 flex flex-wrap gap-4 text-xs text-zinc-400">
            <span className="flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-full bg-emerald-400" /> Downloaded
            </span>
            <span className="flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-full bg-amber-400" /> Wanted
            </span>
            <span className="flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-full bg-sky-400" /> Downloading
            </span>
            <span className="flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-full bg-zinc-500" /> Upcoming
            </span>
          </div>

          <div className="grid grid-cols-7 gap-2 text-center text-xs font-semibold uppercase tracking-wider text-zinc-500">
            {['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'].map((d) => (
              <div key={d} className="pb-1">
                {d}
              </div>
            ))}
          </div>

          <div className="grid grid-cols-2 gap-2 sm:grid-cols-7">
            {cells.map((cell) => {
              if (!cell.date) {
                return (
                  <div
                    key={cell.ymd}
                    className="hidden min-h-24 rounded-xl border border-zinc-800/40 bg-zinc-950/40 sm:block"
                  />
                );
              }
              const dayEvents = byDate.get(cell.ymd) ?? [];
              const isToday = cell.ymd === todayYMD;
              return (
                <div
                  key={cell.ymd}
                  className={`min-h-24 rounded-xl border p-2 ${
                    isToday
                      ? 'border-amber-500/70 bg-zinc-950'
                      : 'border-zinc-800 bg-zinc-950/70'
                  }`}
                >
                  <div className="mb-1 flex items-center justify-between font-mono text-xs text-zinc-400">
                    <span>{cell.date.getDate()}</span>
                    {isToday && <span className="text-[10px] font-semibold text-amber-400">Today</span>}
                  </div>
                  <div className="space-y-1">
                    {dayEvents.map((ev) => (
                      <button
                        key={ev.issue_id}
                        type="button"
                        onClick={() => onOpenSeries(ev.series_id)}
                        className={`block w-full cursor-pointer truncate rounded-md border-l-2 px-1.5 py-1 text-left text-[11px] font-medium hover:brightness-110 ${badgeStyle(ev)}`}
                        title={`${ev.series_title} #${ev.issue_number}${ev.issue_title ? ` — ${ev.issue_title}` : ''}`}
                      >
                        {ev.series_title} #{ev.issue_number}
                      </button>
                    ))}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      ) : (
        <div className="overflow-hidden rounded-2xl border border-zinc-800 bg-zinc-900/60">
          {filtered.length === 0 ? (
            <div className="p-10 text-center text-sm text-zinc-500">
              No releases scheduled in {monthLabel}.
            </div>
          ) : (
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-800 bg-zinc-950/60 text-zinc-400">
                <tr>
                  <th className="px-4 py-3 font-medium">Release Date</th>
                  <th className="px-4 py-3 font-medium">Series</th>
                  <th className="px-4 py-3 font-medium">Issue</th>
                  <th className="px-4 py-3 font-medium">Status</th>
                  <th className="px-4 py-3 text-right font-medium">Action</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800/70">
                {filtered.map((ev) => (
                  <tr key={ev.issue_id} className="hover:bg-zinc-800/30">
                    <td className="px-4 py-3 font-mono text-zinc-300">{ev.release_date}</td>
                    <td className="px-4 py-3 font-semibold text-white">{ev.series_title}</td>
                    <td className="px-4 py-3 text-zinc-300">
                      #{ev.issue_number} {ev.issue_title ? `· ${ev.issue_title}` : ''}
                    </td>
                    <td className="px-4 py-3">
                      <span
                        className={`rounded-full border-l-0 px-2.5 py-0.5 font-mono capitalize ${badgeStyle(ev)}`}
                      >
                        {ev.has_file ? 'downloaded' : ev.status}
                      </span>
                    </td>
                    <td className="px-4 py-3 text-right">
                      <button
                        type="button"
                        onClick={() => onOpenSeries(ev.series_id)}
                        className="cursor-pointer rounded-lg border border-zinc-700 bg-zinc-800 px-2.5 py-1 text-xs font-medium text-zinc-200 hover:bg-zinc-700"
                      >
                        Open Series
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      )}
    </div>
  );
}
