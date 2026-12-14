import type { Page } from '@playwright/test';
import { ADMIN, expect, signIn, test } from './fixtures.ts';

/** createPolicy fills the policy form: uploads to "offsite", keeps 7. */
async function createPolicy(page: Page, name: string, schedule: string): Promise<void> {
  await page.getByRole('button', { name: 'New policy' }).click();
  const dialog = page.getByRole('dialog', { name: 'New policy' });
  await dialog.getByLabel('Name').fill(name);
  await dialog.getByLabel('Schedule').fill(schedule);
  await dialog.getByRole('checkbox', { name: 'offsite' }).check();
  await dialog.getByLabel('Keep last').fill('7');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toBeHidden();
}

// An admin's management round: a target, policies that upload to it and
// the choice of the default, the refusal to delete a target in use, and the
// one-time enrollment token of "Add host".
test('targets, policies and adding a host', async ({ page, hub }) => {
  await hub.createAdmin(ADMIN);
  await page.goto('/targets');
  await signIn(page, ADMIN);
  await expect(page.getByRole('heading', { name: 'Targets' })).toBeVisible();

  await test.step('create an S3 target', async () => {
    await page.getByRole('button', { name: 'New target' }).click();
    const dialog = page.getByRole('dialog', { name: 'New target' });
    await dialog.getByLabel('Name').fill('offsite');
    await dialog.getByLabel('Endpoint').fill('https://s3.example.test');
    await dialog.getByLabel('Region').fill('eu-central-1');
    await dialog.getByLabel('Bucket').fill('backups');
    await dialog.getByLabel('Access key').fill('e2e-access');
    await dialog.getByLabel('Secret key').fill('e2e-secret');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('row', { name: /offsite/ })).toBeVisible();
  });

  await test.step('create two policies that upload to it; the first becomes the default', async () => {
    await page.getByRole('navigation').getByRole('link', { name: 'Policies' }).click();
    await createPolicy(page, 'nightly', '0 3 * * *');
    await expect(page.getByRole('row', { name: /nightly/ })).toContainText('offsite');
    await expect(page.getByRole('row', { name: /nightly/ }).getByText('Default', { exact: true })).toBeVisible();
    await createPolicy(page, 'weekly', '0 4 * * 0');
    await expect(page.getByRole('row', { name: /weekly/ })).toContainText('offsite');
  });

  await test.step('set the second policy as the default', async () => {
    const weekly = page.getByRole('row', { name: /weekly/ });
    await weekly.getByRole('button', { name: 'Set as default' }).click();
    await expect(page.getByText('weekly is now the default policy.')).toBeVisible();
    await expect(weekly.getByText('Default', { exact: true })).toBeVisible();
    await expect(weekly.getByRole('button', { name: 'Set as default' })).toHaveCount(0);
    const nightly = page.getByRole('row', { name: /nightly/ });
    await expect(nightly.getByText('Default', { exact: true })).toHaveCount(0);
    await expect(nightly.getByRole('button', { name: 'Set as default' })).toBeVisible();
  });

  await test.step('the target shows it is used by the policies', async () => {
    await page.getByRole('navigation').getByRole('link', { name: 'Targets' }).click();
    const row = page.getByRole('row', { name: /offsite/ });
    await expect(row.getByRole('link', { name: 'nightly' })).toBeVisible();
    await expect(row.getByRole('link', { name: 'weekly' })).toBeVisible();
  });

  await test.step('deleting the target in use shows what uses it', async () => {
    await page.getByRole('row', { name: /offsite/ }).getByRole('button', { name: 'Delete' }).click();
    const dialog = page.getByRole('dialog', { name: 'Delete target offsite?' });
    await expect(dialog.getByRole('button', { name: 'Delete' })).toBeDisabled();
    await dialog.getByLabel('Type offsite to confirm').fill('offsite');
    await dialog.getByRole('button', { name: 'Delete' }).click();
    await expect(dialog.getByText('Still used by:')).toBeVisible();
    await expect(dialog.getByRole('link', { name: 'nightly' })).toBeVisible();
    await expect(dialog.getByRole('link', { name: 'weekly' })).toBeVisible();
    // The refusal keeps the dialog open; the target stays.
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('row', { name: /offsite/ })).toBeVisible();
  });

  let token = '';
  await test.step('"Add host" shows the token once with a snippet for this hub', async () => {
    await page.getByRole('navigation').getByRole('link', { name: 'Agents' }).click();
    await page.getByRole('button', { name: 'Add host' }).click();
    const dialog = page.getByRole('dialog', { name: 'Add a host' });
    await dialog.getByLabel('Host name').fill('web-1');
    await dialog.getByRole('button', { name: 'Create token' }).click();
    // The copy field holds the value in a code element, beside its copy button.
    const tokenValue = dialog.getByLabel('Enrollment token', { exact: true }).getByRole('code');
    await expect(tokenValue).not.toBeEmpty();
    token = (await tokenValue.textContent())?.trim() ?? '';
    expect(token).not.toBe('');
    const snippet = dialog.getByLabel('Docker Compose for the new host', { exact: true });
    // The compose snippet quotes it: "hub.test:8443".
    await expect(snippet).toContainText('hub.test:8443');
    await expect(snippet).toContainText(token);
    await dialog.getByRole('button', { name: 'Done' }).click();
    await expect(dialog).toBeHidden();
  });

  await test.step('reopening the dialog shows no token', async () => {
    await page.getByRole('button', { name: 'Add host' }).click();
    const dialog = page.getByRole('dialog', { name: 'Add a host' });
    await expect(dialog.getByRole('button', { name: 'Create token' })).toBeVisible();
    await expect(dialog.getByLabel('Enrollment token', { exact: true })).toHaveCount(0);
    expect(await page.content()).not.toContain(token);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });
});
