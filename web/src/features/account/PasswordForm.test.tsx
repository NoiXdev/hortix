import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { mockApi, problem, requestsTo, signedIn, type MockHandler } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';

function routes(overrides: Record<string, MockHandler> = {}) {
  return { ...signedIn('viewer'), ...overrides };
}

async function fill(current: string, next: string, repeat: string) {
  const form = await screen.findByRole('form', { name: 'Change password' });
  await userEvent.type(within(form).getByLabelText('Current password'), current);
  await userEvent.type(within(form).getByLabelText('New password'), next);
  await userEvent.type(within(form).getByLabelText('Repeat new password'), repeat);
  await userEvent.click(within(form).getByRole('button', { name: 'Change password' }));
  return form;
}

describe('PasswordForm', () => {
  it('changes the password', async () => {
    const fetchMock = mockApi(routes({ 'PUT /api/v1/session/password': () => new Response(null, { status: 204 }) }));
    renderApp('/account');
    const form = await fill('old-password-1', 'new-password-1', 'new-password-1');
    await waitFor(() => expect(requestsTo(fetchMock, 'PUT /api/v1/session/password')).toHaveLength(1));
    expect(await requestsTo(fetchMock, 'PUT /api/v1/session/password')[0].clone().json()).toEqual({ current: 'old-password-1', new: 'new-password-1' });
    expect(await screen.findByText(/Password changed/)).toBeInTheDocument();
    await waitFor(() => expect(within(form).getByLabelText('Current password')).toHaveValue(''));
    expect(within(form).getByLabelText('New password')).toHaveValue('');
  });

  it('says when the current password is wrong and keeps the input', async () => {
    mockApi(routes({ 'PUT /api/v1/session/password': () => problem(403, 'current password is wrong') }));
    renderApp('/account');
    const form = await fill('wrong-password', 'new-password-1', 'new-password-1');
    expect(await within(form).findByText('The current password is wrong.')).toBeInTheDocument();
    expect(within(form).getByLabelText('Current password')).toHaveAttribute('aria-invalid', 'true');
    expect(within(form).getByLabelText('New password')).toHaveValue('new-password-1');
  });

  it('blocks the submit while the repeat does not match', async () => {
    const fetchMock = mockApi(routes());
    renderApp('/account');
    const form = await fill('old-password-1', 'new-password-1', 'new-password-2');
    expect(await within(form).findByText('The passwords do not match.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'PUT /api/v1/session/password')).toHaveLength(0);
  });

  it('blocks a new password that is too short', async () => {
    const fetchMock = mockApi(routes());
    renderApp('/account');
    const form = await fill('old-password-1', 'short', 'short');
    expect(await within(form).findByText('At least 10 characters.')).toBeInTheDocument();
    expect(requestsTo(fetchMock, 'PUT /api/v1/session/password')).toHaveLength(0);
  });
});
