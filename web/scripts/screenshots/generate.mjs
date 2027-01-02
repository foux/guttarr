#!/usr/bin/env node
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';
import {
  DEMO_AUTH_STATUS,
  DEMO_BULK_STATUS,
  DEMO_CALENDAR_ITEMS,
  DEMO_DOWNLOAD_CLIENTS,
  DEMO_EMULE_CONFIG,
  DEMO_GETCOMICS_CONFIG,
  DEMO_INDEXERS,
  DEMO_JOBS,
  DEMO_NOW_ISO,
  DEMO_PATH_MAPPINGS,
  DEMO_PROVIDERS,
  DEMO_PROWLARR_CONFIG,
  DEMO_QUEUE_ITEMS,
  DEMO_QUEUE_WATCHER,
  DEMO_RELEASES,
  DEMO_RENAME_PREVIEW,
  DEMO_ROOT_FOLDERS,
  DEMO_SEARCH_QUERIES,
  DEMO_SERIES,
  DEMO_SERIES_DETAIL,
  DEMO_WANTED,
  getDemoCoverSVG,
} from './fixtures.ts';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const WEB_DIR = path.resolve(__dirname, '../..');
const REPO_ROOT = path.resolve(WEB_DIR, '..');
const OUTPUT_DIR = path.join(REPO_ROOT, 'docs', 'screenshots');
const VIEWPORT = { width: 1440, height: 900 };
const SKIP_BUILD = process.argv.includes('--skip-build');

function findFreePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.unref();
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      const port = typeof addr === 'object' && addr ? addr.port : 4173;
      server.close(() => resolve(port));
    });
  });
}

