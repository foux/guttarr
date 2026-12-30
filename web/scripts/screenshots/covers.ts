export type CoverStyle = 'bd' | 'comic' | 'manga';

export interface CoverSpec {
  id: string;
  title: string;
  publisher: string;
  badge: string;
  style: CoverStyle;
  palette: [string, string, string]; // [bgTop, bgBottom, accent]
  motif:
    | 'arch'
    | 'fog'
    | 'compass'
    | 'dunes'
    | 'orbit'
    | 'city'
    | 'star'
    | 'blade'
    | 'alchemy'
    | 'cyber';
}

function escapeXML(input: string): string {
  return input
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&apos;');
}

function renderMotif(spec: CoverSpec): string {
  const [, , accent] = spec.palette;
  switch (spec.motif) {
    case 'arch':
      return `
        <circle cx="200" cy="290" r="126" fill="${accent}" fill-opacity="0.14" />
        <circle cx="200" cy="272" r="76" fill="${accent}" fill-opacity="0.24" />
        <path d="M88 455 L88 286 A112 112 0 0 1 312 286 L312 455 Z" fill="none" stroke="${accent}" stroke-opacity="0.72" stroke-width="3.5" />
        <path d="M124 455 L124 302 A76 76 0 0 1 276 302 L276 455 Z" fill="#09090b" fill-opacity="0.46" stroke="#ffffff" stroke-opacity="0.26" stroke-width="2" />
        <path d="M46 455 L152 332 L218 390 L286 318 L354 455 Z" fill="#09090b" fill-opacity="0.65" />
        <circle cx="200" cy="224" r="22" fill="#fef3c7" fill-opacity="0.95" />
        <circle cx="132" cy="196" r="3" fill="#ffffff" fill-opacity="0.7" />
        <circle cx="276" cy="204" r="2.5" fill="#ffffff" fill-opacity="0.6" />
        <circle cx="256" cy="176" r="2" fill="${accent}" fill-opacity="0.85" />
      `;
    case 'fog':
      return `
        <circle cx="288" cy="204" r="34" fill="${accent}" fill-opacity="0.22" />
        <circle cx="288" cy="204" r="18" fill="#e0f2fe" fill-opacity="0.85" />
        <rect x="54" y="218" width="56" height="232" rx="4" fill="#09090b" fill-opacity="0.48" />
        <rect x="124" y="176" width="84" height="274" rx="4" fill="#09090b" fill-opacity="0.62" />
        <rect x="222" y="236" width="62" height="214" rx="4" fill="#09090b" fill-opacity="0.52" />
        <rect x="298" y="200" width="48" height="250" rx="4" fill="#09090b" fill-opacity="0.44" />
        <rect x="144" y="206" width="14" height="20" fill="${accent}" fill-opacity="0.9" />
        <rect x="174" y="206" width="14" height="20" fill="${accent}" fill-opacity="0.55" />
        <rect x="144" y="246" width="14" height="20" fill="${accent}" fill-opacity="0.45" />
        <rect x="174" y="286" width="14" height="20" fill="${accent}" fill-opacity="0.8" />
        <rect x="242" y="264" width="14" height="20" fill="${accent}" fill-opacity="0.8" />
        <path d="M10 366 Q120 332 220 366 T390 356 L390 460 L10 460 Z" fill="#ffffff" fill-opacity="0.14" />
        <path d="M10 398 Q140 370 256 402 T390 392 L390 460 L10 460 Z" fill="#ffffff" fill-opacity="0.2" />
      `;
    case 'compass':
      return `
        <circle cx="200" cy="300" r="126" fill="none" stroke="${accent}" stroke-opacity="0.3" stroke-width="1.5" />
        <circle cx="200" cy="300" r="106" fill="none" stroke="${accent}" stroke-opacity="0.58" stroke-width="2.5" stroke-dasharray="6 6" />
        <circle cx="200" cy="300" r="78" fill="#09090b" fill-opacity="0.36" stroke="#ffffff" stroke-opacity="0.32" stroke-width="2" />
        <polygon points="200,178 220,282 200,300 180,282" fill="${accent}" />
        <polygon points="200,422 220,318 200,300 180,318" fill="#e4e4e7" fill-opacity="0.8" />
        <polygon points="78,300 182,280 200,300 182,320" fill="#e4e4e7" fill-opacity="0.48" />
        <polygon points="322,300 218,280 200,300 218,320" fill="${accent}" fill-opacity="0.72" />
        <circle cx="200" cy="300" r="12" fill="#ffffff" />
      `;
    case 'dunes':
      return `
        <circle cx="268" cy="234" r="52" fill="${accent}" fill-opacity="0.9" />
        <circle cx="268" cy="234" r="82" fill="${accent}" fill-opacity="0.2" />
        <path d="M0 364 Q118 282 242 350 T400 330 L400 470 L0 470 Z" fill="#09090b" fill-opacity="0.38" />
        <path d="M0 402 Q160 338 284 394 T400 380 L400 470 L0 470 Z" fill="#09090b" fill-opacity="0.66" />
        <path d="M126 322 L144 274 L162 322 Z" fill="#fef3c7" fill-opacity="0.86" />
        <path d="M168 332 L180 300 L192 332 Z" fill="#ffffff" fill-opacity="0.55" />
      `;
    case 'orbit':
      return `
        <circle cx="90" cy="196" r="2.5" fill="#ffffff" fill-opacity="0.65" />
        <circle cx="318" cy="212" r="2" fill="#ffffff" fill-opacity="0.55" />
        <circle cx="294" cy="396" r="2.5" fill="${accent}" fill-opacity="0.8" />
        <ellipse cx="200" cy="300" rx="154" ry="48" transform="rotate(-22 200 300)" fill="none" stroke="${accent}" stroke-width="3.5" stroke-opacity="0.88" />
        <ellipse cx="200" cy="300" rx="124" ry="36" transform="rotate(18 200 300)" fill="none" stroke="#ffffff" stroke-width="1.75" stroke-opacity="0.48" />
        <circle cx="200" cy="300" r="60" fill="#09090b" fill-opacity="0.62" stroke="${accent}" stroke-width="3.5" />
        <circle cx="200" cy="300" r="40" fill="${accent}" fill-opacity="0.34" />
        <circle cx="322" cy="242" r="12" fill="#ffffff" />
        <circle cx="88" cy="346" r="8" fill="${accent}" />
      `;
    case 'city':
      return `
        <circle cx="200" cy="252" r="110" fill="${accent}" fill-opacity="0.16" />
        <polygon points="30,455 30,300 84,268 110,268 110,455" fill="#09090b" fill-opacity="0.58" />
        <polygon points="120,455 120,224 180,192 216,214 216,455" fill="#09090b" fill-opacity="0.76" />
        <polygon points="226,455 226,252 292,230 308,455" fill="#09090b" fill-opacity="0.64" />
        <polygon points="316,455 316,288 370,272 370,455" fill="#09090b" fill-opacity="0.5" />
        <line x1="152" y1="192" x2="152" y2="148" stroke="${accent}" stroke-width="3.5" />
        <circle cx="152" cy="144" r="7" fill="${accent}" />
        <rect x="142" y="242" width="12" height="16" fill="${accent}" fill-opacity="0.85" />
        <rect x="166" y="242" width="12" height="16" fill="${accent}" fill-opacity="0.45" />
        <rect x="142" y="274" width="12" height="16" fill="${accent}" fill-opacity="0.6" />
        <rect x="248" y="274" width="14" height="16" fill="${accent}" fill-opacity="0.75" />
        <path d="M30 342 L370 286" stroke="${accent}" stroke-opacity="0.55" stroke-width="2.5" />
      `;
    case 'star':
      return `
        <circle cx="200" cy="300" r="118" fill="${accent}" fill-opacity="0.14" />
        <polygon points="200,180 227,268 318,268 245,320 272,408 200,354 128,408 155,320 82,268 173,268" fill="${accent}" fill-opacity="0.24" stroke="${accent}" stroke-width="3.5" />
        <polygon points="200,218 218,278 278,278 229,314 248,372 200,336 152,372 171,314 122,278 182,278" fill="#09090b" fill-opacity="0.48" stroke="#ffffff" stroke-opacity="0.62" stroke-width="2" />
        <circle cx="200" cy="302" r="16" fill="#ffffff" fill-opacity="0.92" />
      `;
    case 'blade':
      return `
        <circle cx="200" cy="296" r="102" fill="${accent}" fill-opacity="0.24" />
        <circle cx="200" cy="296" r="76" fill="none" stroke="${accent}" stroke-opacity="0.5" stroke-width="2" />
        <path d="M90 420 L276 182 L302 198 L126 432 Z" fill="#ffffff" fill-opacity="0.92" />
        <path d="M124 430 L302 198 L314 206 L142 434 Z" fill="${accent}" fill-opacity="0.94" />
        <path d="M74 376 L144 428" stroke="#09090b" stroke-width="9" stroke-linecap="round" />
        <line x1="72" y1="242" x2="328" y2="342" stroke="${accent}" stroke-opacity="0.62" stroke-width="2.5" stroke-dasharray="10 6" />
      `;
    case 'alchemy':
      return `
        <circle cx="200" cy="300" r="112" fill="none" stroke="${accent}" stroke-width="3" stroke-opacity="0.82" />
        <circle cx="200" cy="300" r="88" fill="none" stroke="#ffffff" stroke-width="1.75" stroke-opacity="0.48" />
        <polygon points="200,196 290,352 110,352" fill="none" stroke="${accent}" stroke-width="3.5" />
        <polygon points="200,404 290,248 110,248" fill="none" stroke="#ffffff" stroke-opacity="0.68" stroke-width="2.2" />
        <circle cx="200" cy="300" r="24" fill="${accent}" fill-opacity="0.88" />
        <circle cx="200" cy="300" r="10" fill="#ffffff" fill-opacity="0.9" />
      `;
    case 'cyber':
      return `
        <rect x="70" y="208" width="260" height="184" rx="16" fill="#09090b" fill-opacity="0.58" stroke="${accent}" stroke-width="3.5" />
        <line x1="70" y1="254" x2="330" y2="254" stroke="#ffffff" stroke-opacity="0.16" stroke-width="2" />
        <line x1="70" y1="300" x2="330" y2="300" stroke="#ffffff" stroke-opacity="0.16" stroke-width="2" />
        <line x1="70" y1="346" x2="330" y2="346" stroke="#ffffff" stroke-opacity="0.16" stroke-width="2" />
        <path d="M94 358 L146 284 L196 328 L252 242 L308 358" fill="none" stroke="${accent}" stroke-width="5.5" stroke-linejoin="round" stroke-linecap="round" />
        <circle cx="146" cy="284" r="6" fill="${accent}" />
        <circle cx="252" cy="242" r="10" fill="#ffffff" />
      `;
  }
}

