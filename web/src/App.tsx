import { useEffect, useState } from 'react';

interface HealthResponse {
  status: string;
  database: string;
  version: string;
}

export function App() {
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let active = true;

    fetch('/api/v1/health')
      .then((res) => {
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        return res.json() as Promise<HealthResponse>;
      })
      .then((data) => {
        if (active) {
          setHealth(data);
        }
      })
      .catch((err: unknown) => {
        if (active) {
          setError(err instanceof Error ? err.message : 'Unable to reach API');
        }
      });

    return () => {
      active = false;
    };
  }, []);

  return (
    <main className="flex min-h-screen flex-col items-center justify-center p-6">
      <div className="w-full max-w-md rounded-2xl border border-zinc-800 bg-zinc-900/80 p-8 shadow-xl">
        <div className="mb-6 flex items-center justify-between">
          <h1 className="text-2xl font-bold tracking-tight text-white">Guttarr</h1>
          <span className="rounded-full bg-amber-500/15 px-3 py-1 text-xs font-medium text-amber-400">
            Phase 0
          </span>
        </div>

        <p className="mb-6 text-sm text-zinc-400">
          Modern *Arr manager for Franco-Belgian BDs, Comics, and Mangas.
        </p>

        <div className="rounded-xl border border-zinc-800 bg-zinc-950/60 p-4 text-sm">
          {error ? (
            <p className="text-red-400" role="alert">
              API unreachable: {error}
            </p>
          ) : health ? (
            <dl className="space-y-2">
              <div className="flex justify-between">
                <dt className="text-zinc-400">API Status</dt>
                <dd className="font-medium text-emerald-400">{health.status}</dd>
              </div>
              <div className="flex justify-between">
                <dt className="text-zinc-400">Database</dt>
                <dd className="font-medium text-emerald-400">{health.database}</dd>
              </div>
              <div className="flex justify-between">
                <dt className="text-zinc-400">Version</dt>
                <dd className="font-mono text-zinc-200">{health.version}</dd>
              </div>
            </dl>
          ) : (
            <p className="text-zinc-500">Checking backend status…</p>
          )}
        </div>
      </div>
    </main>
  );
}
