import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { mockApi, signedIn } from '../../test/api.ts';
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
    await userEvent.selectOptions(within(section).getByRole('combobox', { name: 'Language of the interface' }), 'de');
    expect(await screen.findByRole('heading', { name: 'Konto' })).toBeInTheDocument();
    expect(localStorage.getItem('hortix.lang')).toBe('de');
  });
});
