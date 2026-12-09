import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, expect, test, vi } from 'vitest';
import { App } from './App.tsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

test('shows the mark and the hub version', async () => {
  const fetchMock = vi.fn(async () =>
    Response.json({ version: '1.2.3', agents_online: 0, agents_total: 0 }),
  );
  vi.stubGlobal('fetch', fetchMock);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

  render(
    <QueryClientProvider client={client}>
      <App />
    </QueryClientProvider>,
  );

  expect(await screen.findByText('v1.2.3')).toBeInTheDocument();
  expect(screen.getByRole('img', { name: 'Hortix' })).toBeInTheDocument();
  expect(fetchMock).toHaveBeenCalledWith('/api/v1/status');
});
