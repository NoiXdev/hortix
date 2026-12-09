import { afterEach, expect, test, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { json, mockApi, signedIn } from './test/api.ts';
import { renderApp } from './test/render.tsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

test('renders the shell in German when asked', async () => {
  mockApi({ ...signedIn('admin'), 'GET /api/v1/targets': () => json({ targets: [] }) });
  renderApp('/targets', { lang: 'de' });
  expect(await screen.findByRole('heading', { name: 'Ziele' })).toBeInTheDocument();
  expect(await screen.findByText('Noch keine Ziele.')).toBeInTheDocument();
  expect(document.documentElement.lang).toBe('de');
});
