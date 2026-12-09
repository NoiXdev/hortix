import { defineConfig, devices } from '@playwright/test';

/**
 * Browser end-to-end flows against the real `bin/hortix` with the SPA
 * embedded. globalSetup builds it once (`make build`); every test then
 * starts its own hub on free loopback ports with an empty data directory
 * (e2e/fixtures.ts), so the specs share nothing and may run in parallel.
 * No Docker is needed: the hub is started without agents.
 */
export default defineConfig({
  testDir: './e2e',
  globalSetup: './e2e/global-setup.ts',
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  retries: 0,
  workers: process.env.CI ? 2 : undefined,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  reporter: process.env.CI ? [['list'], ['html', { open: 'never', outputFolder: '.tmp/playwright-report' }]] : [['list']],
  outputDir: '.tmp/test-results',
  use: {
    ...devices['Desktop Chrome'],
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [{ name: 'chromium' }],
});
