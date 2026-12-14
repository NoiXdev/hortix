import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockApi, signedIn } from '../../test/api.ts';
import { renderApp } from '../../test/render.tsx';

describe('AccountPage', () => {
  it('shows the signed-in user and role', async () => {
    mockApi(signedIn('viewer', 'victor'));
    renderApp('/account');
    expect(await screen.findByRole('heading', { name: 'Account' })).toBeInTheDocument();
    const profile = screen.getByRole('region', { name: 'Profile' });
    expect(within(profile).getByText('victor')).toHaveClass('font-mono');
    expect(within(profile).getByText('Viewer')).toBeInTheDocument();
    const totp = screen.getByRole('region', { name: 'Two-factor authentication' });
    expect(within(totp).getByText(/^Not enabled/)).toBeInTheDocument();
  });

  it('switches the language and stores the choice', async () => {
    mockApi(signedIn('viewer', 'victor'));
    renderApp('/account');
    const section = await screen.findByRole('region', { name: 'Language' });
    await userEvent.click(within(section).getByRole('combobox', { name: 'Language of the interface' }));
    await userEvent.click(screen.getByRole('option', { name: 'Deutsch' }));
    expect(await screen.findByRole('heading', { name: 'Konto' })).toBeInTheDocument();
    expect(localStorage.getItem('hortix.lang')).toBe('de');
  });

  it('offers a managed user no password change, only the badge', async () => {
    mockApi({
      ...signedIn('viewer', 'victor'),
      'GET /api/v1/session': () => json({ username: 'victor', role: 'viewer', managed: true, config_path: '/etc/hortix/hortix.yml' }),
    });
    renderApp('/account');
    const section = await screen.findByRole('region', { name: 'Change password' });
    expect(within(section).getByText(/Managed by config/)).toHaveTextContent('Managed by config · /etc/hortix/hortix.yml');
    expect(within(section).getByText(/config file/)).toBeInTheDocument();
    expect(within(section).queryByRole('form')).not.toBeInTheDocument();
    expect(within(section).queryByLabelText('Current password')).not.toBeInTheDocument();
    // Two-factor stays the user's own.
    expect(within(screen.getByRole('region', { name: 'Two-factor authentication' })).getByRole('button', { name: 'Enable' })).toBeInTheDocument();
  });
});
