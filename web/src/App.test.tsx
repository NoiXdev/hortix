import { afterEach, expect, test, vi } from 'vitest';
import { screen } from '@testing-library/react';
import { mockApi, signedIn } from './test/api.ts';
import { renderApp } from './test/render.tsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

test('renders the shell in German when asked', async () => {
  mockApi(signedIn('admin'));
  renderApp('/agents', { lang: 'de' });
  expect(await screen.findByRole('heading', { name: 'Agenten' })).toBeInTheDocument();
  expect(screen.getByText('Diese Seite ist noch nicht fertig.')).toBeInTheDocument();
  expect(document.documentElement.lang).toBe('de');
});
