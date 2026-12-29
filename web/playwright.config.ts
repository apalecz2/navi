import { defineConfig } from '@playwright/test'

// Every test starts its own server on its own database, so they run in
// parallel and never see each other's data. See e2e/app.ts.
export default defineConfig({
  testDir: 'e2e',
  globalSetup: './e2e/build.ts',
  fullyParallel: true,
  workers: process.env.CI ? 2 : 4,
  timeout: 20_000,
  expect: { timeout: 6_000 },
  forbidOnly: !!process.env.CI,
  reporter: [['list']],
  use: { actionTimeout: 6_000, trace: 'retain-on-failure', viewport: { width: 1360, height: 850 } },
})
