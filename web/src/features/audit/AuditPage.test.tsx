import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, requestsTo, signedIn } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';

function entry(id: number, action: string, detail: unknown = null) {
  return { id, at: '2026-12-09T10:00:00Z', actor: 'alice', action, object: `obj-${id}`, detail };
}

describe('AuditPage', () => {
  it('lists entries newest first and loads more along the cursor', async () => {
    const fetchMock = mockApi({
      ...signedIn('admin'),
      'GET /api/v1/audit': (req) =>
        new URL(req.url).searchParams.get('cursor') === 'c1'
          ? json({ entries: [entry(1, 'user.create')], next_cursor: '' })
          : json({ entries: [entry(3, 'token.create', { max_uses: 1, ttl: '24h0m0s' }), entry(2, 'config.reload')], next_cursor: 'c1' }),
    });
    renderApp('/audit');
    const table = await screen.findByRole('table', { name: 'Audit' });
    const first = (await within(table).findByText('token.create')).closest('tr') as HTMLElement;
    expect(within(first).getByText('token.create')).toHaveClass('font-mono');
    expect(within(first).getByText('alice')).toHaveClass('font-mono');
    expect(within(first).getByText('obj-3')).toHaveClass('font-mono');
    expect(first.querySelector('time')).toHaveAttribute('datetime', expect.stringMatching(/^2026-12-09T/));
    // The detail is collapsed JSON.
    const detail = within(first).getByText(/"max_uses": 1/);
    expect(detail.closest('details')).not.toHaveAttribute('open');
    expect(within(table).queryByText('user.create')).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await within(table).findByText('user.create')).toBeInTheDocument();
    expect(within(table).getByText('token.create')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument());
    const urls = requestsTo(fetchMock, 'GET /api/v1/audit').map((r) => new URL(r.url).searchParams.get('cursor'));
    expect(urls).toEqual([null, 'c1']);
  });

  it('shows an entry that two pages both carry once', async () => {
    mockApi({
      ...signedIn('admin'),
      'GET /api/v1/audit': (req) =>
        new URL(req.url).searchParams.get('cursor') === 'c1'
          ? json({ entries: [entry(2, 'config.reload'), entry(1, 'user.create')], next_cursor: '' })
          : json({ entries: [entry(3, 'token.create'), entry(2, 'config.reload')], next_cursor: 'c1' }),
    });
    renderApp('/audit');
    const table = await screen.findByRole('table', { name: 'Audit' });
    await within(table).findByText('token.create');
    await userEvent.click(screen.getByRole('button', { name: 'Load more' }));
    await within(table).findByText('user.create');
    const objects = within(table)
      .getAllByText(/^obj-\d$/)
      .map((el) => el.textContent);
    expect(objects).toEqual(['obj-3', 'obj-2', 'obj-1']);
  });

  it('says when the log is empty', async () => {
    mockApi({ ...signedIn('admin'), 'GET /api/v1/audit': () => json({ entries: [], next_cursor: '' }) });
    renderApp('/audit');
    expect(await screen.findByText('No entries yet.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });
});
