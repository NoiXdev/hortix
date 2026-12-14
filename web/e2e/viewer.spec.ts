import { ADMIN, expect, logOut, signIn, test } from './fixtures.ts';

const VIEWER = { username: 'vera', password: 'viewer-password-e2e' };

// The viewer role sees the read pages but no control that changes
// anything, and none of the admin-only pages.
test('a viewer sees no mutating controls and no admin pages', async ({ page, hub }) => {
  await hub.createAdmin(ADMIN);
  await page.goto('/users');
  await signIn(page, ADMIN);

  await test.step('the admin creates a target and a viewer', async () => {
    // A target, so the targets page has a row whose actions a viewer must
    // not get. It is set up through the API: manage.spec covers the form.
    const created = await page.request.post('/api/v1/targets', {
      data: { name: 'offsite', type: 's3', s3: { bucket: 'backups', access_key: 'e2e-access', secret_key: 'e2e-secret' } },
    });
    expect(created.status()).toBe(201);

    await expect(page.getByRole('heading', { name: 'Users' })).toBeVisible();
    await page.getByRole('button', { name: 'New user' }).click();
    const dialog = page.getByRole('dialog', { name: 'New user' });
    await dialog.getByLabel('Username').fill(VIEWER.username);
    await dialog.getByLabel('Password').fill(VIEWER.password);
    await dialog.getByRole('combobox', { name: 'Role' }).click();
    // The list is drawn over the page, outside the dialog.
    await page.getByRole('option', { name: 'Viewer' }).click();
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('row', { name: new RegExp(VIEWER.username) })).toContainText('Viewer');
    await logOut(page, ADMIN);
  });

  await signIn(page, VIEWER);
  const nav = page.getByRole('navigation');

  await test.step('the navigation has no admin pages', async () => {
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
    await expect(nav.getByRole('link', { name: 'Targets' })).toBeVisible();
    await expect(nav.getByRole('link', { name: 'Users' })).toHaveCount(0);
    await expect(nav.getByRole('link', { name: 'Audit' })).toHaveCount(0);
    await expect(nav.getByRole('link', { name: 'Encryption key' })).toHaveCount(0);
  });

  await test.step('the agents page offers no "Add host"', async () => {
    await nav.getByRole('link', { name: 'Agents' }).click();
    await expect(page.getByRole('heading', { name: 'Agents' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Add host' })).toHaveCount(0);
  });

  await test.step('the targets page offers no target actions', async () => {
    await nav.getByRole('link', { name: 'Targets' }).click();
    await expect(page.getByRole('row', { name: /offsite/ })).toBeVisible();
    await expect(page.getByRole('button', { name: 'New target' })).toHaveCount(0);
    for (const action of ['Edit', 'Duplicate', 'Delete']) {
      await expect(page.getByRole('button', { name: action })).toHaveCount(0);
    }
  });

  await test.step('/users sends the viewer to the overview', async () => {
    await page.goto('/users');
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
  });
});
