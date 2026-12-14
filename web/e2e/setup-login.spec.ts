import { ADMIN, expect, logOut, signIn, test } from './fixtures.ts';

// The first run of a fresh hub: the setup token from the hub's log creates
// the first admin, who then signs out and in again.
test('first-run setup, logout and login', async ({ page, hub }) => {
  await test.step('a fresh hub sends every page to the setup screen', async () => {
    await page.goto('/');
    await expect(page).toHaveURL(/\/setup$/);
    await expect(page.getByRole('heading', { name: 'Create the first admin' })).toBeVisible();
  });

  await test.step('setup with the logged token creates the admin', async () => {
    await page.getByLabel('Setup token').fill(hub.setupToken);
    await page.getByLabel('Username').fill(ADMIN.username);
    await page.getByLabel('Password', { exact: true }).fill(ADMIN.password);
    await page.getByLabel('Repeat password').fill(ADMIN.password);
    await page.getByRole('button', { name: 'Create admin' }).click();
    await expect(page).toHaveURL(/\/login$/);
    await expect(page.getByText('Admin created. Sign in to continue.')).toBeVisible();
  });

  await test.step('the new admin signs in and sees the empty overview', async () => {
    await signIn(page, ADMIN);
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'No hosts yet' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Add your first host' })).toBeVisible();
  });

  await test.step('logout ends the session', async () => {
    await logOut(page, ADMIN);
    await page.goto('/');
    await expect(page).toHaveURL(/\/login\?next=/);
  });

  await test.step('login brings the admin back to the overview', async () => {
    await signIn(page, ADMIN);
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
  });
});
