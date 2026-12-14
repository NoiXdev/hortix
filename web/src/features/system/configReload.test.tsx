import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';

function routes(role: 'admin' | 'viewer', reload: () => Response) {
  return {
    ...signedIn(role),
    'GET /api/v1/agents': () => json({ agents: [] }),
    'GET /api/v1/jobs': () => json({ jobs: [] }),
    'GET /api/v1/targets': () => json({ targets: [] }),
    'POST /api/v1/config/reload': reload,
  };
}

async function reload() {
  await userEvent.click(await screen.findByRole('button', { name: 'alice' }));
  await userEvent.click(screen.getByRole('menuitem', { name: 'Reload config' }));
}

describe('the config reload', () => {
  it('lists the warnings of a reload in a dialog', async () => {
    const fetchMock = mockApi(routes('admin', () => json({ warnings: ['policy nightly: target old is unknown', 'credential pg: unused'] })));
    renderApp('/');
    await reload();
    const dialog = await screen.findByRole('dialog', { name: 'Config reloaded with warnings' });
    const items = within(dialog).getAllByRole('listitem').map((li) => li.textContent);
    expect(items).toEqual(['policy nightly: target old is unknown', 'credential pg: unused']);
    expect(within(dialog).getByRole('list').closest('[data-slot="callout"]')).toHaveAttribute('data-tone', 'warning');
    expect(requestsTo(fetchMock, 'POST /api/v1/config/reload')).toHaveLength(1);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('shows the error lines of a refused reload', async () => {
    mockApi(
      routes('admin', () =>
        problem(422, 'config reload failed', { errors: [{ message: 'policies[0].schedule: invalid cron' }, { message: 'targets[1].s3.bucket: required' }] }),
      ),
    );
    renderApp('/');
    await reload();
    const dialog = await screen.findByRole('dialog', { name: 'Config reload failed' });
    const items = within(dialog).getAllByRole('listitem').map((li) => li.textContent);
    expect(items).toEqual(['policies[0].schedule: invalid cron', 'targets[1].s3.bucket: required']);
    expect(within(dialog).getByRole('list').closest('[data-slot="callout"]')).toHaveAttribute('data-tone', 'danger');
    expect(within(dialog).getByText(/keeps its current config/)).toBeInTheDocument();
  });

  it('confirms a clean reload in a toast', async () => {
    mockApi(routes('admin', () => json({ warnings: [] })));
    renderApp('/');
    await reload();
    expect(await screen.findByText('Config reloaded.')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('is not offered to a viewer', async () => {
    mockApi(routes('viewer', () => json({ warnings: [] })));
    renderApp('/');
    await userEvent.click(await screen.findByRole('button', { name: 'victor' }));
    expect(screen.getByRole('menuitem', { name: 'Log out' })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Reload config' })).not.toBeInTheDocument();
  });
});
