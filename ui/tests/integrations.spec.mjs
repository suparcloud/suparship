import { test, expect } from '@playwright/test';

test('integration edits preserve credentials and keep successful-deployment alerts opt-in', async ({ page }) => {
  const settings = {
    slack: { enabled: true, defaultChannel: 'C123456', tokenConfigured: true, notifyOnSuccess: false, deploymentAlertDelayMinutes: 10 },
    github: { enabled: true, defaultRepository: 'example/app', tokenConfigured: true },
  };
  const writes = [];
  await page.route('**/api/v1/**', async route => {
    if (route.request().url().endsWith('/org/integrations/delivery')) return route.fulfill({ json: { pending: 0, failed: 0 } });
    if (route.request().url().endsWith('/org/integrations')) {
      if (route.request().method() === 'PUT') writes.push(route.request().postDataJSON());
      return route.fulfill({ json: settings });
    }
    return route.fulfill({ json: { user: { email: 'admin@local', role: 'admin' } } });
  });
  await page.goto('http://127.0.0.1:5188/tests/interaction.html?integrations');
  await expect(page.getByLabel('Also notify on successful deployments')).not.toBeChecked();
  await expect(page.getByLabel('Bot token', { exact: true })).toHaveValue('');
  await page.getByLabel('Default channel ID').fill('C654321');
  await page.getByRole('button', { name: 'Save integrations' }).click();
  await expect.poll(() => writes.length).toBe(1);
  expect(writes[0].slack).toEqual({ enabled: true, defaultChannel: 'C654321', notifyOnSuccess: false, deploymentAlertDelayMinutes: 10 });
  expect(writes[0].github).toEqual({ enabled: true, defaultRepository: 'example/app' });
  await page.getByLabel('Bot token', { exact: true }).fill('replacement-token');
  await page.getByRole('button', { name: 'Save integrations' }).click();
  await expect.poll(() => writes.length).toBe(2);
  expect(writes[1].slack.botToken).toBe('replacement-token');
  await expect(page.getByLabel('Bot token', { exact: true })).toHaveValue('');
});

test('failed delivery status offers an explicit retry without resaving tokens', async ({ page }) => {
  let retried = false;
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith('/delivery/retry')) {
      expect(route.request().method()).toBe('POST');
      retried = true;
      return route.fulfill({ json: { pending: 1, failed: 0 } });
    }
    if (path.endsWith('/delivery')) return route.fulfill({ json: retried ? { pending: 1, failed: 0 } : { pending: 0, failed: 1, lastError: 'Notification delivery failed; check provider access.' } });
    if (path.endsWith('/integrations')) return route.fulfill({ json: { slack: { enabled: true, defaultChannel: 'C123456', tokenConfigured: true }, github: { enabled: false, tokenConfigured: false } } });
    return route.fulfill({ json: { user: { email: 'admin@local', role: 'admin' } } });
  });
  await page.goto('http://127.0.0.1:5188/tests/interaction.html?integrations');
  await expect(page.getByText('0 pending · 1 failed')).toBeVisible();
  await page.getByRole('button', { name: 'Retry failed deliveries' }).click();
  await expect(page.getByText('1 pending · 0 failed')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Retry failed deliveries' })).not.toBeVisible();
});
