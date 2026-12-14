import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, signedIn } from './test/api.ts';
import { renderApp, renderAppWith } from './test/render.tsx';
import { api } from './api/client.ts';
import { startAppearance } from './lib/appearance.ts';

const root = document.documentElement;

beforeEach(() => {
  // The appearance lives on <html>; start every test from a bare root.
  root.className = '';
  delete root.dataset.brixTheme;
});

afterEach(() => {
  vi.unstubAllGlobals();
});

/** The routes the pages of these tests load, empty. */
const pages = {
  'GET /api/v1/agents': () => json({ agents: [] }),
  'GET /api/v1/jobs': () => json({ jobs: [] }),
  'GET /api/v1/targets': () => json({ targets: [] }),
};

const ALL = ['Overview', 'Agents', 'Targets', 'Policies', 'Credentials', 'Notifications', 'Users', 'Audit', 'Encryption key', 'Account'];
const ADMIN_ONLY = ['Users', 'Audit', 'Encryption key'];

function navLabels(): string[] {
  const nav = screen.getByRole('navigation', { name: 'Main' });
  return within(nav)
    .getAllByRole('link')
    .map((a) => a.textContent ?? '');
}

describe('the app shell', () => {
  it('shows an admin every page, in order', async () => {
    mockApi(signedIn('admin'));
    renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    expect(navLabels()).toEqual(ALL);
  });

  it('hides the admin-only pages from a viewer', async () => {
    mockApi(signedIn('viewer'));
    renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    expect(navLabels()).toEqual(ALL.filter((l) => !ADMIN_ONLY.includes(l)));
  });

  it('marks the current page in the navigation', async () => {
    mockApi({ ...signedIn('admin'), ...pages });
    renderApp('/agents');
    await screen.findByRole('heading', { name: 'Agents' });
    const nav = screen.getByRole('navigation', { name: 'Main' });
    const agents = within(nav).getByRole('link', { name: 'Agents' });
    expect(agents).toHaveAttribute('aria-current', 'page');
    expect(agents).toHaveAttribute('data-slot', 'nav-item');
    expect(within(nav).getByRole('link', { name: 'Overview' })).not.toHaveAttribute('aria-current');
  });

  it('navigates client-side without a full page load', async () => {
    mockApi({ ...signedIn('admin'), ...pages });
    const { router } = renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    // A click whose default is not prevented would make the browser load the page.
    const followed: boolean[] = [];
    const onClick = (e: MouseEvent) => followed.push(!e.defaultPrevented);
    window.addEventListener('click', onClick);
    try {
      const nav = screen.getByRole('navigation', { name: 'Main' });
      await userEvent.click(within(nav).getByRole('link', { name: 'Targets' }));
      await waitFor(() => expect(router.state.location.pathname).toBe('/targets'));
      expect(followed).toEqual([false]);
      expect(within(nav).getByRole('link', { name: 'Targets' })).toHaveAttribute('aria-current', 'page');
    } finally {
      window.removeEventListener('click', onClick);
    }
  });

  it('hides the admin section for a viewer', async () => {
    mockApi(signedIn('viewer'));
    renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    const nav = screen.getByRole('navigation', { name: 'Main' });
    for (const name of ADMIN_ONLY) expect(within(nav).queryByRole('link', { name })).not.toBeInTheDocument();
  });

  it.each([
    ['admin', ['Backups', 'Administration', 'Personal']],
    ['viewer', ['Backups', 'Personal']],
  ] as const)('sets the navigation groups apart under headings for an %s', async (role, headings) => {
    mockApi(signedIn(role));
    renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    const nav = screen.getByRole('navigation', { name: 'Main' });
    const sections = Array.from(nav.querySelectorAll('[data-slot="nav-section"]'));
    expect(sections.map((s) => s.querySelector('[data-slot="nav-section-title"]')?.textContent)).toEqual(headings);
    const administration = sections.find((s) => s.textContent?.startsWith('Administration'));
    if (role === 'admin') expect(within(administration as HTMLElement).getAllByRole('link').map((a) => a.textContent)).toEqual(ADMIN_ONLY);
  });

  it('heads the navigation groups in German', async () => {
    mockApi(signedIn('admin'));
    renderApp('/', { lang: 'de' });
    await screen.findByRole('heading', { name: 'Übersicht' });
    const nav = screen.getByRole('navigation', { name: 'Hauptnavigation' });
    const titles = Array.from(nav.querySelectorAll('[data-slot="nav-section-title"]')).map((s) => s.textContent);
    expect(titles).toEqual(['Backups', 'Verwaltung', 'Persönlich']);
  });

  it('shows the user, the role and the hub version', async () => {
    mockApi(signedIn('viewer', 'victor'));
    renderApp('/');
    expect(await screen.findByText('v1.2.3')).toBeInTheDocument();
    const toggle = screen.getByRole('button', { name: 'victor' });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    expect(within(screen.getByRole('menu')).getByText('Viewer')).toBeInTheDocument();
  });

  it('opens the account page from the user menu', async () => {
    mockApi(signedIn('admin'));
    const { router } = renderApp('/');
    await userEvent.click(await screen.findByRole('button', { name: 'alice' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Account' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/account'));
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
  });

  it('logs out and returns to the login page', async () => {
    const fetchMock = mockApi({ ...signedIn('admin'), 'DELETE /api/v1/session': () => new Response(null, { status: 204 }) });
    const { router } = renderApp('/targets');
    await userEvent.click(await screen.findByRole('button', { name: 'alice' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Log out' }));
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(fetchMock.mock.calls.some(([r]) => r instanceof Request && r.method === 'DELETE')).toBe(true);
  });

  it('starts in dark mode with nothing stored', async () => {
    startAppearance();
    mockApi(signedIn('admin'));
    renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    await userEvent.click(screen.getByRole('button', { name: 'Appearance' }));
    expect(screen.getByRole('radio', { name: 'Dark' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('radio', { name: 'Light' })).toHaveAttribute('aria-checked', 'false');
  });

  it('switches to light mode from the user menu and remembers it', async () => {
    startAppearance();
    mockApi(signedIn('admin'));
    renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    expect(root).toHaveClass('dark');
    await userEvent.click(screen.getByRole('button', { name: 'Appearance' }));
    await userEvent.click(screen.getByRole('radio', { name: 'Light' }));
    expect(root).not.toHaveClass('dark');
    expect(localStorage.getItem('hortix.mode')).toBe('light');
  });

  it('switches the language and remembers it', async () => {
    mockApi(signedIn('admin'));
    renderApp('/');
    await screen.findByRole('heading', { name: 'Overview' });
    await userEvent.click(screen.getByRole('combobox', { name: 'Language' }));
    await userEvent.click(screen.getByRole('option', { name: 'Deutsch' }));
    expect(await screen.findByRole('heading', { name: 'Übersicht' })).toBeInTheDocument();
    expect(localStorage.getItem('hortix.lang')).toBe('de');
  });
});

describe('a failing page', () => {
  it('shows its error inside the shell and keeps the session listener', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    mockApi({ ...signedIn('admin'), 'GET /api/v1/agents': () => problem(401, 'unauthorized') });
    const { router } = renderAppWith('/targets', (r) => {
      r.routesByPath['/targets'].update({
        component: () => {
          throw new Error('boom');
        },
      });
    });
    expect(await screen.findByText('This page could not be loaded.')).toBeInTheDocument();
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeInTheDocument();

    await api.GET('/api/v1/agents').catch(() => undefined);
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toEqual({ next: '/targets' });
  });
});

describe('the route guard', () => {
  it.each(['/users', '/audit', '/encryption'])('sends a viewer from %s to the overview', async (path) => {
    mockApi(signedIn('viewer'));
    const { router } = renderApp(path);
    await screen.findByRole('heading', { name: 'Overview' });
    expect(router.state.location.pathname).toBe('/');
  });

  it('lets an admin open an admin-only page', async () => {
    mockApi(signedIn('admin'));
    const { router } = renderApp('/encryption');
    await screen.findByRole('heading', { name: 'Encryption key' });
    expect(router.state.location.pathname).toBe('/encryption');
  });

  it.each(['/', '/agents', '/targets', '/policies', '/credentials', '/account'])('opens %s for a viewer', async (path) => {
    mockApi(signedIn('viewer'));
    const { router } = renderApp(path);
    await waitFor(() => expect(router.state.status).toBe('idle'));
    expect(router.state.location.pathname).toBe(path);
  });

  it('sends a visitor without a session to the login page, keeping the page', async () => {
    mockApi({
      'GET /api/v1/setup/status': () => json({ needed: false }),
      'GET /api/v1/session': () => problem(401, 'unauthorized'),
    });
    const { router } = renderApp('/policies');
    expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/login');
    expect(router.state.location.search).toEqual({ next: '/policies' });
  });

  it('sends every page to setup while no admin exists', async () => {
    mockApi({ 'GET /api/v1/setup/status': () => json({ needed: true }) });
    const { router } = renderApp('/agents');
    expect(await screen.findByRole('button', { name: 'Create admin' })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/setup');
  });

  it('sends login to setup while no admin exists', async () => {
    mockApi({ 'GET /api/v1/setup/status': () => json({ needed: true }) });
    const { router } = renderApp('/login');
    await screen.findByRole('button', { name: 'Create admin' });
    expect(router.state.location.pathname).toBe('/setup');
  });

  it('answers an unknown path with a page of its own', async () => {
    mockApi(signedIn('admin'));
    renderApp('/no-such-page');
    expect(await screen.findByText('This page does not exist.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to the overview' })).toHaveAttribute('href', '/');
  });

  it('sends setup to login once an admin exists', async () => {
    mockApi({ 'GET /api/v1/setup/status': () => json({ needed: false }) });
    const { router } = renderApp('/setup');
    await screen.findByRole('button', { name: 'Sign in' });
    expect(router.state.location.pathname).toBe('/login');
  });
});
