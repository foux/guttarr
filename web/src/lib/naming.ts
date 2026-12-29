export const DEFAULT_SERIES_FOLDER_TEMPLATE = '{Series Title} ({Year})';

export function sanitizeFolderSegment(s: string): string {
  return s
    .replace(/[<>:"/\\|?*\x00-\x1f]/g, ' ')
    .replace(/\s{2,}/g, ' ')
    .trim();
}

export function formatSeriesFolderPreview(
  template: string,
  info: { title: string; publisher?: string; start_year?: number },
): string {
  const tpl = template.trim() || DEFAULT_SERIES_FOLDER_TEMPLATE;
  const yearStr = info.start_year && info.start_year > 0 ? String(info.start_year) : '';
  const rendered = tpl
    .replaceAll('{Series Title}', sanitizeFolderSegment(info.title))
    .replaceAll('{Year}', yearStr)
    .replaceAll('{Publisher}', sanitizeFolderSegment(info.publisher || ''))
    .replace(/\(\s*\)|\[\s*\]/g, '')
    .replace(/\s{2,}/g, ' ')
    .replaceAll(' - - ', ' - ')
    .trim()
    .replace(/[\s\-_]+$/, '')
    .trim();
  return rendered || sanitizeFolderSegment(info.title);
}

/**
 * Strips common provider disambiguation noise (Bedetheque edition markers like
 * "-02-", trailing "(Édition actuelle)" / "(1980)" / "(Dupuis)", or leading
 * "One shot : ") as an opt-in suggestion for a cleaner display/naming title.
 */
export function suggestCleanSeriesTitle(rawTitle: string): string {
  const original = rawTitle.trim();
  if (!original) return '';

  let cleaned = original.replace(/^one[\s-]?shot\s*:\s*/i, '');

  // Iteratively strip trailing parenthesized disambiguators and Bedetheque "-02-" markers.
  let prev = '';
  while (cleaned !== prev) {
    prev = cleaned;
    cleaned = cleaned
      .replace(/\s*\([^()]*\)\s*$/, '')
      .replace(/\s*-\d{1,3}-\s*$/, '')
      .trim();
  }

  cleaned = cleaned
    .replace(/\s{2,}/g, ' ')
    .replace(/[\s\-:]+$/, '')
    .trim();

  return cleaned || original;
}
