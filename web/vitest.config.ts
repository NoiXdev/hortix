import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

// Separate from vite.config.ts: the Tailwind plugin has no business in unit
// tests, and a build change must not silently change the test runner.
export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    // A real origin, so relative /api/... URLs resolve under jsdom.
    environmentOptions: { jsdom: { url: 'http://localhost:3000/' } },
    globals: true,
    // Spies (vi.spyOn) are restored after each test, so none leaks across tests.
    restoreMocks: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
    // e2e/ holds Playwright specs, run by Playwright, never by Vitest.
    exclude: ['**/node_modules/**', '**/dist/**', 'e2e/**'],
  },
});
