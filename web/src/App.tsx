import { useQuery } from '@tanstack/react-query';
import type { components } from './api/schema';
import mark from './brand/hortix-mark.svg';

type Status = components['schemas']['StatusOutputBody'];

async function fetchStatus(): Promise<Status> {
  const res = await fetch('/api/v1/status');
  if (!res.ok) throw new Error(`GET /api/v1/status: ${res.status}`);
  return (await res.json()) as Status;
}

// Placeholder page until the app shell lands: the mark and the hub version.
export function App() {
  const status = useQuery({ queryKey: ['status'], queryFn: fetchStatus });
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-6">
      <img src={mark} alt="Hortix" className="h-24 w-24" />
      <p className="font-mono text-sm text-muted">{status.data ? `v${status.data.version}` : '…'}</p>
    </main>
  );
}