export function renderCoverSVG(spec: CoverSpec): string {
  const [bgTop, bgBottom, accent] = spec.palette;

  const styleChrome =
    spec.style === 'bd'
      ? `
        <rect x="18" y="18" width="364" height="564" rx="12" fill="none" stroke="#ffffff" stroke-opacity="0.22" stroke-width="2" />
        <rect x="18" y="18" width="364" height="44" rx="12" fill="#09090b" fill-opacity="0.52" />
        <text x="36" y="46" fill="${accent}" font-family="ui-sans-serif, system-ui, sans-serif" font-size="13" font-weight="700" letter-spacing="2.2">${escapeXML(spec.publisher.toUpperCase())}</text>
        <text x="364" y="46" text-anchor="end" fill="#e4e4e7" font-family="ui-monospace, monospace" font-size="13" font-weight="700">${escapeXML(spec.badge)}</text>
      `
      : spec.style === 'comic'
        ? `
        <rect x="0" y="0" width="400" height="56" fill="#09090b" fill-opacity="0.72" />
        <rect x="20" y="12" width="54" height="32" rx="6" fill="${accent}" />
        <text x="47" y="33" text-anchor="middle" fill="#09090b" font-family="ui-monospace, monospace" font-size="15" font-weight="900">${escapeXML(spec.badge)}</text>
        <text x="378" y="34" text-anchor="end" fill="#f4f4f5" font-family="ui-sans-serif, system-ui, sans-serif" font-size="13" font-weight="800" letter-spacing="2">${escapeXML(spec.publisher.toUpperCase())}</text>
      `
        : `
        <rect x="0" y="0" width="18" height="600" fill="${accent}" fill-opacity="0.92" />
        <rect x="292" y="20" width="84" height="30" rx="15" fill="#09090b" fill-opacity="0.68" stroke="${accent}" stroke-width="1.5" />
        <text x="334" y="40" text-anchor="middle" fill="#ffffff" font-family="ui-monospace, monospace" font-size="12" font-weight="700">${escapeXML(spec.badge)}</text>
        <text x="38" y="41" fill="#e4e4e7" fill-opacity="0.9" font-family="ui-sans-serif, system-ui, sans-serif" font-size="13" font-weight="700" letter-spacing="2">${escapeXML(spec.publisher.toUpperCase())}</text>
      `;

  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 600" width="400" height="600" role="img" aria-label="${escapeXML(spec.title)}">
  <defs>
    <linearGradient id="bg-${escapeXML(spec.id)}" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="${bgTop}" />
      <stop offset="100%" stop-color="${bgBottom}" />
    </linearGradient>
    <radialGradient id="glow-${escapeXML(spec.id)}" cx="0.5" cy="0.5" r="0.52">
      <stop offset="0%" stop-color="${accent}" stop-opacity="0.3" />
      <stop offset="100%" stop-color="${bgBottom}" stop-opacity="0" />
    </radialGradient>
  </defs>
  <rect width="400" height="600" fill="url(#bg-${escapeXML(spec.id)})" />
  <rect width="400" height="600" fill="url(#glow-${escapeXML(spec.id)})" />
  ${renderMotif(spec)}
  ${styleChrome}
  <rect x="0" y="534" width="400" height="66" fill="#09090b" fill-opacity="0.62" />
  <line x1="${spec.style === 'manga' ? 18 : 0}" y1="534" x2="400" y2="534" stroke="${accent}" stroke-opacity="0.5" stroke-width="2" />
  <text x="${spec.style === 'manga' ? 38 : 30}" y="573" fill="#e4e4e7" font-family="ui-sans-serif, system-ui, sans-serif" font-size="14" font-weight="700" letter-spacing="0.4">${escapeXML(spec.title)}</text>
</svg>`;
}
