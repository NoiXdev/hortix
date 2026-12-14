import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, problem, requestsTo, signedIn } from '../../test/api.ts';
import { channel, policy, target } from '../../test/fixtures.ts';
import { renderApp } from '../../test/render.tsx';

function routes(overrides = {}) {
  return {
    ...signedIn('admin'),
    'GET /api/v1/targets': () => json({ targets: [target(), target({ id: 't2', name: 'cold' })] }),
    'GET /api/v1/policies': () => json({ policies: [policy({ default: true })] }),
    'GET /api/v1/agents': () => json({ agents: [] }),
    'GET /api/v1/notifications': () => json({ channels: [channel(), channel({ id: 'c2', name: 'pager' })] }),
    ...overrides,
  };
}

async function openEdit() {
  const row = (await screen.findByRole('cell', { name: /nightly/ })).closest('tr') as HTMLElement;
  await userEvent.click(within(row).getByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: /Edit policy/ });
}

describe('PolicyForm', () => {
  it('round-trips a retention of zero', async () => {
    const fetchMock = mockApi(routes({ 'PUT /api/v1/policies/p1': () => new Response(null, { status: 204 }) }));
    renderApp('/policies');
    const dialog = await openEdit();
    expect(within(dialog).getByLabelText('Keep last')).toHaveValue(0);
    expect(within(dialog).getByLabelText('Keep daily')).toHaveValue(7);
    expect(within(dialog).getByRole('checkbox', { name: 'offsite' })).toBeChecked();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/policies/p1')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/policies/p1')[0].clone().json()).toEqual({
      name: 'nightly',
      schedule: '0 3 * * *',
      target_ids: ['t1'],
      retention: { keep_last: 0, keep_daily: 7, keep_weekly: 4, keep_monthly: 0 },
    });
  });

  it('can set a retention rule to zero', async () => {
    const fetchMock = mockApi(routes({ 'PUT /api/v1/policies/p1': () => new Response(null, { status: 204 }) }));
    renderApp('/policies');
    const dialog = await openEdit();
    const daily = within(dialog).getByLabelText('Keep daily');
    await userEvent.clear(daily);
    await userEvent.type(daily, '0');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/policies/p1')).toHaveLength(1));
    const body = await requestsTo(fetchMock, 'PUT /api/v1/policies/p1')[0].clone().json();
    expect(body.retention.keep_daily).toBe(0);
  });

  it('requires at least one target and a whole, non-negative retention', async () => {
    const fetchMock = mockApi(routes({ 'POST /api/v1/policies': () => json({ id: 'p2' }, 201) }));
    renderApp('/policies');
    await userEvent.click(await screen.findByRole('button', { name: 'New policy' }));
    const dialog = await screen.findByRole('dialog', { name: 'New policy' });
    await userEvent.type(within(dialog).getByLabelText('Name'), 'weekly');
    await userEvent.type(within(dialog).getByLabelText('Schedule'), '0 4 * * 0');
    await userEvent.type(within(dialog).getByLabelText('Keep last'), '-1');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('Select at least one target.')).toBeInTheDocument();
    expect(within(dialog).getByText('Enter a whole number, 0 or more.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'POST /api/v1/policies')).toHaveLength(0);
  });

  it('sends the targets in the order they were selected', async () => {
    const fetchMock = mockApi(routes({ 'POST /api/v1/policies': () => json({ id: 'p2' }, 201) }));
    renderApp('/policies');
    await userEvent.click(await screen.findByRole('button', { name: 'New policy' }));
    const dialog = await screen.findByRole('dialog', { name: 'New policy' });
    await userEvent.type(within(dialog).getByLabelText('Name'), 'weekly');
    await userEvent.type(within(dialog).getByLabelText('Schedule'), '0 4 * * 0');
    await userEvent.click(within(dialog).getByRole('checkbox', { name: 'cold' }));
    await userEvent.click(within(dialog).getByRole('checkbox', { name: 'offsite' }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/policies')).toHaveLength(1));
    const body = await requestsTo(fetchMock, 'POST /api/v1/policies')[0].clone().json();
    expect(body.target_ids).toEqual(['t2', 't1']);
    expect(body.retention).toEqual({ keep_last: 0, keep_daily: 0, keep_weekly: 0, keep_monthly: 0 });
  });

  it('shows the API message at the schedule field and keeps the input', async () => {
    mockApi(routes({ 'PUT /api/v1/policies/p1': () => problem(422, 'schedule: invalid cron schedule: expected exactly 5 fields, found 1: [x]') }));
    renderApp('/policies');
    const dialog = await openEdit();
    const schedule = within(dialog).getByLabelText('Schedule');
    await userEvent.clear(schedule);
    await userEvent.type(schedule, 'x');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    const message = await within(dialog).findByText('invalid cron schedule: expected exactly 5 fields, found 1: [x]');
    expect(message).toHaveAttribute('role', 'alert');
    expect(schedule).toHaveAccessibleDescription(expect.stringContaining('invalid cron schedule: expected exactly 5 fields, found 1: [x]'));
    expect(within(dialog).getByLabelText('Schedule')).toHaveValue('x');
  });

  it('shows a banner for a refusal that names no rendered field, next to the field one', async () => {
    mockApi(routes({ 'PUT /api/v1/policies/p1': () => problem(422, 'schedule: bad cron; id: is wrong') }));
    renderApp('/policies');
    const dialog = await openEdit();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByText('schedule: bad cron; id: is wrong')).toBeInTheDocument();
    expect(within(dialog).getByText('bad cron')).toBeInTheDocument();
  });

  describe('notification channels', () => {
    it('sends the selected channel_ids, in a list that is optional', async () => {
      const fetchMock = mockApi(routes({ 'POST /api/v1/policies': () => json({ id: 'p2' }, 201) }));
      renderApp('/policies');
      await userEvent.click(await screen.findByRole('button', { name: 'New policy' }));
      const dialog = await screen.findByRole('dialog', { name: 'New policy' });
      await userEvent.type(within(dialog).getByLabelText('Name'), 'weekly');
      await userEvent.type(within(dialog).getByLabelText('Schedule'), '0 4 * * 0');
      await userEvent.click(within(dialog).getByRole('checkbox', { name: 'offsite' }));
      const channels = within(dialog).getByRole('group', { name: 'Notifications' });
      await userEvent.click(await within(channels).findByRole('checkbox', { name: 'pager' }));
      await userEvent.click(within(channels).getByRole('checkbox', { name: 'ops-mail' }));
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(requestsTo(fetchMock, 'POST /api/v1/policies')).toHaveLength(1));
      const body = await requestsTo(fetchMock, 'POST /api/v1/policies')[0].clone().json();
      expect(body.channel_ids).toEqual(['c2', 'c1']);
    });

    it('prechecks the policy channels on edit and clears them with []', async () => {
      const fetchMock = mockApi(
        routes({
          'GET /api/v1/policies': () => json({ policies: [policy({ channel_ids: ['c1'] })] }),
          'PUT /api/v1/policies/p1': () => new Response(null, { status: 204 }),
        }),
      );
      renderApp('/policies');
      const dialog = await openEdit();
      const channels = within(dialog).getByRole('group', { name: 'Notifications' });
      const mail = await within(channels).findByRole('checkbox', { name: 'ops-mail' });
      expect(mail).toBeChecked();
      await userEvent.click(mail);
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/policies/p1')).toHaveLength(1));
      expect((await requestsTo(fetchMock, 'PUT /api/v1/policies/p1')[0].clone().json()).channel_ids).toEqual([]);
    });

    it('omits channel_ids when the picker is untouched, so channels changed elsewhere are kept', async () => {
      const fetchMock = mockApi(
        routes({
          'GET /api/v1/policies': () => json({ policies: [policy({ channel_ids: ['c1'] })] }),
          'PUT /api/v1/policies/p1': () => new Response(null, { status: 204 }),
        }),
      );
      renderApp('/policies');
      const dialog = await openEdit();
      const channels = within(dialog).getByRole('group', { name: 'Notifications' });
      expect(await within(channels).findByRole('checkbox', { name: 'ops-mail' })).toBeChecked();
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/policies/p1')).toHaveLength(1));
      const body = await requestsTo(fetchMock, 'PUT /api/v1/policies/p1')[0].clone().json();
      expect(body).not.toHaveProperty('channel_ids');
    });

    it('puts an unknown-channel 422 at the channel picker', async () => {
      mockApi(routes({ 'PUT /api/v1/policies/p1': () => problem(422, 'notifications[0]: unknown notification channel "gone"') }));
      renderApp('/policies');
      const dialog = await openEdit();
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
      const message = await within(dialog).findByText('unknown notification channel "gone"');
      expect(message).toBeInTheDocument();
      expect(within(dialog).queryByText(/^notifications\[0\]/)).not.toBeInTheDocument();
    });

    it('says so when there is no channel yet', async () => {
      mockApi(routes({ 'GET /api/v1/notifications': () => json({ channels: [] }) }));
      renderApp('/policies');
      const dialog = await openEdit();
      expect(await within(dialog).findByText(/no notification channel yet/i)).toBeInTheDocument();
    });
  });
});
