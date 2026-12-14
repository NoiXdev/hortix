import { generateSync } from 'otplib';
import { ADMIN, expect, logOut, signIn, test } from './fixtures.ts';

// The hub's TOTP: SHA1, 6 digits, 30 s steps, one step of skew either side,
// and a step once used is refused again (internal/auth/totp.go).
const PERIOD_S = 30;
const currentStep = () => Math.floor(Date.now() / 1000 / PERIOD_S);

/**
 * totpCodes hands out codes for a secret, each for a step after the one the
 * previous code used, so no code is refused as a replay. A step at most one
 * ahead of the clock is valid at once; further ahead it waits for the clock.
 */
function totpCodes(secret: string) {
  let last = 0;
  const codeAt = (step: number) => generateSync({ secret, epoch: step * PERIOD_S });
  return {
    async next(): Promise<string> {
      const step = Math.max(currentStep(), last + 1);
      while (step > currentStep() + 1) await new Promise((resolve) => setTimeout(resolve, 250));
      last = step;
      return codeAt(step);
    },
    /** A code valid for no step the hub accepts now. */
    wrong(): string {
      const now = currentStep();
      const valid = new Set([now - 1, now, now + 1, now + 2].map(codeAt));
      return ['000000', '111111', '222222'].find((code) => !valid.has(code)) ?? '333333';
    },
  };
}

test('TOTP enrollment and login with a code', async ({ page, hub }) => {
  await hub.createAdmin(ADMIN);
  await page.goto('/account');
  await signIn(page, ADMIN);
  await expect(page.getByText('Not enabled: you sign in with the password alone.')).toBeVisible();

  let codes!: ReturnType<typeof totpCodes>;
  await test.step('enable TOTP with a code from the secret', async () => {
    await page.getByRole('button', { name: 'Enable' }).click();
    const dialog = page.getByRole('dialog', { name: 'Set up two-factor authentication' });
    // The copy field holds the value in a code element, beside its copy button.
    const secretValue = dialog.getByLabel('Secret', { exact: true }).getByRole('code');
    await expect(secretValue).not.toBeEmpty();
    codes = totpCodes((await secretValue.textContent())?.trim() ?? '');

    await dialog.getByLabel('Password').fill(ADMIN.password);
    await dialog.getByLabel('Code from the app').fill(codes.wrong());
    await dialog.getByRole('button', { name: 'Enable' }).click();
    await expect(dialog.getByText(/^Wrong code\./)).toBeVisible();

    await dialog.getByLabel('Code from the app').fill(await codes.next());
    await dialog.getByRole('button', { name: 'Enable' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText('Enabled: you sign in with a code from your authenticator app after the password.')).toBeVisible();
  });

  await logOut(page, ADMIN);

  await test.step('login asks for the code after the password and refuses a wrong one', async () => {
    await page.getByLabel('Username').fill(ADMIN.username);
    await page.getByLabel('Password').fill(ADMIN.password);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.getByRole('heading', { name: 'Two-factor authentication' })).toBeVisible();

    await page.getByLabel('Authenticator code').fill(codes.wrong());
    await page.getByRole('button', { name: 'Verify' }).click();
    await expect(page.getByRole('alert').filter({ hasText: 'Wrong code.' })).toBeVisible();
    await expect(page).toHaveURL(/\/login/);
  });

  await test.step('the right code signs in', async () => {
    await page.getByLabel('Authenticator code').fill(await codes.next());
    await page.getByRole('button', { name: 'Verify' }).click();
    await expect(page).not.toHaveURL(/\/login/);
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
  });
});
