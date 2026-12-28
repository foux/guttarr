import type { Issue, MonitorPolicy } from './api';

export interface MonitoringRuleState {
  policy: MonitorPolicy;
  specials: boolean;
  omnibuses: boolean;
}

export function formatMonitoringPolicy(
  policy: MonitorPolicy,
  specials: boolean,
  omnibuses: boolean,
): string {
  if (policy === 'none') return 'None (Unmonitored)';
  if (policy === 'all' || (policy === 'main_only' && specials && omnibuses)) {
    return 'All (Main + HS + Intégrales)';
  }
  const extras: string[] = [];
  if (specials) extras.push('HS');
  if (omnibuses) extras.push('Intégrales');
  if (extras.length === 0) {
    return policy === 'future' ? 'Future (Main only)' : 'Main volumes only';
  }
  return `${policy === 'future' ? 'Future' : 'Main'} + ${extras.join(' & ')}`;
}

export function describeMonitoringPolicy(
  policy: MonitorPolicy,
  specials: boolean,
  omnibuses: boolean,
): string {
  if (policy === 'none') {
    return 'New issues are added unmonitored. Automatic search skips this series unless individual issues are starred manually.';
  }
  const scope =
    policy === 'future'
      ? 'only upcoming future issues (release date after today)'
      : 'all regular volumes/issues';
  const included: string[] = [];
  const excluded: string[] = [];
  (specials ? included : excluded).push('Specials (HS)');
  (omnibuses ? included : excluded).push('Omnibuses (Intégrales)');

  let text = `Monitors ${scope}`;
  if (included.length > 0) {
    text += `, plus ${included.join(' and ')}`;
  }
  text += '.';
  if (excluded.length > 0) {
    text += ` ${excluded.join(' and ')} are added unmonitored.`;
  }
  return text;
}

export function policyBadgeClass(policy: MonitorPolicy): string {
  switch (policy) {
    case 'none':
      return 'border border-zinc-700 bg-zinc-800/80 text-zinc-400';
    case 'all':
      return 'border border-amber-500/30 bg-amber-500/15 text-amber-300';
    case 'future':
      return 'border border-violet-500/30 bg-violet-500/15 text-violet-300';
    default:
      return 'border border-emerald-500/30 bg-emerald-500/15 text-emerald-300';
  }
}

export function applyPresetSelection(
  nextPolicy: MonitorPolicy,
  currentSpecials: boolean,
  currentOmnibuses: boolean,
): MonitoringRuleState {
  if (nextPolicy === 'all') {
    return { policy: 'all', specials: true, omnibuses: true };
  }
  if (nextPolicy === 'none' || nextPolicy === 'main_only') {
    return { policy: nextPolicy, specials: false, omnibuses: false };
  }
  return { policy: nextPolicy, specials: currentSpecials, omnibuses: currentOmnibuses };
}

export function syncPolicyFromToggles(
  currentPolicy: MonitorPolicy,
  specials: boolean,
  omnibuses: boolean,
): MonitoringRuleState {
  if (currentPolicy === 'all' && (!specials || !omnibuses)) {
    return { policy: 'main_only', specials, omnibuses };
  }
  if (currentPolicy === 'main_only' && specials && omnibuses) {
    return { policy: 'all', specials: true, omnibuses: true };
  }
  return { policy: currentPolicy, specials, omnibuses };
}

function isReleaseAfterToday(releaseDate: string): boolean {
  const trimmed = releaseDate.trim();
  if (!trimmed) return false;
  const now = new Date();
  const cy = now.getUTCFullYear();
  const cm = now.getUTCMonth() + 1;
  const cd = now.getUTCDate();

  const full = /^(\d{4})-(\d{2})-(\d{2})$/.exec(trimmed);
  if (full) {
    const y = Number(full[1]);
    const m = Number(full[2]);
    const d = Number(full[3]);
    if (y !== cy) return y > cy;
    if (m !== cm) return m > cm;
    return d > cd;
  }
  const ym = /^(\d{4})-(\d{2})$/.exec(trimmed);
  if (ym) {
    const y = Number(ym[1]);
    const m = Number(ym[2]);
    if (y !== cy) return y > cy;
    return m > cm;
  }
  const my = /^(\d{2})\/(\d{4})$/.exec(trimmed);
  if (my) {
    const m = Number(my[1]);
    const y = Number(my[2]);
    if (y !== cy) return y > cy;
    return m > cm;
  }
  const yOnly = /^(\d{4})$/.exec(trimmed);
  if (yOnly) {
    return Number(yOnly[1]) > cy;
  }
  return false;
}

export function shouldMonitorIssuePreview(issue: Issue, rule: MonitoringRuleState): boolean {
  if (rule.policy === 'none') return false;
  if (issue.issue_type === 'special' && !rule.specials) return false;
  if (issue.issue_type === 'omnibus' && !rule.omnibuses) return false;
  if (rule.policy === 'future') {
    return isReleaseAfterToday(issue.release_date);
  }
  return true;
}
