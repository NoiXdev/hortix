import { createHmac } from 'node:crypto';
import { ADMIN, expect, signIn, test } from './fixtures.ts';

const SIGNING_SECRET = 'whsec-e2e-signing';

// An admin's notification round: a webhook channel pointing at a local
// receiver, a test message that arrives signed, and the channel assigned to
// a policy.
test('a webhook channel delivers a signed test and is assigned to a policy', async ({ page, hub, receiver }) => {
  await hub.createAdmin(ADMIN);
  await page.goto('/notifications');
  await signIn(page, ADMIN);
  await expect(page.getByRole('heading', { name: 'Notifications' })).toBeVisible();

  await test.step('create a webhook channel with a signing secret', async () => {
    await page.getByRole('button', { name: 'New channel' }).click();
    const dialog = page.getByRole('dialog', { name: 'New channel' });
    await dialog.getByLabel('Name', { exact: true }).fill('ops-hook');
    await dialog.getByRole('combobox', { name: 'Type', exact: true }).click();
    // The list is drawn over the page, outside the dialog.
    await page.getByRole('option', { name: 'Webhook' }).click();
    await dialog.getByLabel('URL', { exact: true }).fill(`${receiver.url}/hooks/token-in-path`);
    await dialog.getByLabel('Signing secret').fill(SIGNING_SECRET);
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toBeHidden();
    const row = page.getByRole('row', { name: /ops-hook/ });
    await expect(row.getByText('Webhook')).toBeVisible();
    // The list shows the receiver's origin only: the path may carry a token.
    await expect(row).toContainText(receiver.url);
    await expect(row).not.toContainText('token-in-path');
  });

  await test.step('send a test: the receiver gets a signed JSON body with "event":"test"', async () => {
    await page.getByRole('row', { name: /ops-hook/ }).getByRole('button', { name: 'Send test' }).click();
    await expect(page.getByText('Test notification sent over ops-hook.')).toBeVisible();
    const got = await receiver.next();
    expect(got.method).toBe('POST');
    expect(got.path).toBe('/hooks/token-in-path');
    expect(got.headers['content-type']).toBe('application/json');
    expect(got.headers['x-hortix-event']).toBe('test');
    expect(JSON.parse(got.body)).toMatchObject({ event: 'test' });
    const want = `sha256=${createHmac('sha256', SIGNING_SECRET).update(got.body).digest('hex')}`;
    expect(got.headers['x-hortix-signature']).toBe(want);
  });

  await test.step('assign the channel to a policy', async () => {
    await page.getByRole('navigation').getByRole('link', { name: 'Targets' }).click();
    await page.getByRole('button', { name: 'New target' }).click();
    const target = page.getByRole('dialog', { name: 'New target' });
    await target.getByLabel('Name').fill('offsite');
    await target.getByLabel('Endpoint').fill('https://s3.example.test');
    await target.getByLabel('Region').fill('eu-central-1');
    await target.getByLabel('Bucket').fill('backups');
    await target.getByLabel('Access key').fill('e2e-access');
    await target.getByLabel('Secret key').fill('e2e-secret');
    await target.getByRole('button', { name: 'Save' }).click();
    await expect(target).toBeHidden();

    await page.getByRole('navigation').getByRole('link', { name: 'Policies' }).click();
    await page.getByRole('button', { name: 'New policy' }).click();
    const dialog = page.getByRole('dialog', { name: 'New policy' });
    await dialog.getByLabel('Name').fill('nightly');
    await dialog.getByLabel('Schedule').fill('0 3 * * *');
    await dialog.getByRole('checkbox', { name: 'offsite' }).check();
    await dialog.getByRole('group', { name: 'Notifications' }).getByRole('checkbox', { name: 'ops-hook' }).check();
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toBeHidden();

    // The channel lists the policy that routes to it.
    await page.getByRole('navigation').getByRole('link', { name: 'Notifications' }).click();
    await expect(page.getByRole('row', { name: /ops-hook/ }).getByRole('link', { name: 'nightly' })).toBeVisible();
    // The edit dialog shows the channel checked, and the policy keeps it
    // when saved with another change and the picker untouched.
    await page.getByRole('navigation').getByRole('link', { name: 'Policies' }).click();
    await page.getByRole('row', { name: /nightly/ }).getByRole('button', { name: 'Edit' }).click();
    const edit = page.getByRole('dialog', { name: /Edit policy/ });
    await expect(edit.getByRole('group', { name: 'Notifications' }).getByRole('checkbox', { name: 'ops-hook' })).toBeChecked();
    await edit.getByLabel('Schedule').fill('0 4 * * *');
    await edit.getByRole('button', { name: 'Save' }).click();
    await expect(edit).toBeHidden();
    await page.getByRole('navigation').getByRole('link', { name: 'Notifications' }).click();
    await expect(page.getByRole('row', { name: /ops-hook/ }).getByRole('link', { name: 'nightly' })).toBeVisible();
  });
});
