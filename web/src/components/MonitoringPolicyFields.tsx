import type { MonitorPolicy } from '../lib/api';
import {
  applyPresetSelection,
  describeMonitoringPolicy,
  syncPolicyFromToggles,
  type MonitoringRuleState,
} from '../lib/monitoring';

interface MonitoringPolicyFieldsProps {
  idPrefix: string;
  policy: MonitorPolicy;
  specials: boolean;
  omnibuses: boolean;
  onChange: (next: MonitoringRuleState) => void;
  showDescription?: boolean;
}

export function MonitoringPolicyFields({
  idPrefix,
  policy,
  specials,
  omnibuses,
  onChange,
  showDescription = true,
}: MonitoringPolicyFieldsProps) {
  const isNone = policy === 'none';

  return (
    <div className="space-y-3">
      <div className="space-y-1">
        <label htmlFor={`${idPrefix}-policy`} className="block text-xs font-medium text-zinc-400">
          Monitoring Preset
        </label>
        <select
          id={`${idPrefix}-policy`}
          value={policy}
          onChange={(e) =>
            onChange(applyPresetSelection(e.target.value as MonitorPolicy, specials, omnibuses))
          }
          className="w-full rounded-lg border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm text-white"
        >
          <option value="main_only">Main volumes only</option>
          <option value="all">All (including specials &amp; omnibuses)</option>
          <option value="future">Future only</option>
          <option value="none">None (unmonitored)</option>
        </select>
      </div>

      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
        <label
          className={`flex cursor-pointer items-start gap-2.5 rounded-lg border border-zinc-800 bg-zinc-900/70 p-2.5 transition ${
            isNone ? 'pointer-events-none opacity-45' : 'hover:border-zinc-700'
          }`}
        >
          <input
            type="checkbox"
            disabled={isNone}
            checked={isNone ? false : specials}
            onChange={(e) => onChange(syncPolicyFromToggles(policy, e.target.checked, omnibuses))}
            className="mt-0.5 h-4 w-4 accent-amber-500"
          />
          <span className="min-w-0">
            <span className="block text-xs font-semibold text-zinc-100">Specials (HS)</span>
            <span className="block text-[11px] text-zinc-400">Auto-monitor hors-série issues</span>
          </span>
        </label>

        <label
          className={`flex cursor-pointer items-start gap-2.5 rounded-lg border border-zinc-800 bg-zinc-900/70 p-2.5 transition ${
            isNone ? 'pointer-events-none opacity-45' : 'hover:border-zinc-700'
          }`}
        >
          <input
            type="checkbox"
            disabled={isNone}
            checked={isNone ? false : omnibuses}
            onChange={(e) => onChange(syncPolicyFromToggles(policy, specials, e.target.checked))}
            className="mt-0.5 h-4 w-4 accent-amber-500"
          />
          <span className="min-w-0">
            <span className="block text-xs font-semibold text-zinc-100">Omnibuses (Intégrales)</span>
            <span className="block text-[11px] text-zinc-400">Auto-monitor omnibus editions</span>
          </span>
        </label>
      </div>

      {showDescription && (
        <p className="rounded-lg border border-amber-500/20 bg-amber-500/8 px-3 py-2 text-[11px] leading-relaxed text-zinc-300">
          {describeMonitoringPolicy(policy, specials, omnibuses)}
        </p>
      )}
    </div>
  );
}
