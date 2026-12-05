import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  workers: 1,
  timeout: 30000,
  outputDir: '../.tether/playwright-results',
  use: {
    headless: true,
    channel: process.env.TETHER_BROWSER_CHANNEL || (process.platform === 'win32' ? 'msedge' : undefined),
    viewport: { width: 1440, height: 900 },
    screenshot: 'only-on-failure',
  },
})