async function waitForServer(url, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url);
      if (res.ok) return;
    } catch {
      // Server not ready yet.
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for preview server at ${url}`);
}

function jsonResponse(body, status = 200) {
  return {
    status,
    contentType: 'application/json; charset=utf-8',
    body: JSON.stringify(body),
  };
}

async function installMockRoutes(page) {
  // Stub EventSource before any page script executes so SSE streams never log network errors.
  await page.addInitScript(() => {
    class MockEventSource {
      static CONNECTING = 0;
      static OPEN = 1;
      static CLOSED = 2;
      readyState = 1;
      url = '';
      onopen = null;
      onmessage = null;
      onerror = null;
      constructor(url) {
        this.url = String(url);
        setTimeout(() => {
          if (typeof this.onopen === 'function') {
            this.onopen(new Event('open'));
          }
        }, 10);
      }
      addEventListener() {}
      removeEventListener() {}
      close() {
        this.readyState = 2;
      }
    }
    // @ts-ignore - browser global mock for deterministic screenshots
    window.EventSource = MockEventSource;
  });

  await page.route('**/demo-covers/*.svg', async (route) => {
    const pathname = new URL(route.request().url()).pathname;
    const id = path.basename(pathname, '.svg');
    const svg = getDemoCoverSVG(id);
    if (!svg) {
      await route.fulfill({ status: 404, body: 'Not found' });
      return;
    }
    await route.fulfill({
      status: 200,
      contentType: 'image/svg+xml; charset=utf-8',
      body: svg,
    });
  });

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const p = url.pathname;
    const method = req.method();

    if (p === '/api/v1/auth/status') {
      return route.fulfill(jsonResponse(DEMO_AUTH_STATUS));
    }
    if (p === '/api/v1/root-folders') {
      return route.fulfill(jsonResponse({ root_folders: DEMO_ROOT_FOLDERS }));
    }
    if (p === '/api/v1/series') {
      return route.fulfill(jsonResponse({ series: DEMO_SERIES }));
    }
    if (p === `/api/v1/series/${DEMO_SERIES_DETAIL.id}`) {
      return route.fulfill(jsonResponse(DEMO_SERIES_DETAIL));
    }
    if (p === `/api/v1/series/${DEMO_SERIES_DETAIL.id}/rename-preview`) {
      return route.fulfill(jsonResponse({ items: DEMO_RENAME_PREVIEW }));
    }
    if (p === '/api/v1/bulk/library-status') {
      return route.fulfill(jsonResponse(DEMO_BULK_STATUS));
    }
    if (p === '/api/v1/wanted') {
      return route.fulfill(jsonResponse(DEMO_WANTED));
    }
    if (p === '/api/v1/releases/search') {
      return route.fulfill(
        jsonResponse({ releases: DEMO_RELEASES, queries: DEMO_SEARCH_QUERIES }),
      );
    }
    if (p === '/api/v1/calendar') {
      return route.fulfill(jsonResponse({ items: DEMO_CALENDAR_ITEMS }));
    }
    if (p === '/api/v1/queue') {
      return route.fulfill(
        jsonResponse({ items: DEMO_QUEUE_ITEMS, watcher: DEMO_QUEUE_WATCHER }),
      );
    }
    if (p === '/api/v1/jobs') {
      return route.fulfill(jsonResponse({ jobs: DEMO_JOBS }));
    }
    if (p === '/api/v1/providers') {
      return route.fulfill(jsonResponse({ providers: DEMO_PROVIDERS }));
    }
    if (p === '/api/v1/settings/prowlarr') {
      return route.fulfill(jsonResponse(DEMO_PROWLARR_CONFIG));
    }
    if (p === '/api/v1/settings/getcomics') {
      return route.fulfill(jsonResponse(DEMO_GETCOMICS_CONFIG));
    }
    if (p === '/api/v1/settings/emule') {
      return route.fulfill(jsonResponse(DEMO_EMULE_CONFIG));
    }
    if (p === '/api/v1/indexers') {
      return route.fulfill(jsonResponse({ indexers: DEMO_INDEXERS }));
    }
    if (p === '/api/v1/download-clients') {
      return route.fulfill(jsonResponse({ clients: DEMO_DOWNLOAD_CLIENTS }));
    }
    if (p === '/api/v1/automation/mappings') {
      return route.fulfill(jsonResponse({ items: DEMO_PATH_MAPPINGS }));
    }
    if (method === 'POST' && p.startsWith('/api/v1/providers/') && p.endsWith('/test')) {
      const id = p.split('/')[4];
      const latencies = { bedetheque: 84, comicvine: 142, metron: 118, mangadex: 67 };
      return route.fulfill(
        jsonResponse({
          ok: true,
          latency_ms: latencies[id] ?? 95,
          message: 'Connection OK',
        }),
      );
    }

    // Fallback for any other background GET so views never crash.
    return route.fulfill(jsonResponse({ items: [] }));
  });
}

async function waitForImages(page) {
  await page.evaluate(async () => {
    const imgs = Array.from(document.images);
    await Promise.all(
      imgs.map(
        (img) =>
          img.complete ||
          new Promise((resolve) => {
            img.addEventListener('load', resolve, { once: true });
            img.addEventListener('error', resolve, { once: true });
          }),
      ),
    );
  });
  await page.waitForTimeout(200);
}

async function main() {
  if (!SKIP_BUILD) {
    const gitkeepPath = path.join(WEB_DIR, 'dist', '.gitkeep');
    const hadGitkeep = fs.existsSync(gitkeepPath);
    console.log('Building frontend bundle (web/dist)...');
    const build = spawnSync('pnpm', ['build'], {
      cwd: WEB_DIR,
      stdio: 'inherit',
    });
    if (build.status !== 0) {
      process.exit(build.status ?? 1);
    }
    if (hadGitkeep && !fs.existsSync(gitkeepPath)) {
      fs.writeFileSync(gitkeepPath, '');
    }
  }

  fs.mkdirSync(OUTPUT_DIR, { recursive: true });

  const port = await findFreePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  console.log(`Starting Vite preview server on ${baseUrl}...`);
  const viteBin = path.join(WEB_DIR, 'node_modules', '.bin', 'vite');
  const preview = spawn(
    fs.existsSync(viteBin) ? viteBin : 'pnpm',
    fs.existsSync(viteBin)
      ? ['preview', '--host', '127.0.0.1', '--port', String(port), '--strictPort']
      : ['exec', 'vite', 'preview', '--host', '127.0.0.1', '--port', String(port), '--strictPort'],
    {
      cwd: WEB_DIR,
      stdio: ['ignore', 'pipe', 'pipe'],
    },
  );
  let previewStderr = '';
  preview.stderr?.on('data', (chunk) => {
    previewStderr += String(chunk);
  });

  let browser;
  const pageErrors = [];

  try {
    try {
      await waitForServer(baseUrl);
    } catch (err) {
      if (previewStderr.trim()) {
        throw new Error(`${err instanceof Error ? err.message : String(err)}\n${previewStderr.trim()}`);
      }
      throw err;
    }

    browser = await chromium.launch({ headless: true });
    const context = await browser.newContext({
      viewport: VIEWPORT,
      deviceScaleFactor: 1,
      colorScheme: 'dark',
      locale: 'en-US',
      timezoneId: 'UTC',
    });
    const page = await context.newPage();
    page.on('pageerror', (err) => pageErrors.push(err.message));

    await page.clock.setFixedTime(new Date(DEMO_NOW_ISO));
    await installMockRoutes(page);

    const capture = async (filename, opts = {}) => {
      const target = path.join(OUTPUT_DIR, filename);
      await waitForImages(page);
      await page.screenshot({ path: target, animations: 'disabled', ...opts });
      const sizeKb = (fs.statSync(target).size / 1024).toFixed(0);
      console.log(`  ✓ ${path.relative(REPO_ROOT, target)} (${sizeKb} KB)`);
    };

    // 1. Library (Grid View)
    await page.goto(`${baseUrl}/series`, { waitUntil: 'networkidle' });
    await page.getByText('Chronicles of Aethelgard').waitFor({ state: 'visible' });
    await capture('library.png');

    // 2. Series Detail (BD with Volumes, Specials & Omnibuses)
    await page.goto(`${baseUrl}/series/${DEMO_SERIES_DETAIL.id}`, { waitUntil: 'networkidle' });
    await page.getByText('The Cloud Citadel').waitFor({ state: 'visible' });
    await capture('series-detail.png', { fullPage: true });

    // 3. Interactive Release Search Modal (on Wanted Vol. 4)
    const issueRow = page.locator('tr', { hasText: 'The Mist Clockwork' });
    await issueRow.getByRole('button', { name: /search/i }).click();
    await page.getByText('Digital-2560px').waitFor({ state: 'visible' });
    await capture('release-search.png');

    // 4. Release Calendar (April 2026)
    await page.goto(`${baseUrl}/calendar`, { waitUntil: 'networkidle' });
    await page.getByText('April 2026').waitFor({ state: 'visible' });
    await capture('calendar.png');

    // 5. Activity & Queue (Live Importing + Downloading + Pending + Partial + Jobs)
    await page.goto(`${baseUrl}/activity`, { waitUntil: 'networkidle' });
    await page.getByText('Importing…', { exact: true }).waitFor({ state: 'visible' });
    await capture('activity-queue.png');

    // 6. Settings — Metadata Providers (Bedetheque, Comic Vine, Metron, MangaDex)
    await page.goto(`${baseUrl}/settings/metadata`, { waitUntil: 'networkidle' });
    await page.getByRole('heading', { name: 'MangaDex' }).waitFor({ state: 'visible' });
    // Trigger two provider connection tests so success badges are visible.
    const testButtons = page.getByRole('button', { name: /^Test$/i });
    await testButtons.nth(0).click();
    await testButtons.nth(3).click();
    await page.getByText('Connection OK (84ms)').waitFor({ state: 'visible' });
    await capture('providers.png', { fullPage: true });

    // 7. Settings — Downloads (Prowlarr, GetComics, eMule, Indexers & Download Clients)
    await page.goto(`${baseUrl}/settings/downloads`, { waitUntil: 'networkidle' });
    await page.getByText('PanelTracker', { exact: true }).waitFor({ state: 'visible' });
    await page.getByRole('heading', { name: 'qBittorrent' }).waitFor({ state: 'visible' });
    await capture('settings-downloads.png', { fullPage: true });

    if (pageErrors.length > 0) {
      throw new Error(`Page errors encountered during capture:\n${pageErrors.join('\n')}`);
    }
    console.log('All 7 screenshots generated cleanly.');
  } finally {
    if (browser) await browser.close();
    preview.kill('SIGTERM');
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
