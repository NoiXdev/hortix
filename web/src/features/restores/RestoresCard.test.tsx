import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { agent, job, restoreView, RESTORE_ID } from '../../test/fixtures.ts';
import { json, mockApi, requestsTo, signedIn } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';

const AGENT = '11111111-1111-4111-8111-111111111111';

describe('RestoresCard', () => {
  it('lists the restores of the job with host, state, author and a link', async () => {
    const fetchMock = mockApi({
      ...signedIn('viewer'),
      [`GET /api/v1/jobs/${AGENT}/db`]: () => json(job()),
      'GET /api/v1/policies': () => json({ policies: [] }),
      'GET /api/v1/targets': () => json({ targets: [] }),
      'GET /api/v1/runs': () => json({ runs: [], next_cursor: '' }),
      'GET /api/v1/agents': () => json({ agents: [agent()] }),
      [`GET /api/v1/jobs/${AGENT}/db/archives`]: () => json({ archives: [], hub_key_kept: true, target_errors: [] }),
      'GET /api/v1/restores': () => json({ restores: [restoreView({ state: 'failed' }), restoreView({ id: '44444444-4444-4444-8444-444444444444', state: 'finished', created_by: 'bob' })] }),
    });
    renderApp(`/jobs/${AGENT}/db`);
    const table = await screen.findByRole('table', { name: 'Restores' });
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows).toHaveLength(2);
    expect(within(rows[0]).getByText('web-1')).toBeInTheDocument();
    expect(within(rows[0]).getByText('Failed')).toBeInTheDocument();
    expect(within(rows[0]).getByText('alice')).toBeInTheDocument();
    expect(within(rows[1]).getByText('Finished')).toBeInTheDocument();
    expect(within(rows[0]).getByRole('link')).toHaveAttribute('href', `/restores/${RESTORE_ID}`);
    const q = new URL(requestsTo(fetchMock, 'GET /api/v1/restores')[0].url).searchParams;
    expect(q.get('agent')).toBe(AGENT);
    expect(q.get('job')).toBe('db');
  });
});
