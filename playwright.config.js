import { defineConfig } from '@playwright/test';
const baseURL = process.env.BROWSER_BASE_URL || 'http://localhost:18087';
const target = new URL(baseURL);
if (target.protocol !== 'http:' || !['localhost','127.0.0.1'].includes(target.hostname) || target.username || target.password || target.pathname !== '/' || target.search || target.hash) throw new Error('Browser tests require the local synthetic fixture origin');
if (!process.env.BROWSER_PASSWORD) throw new Error('Set the synthetic BROWSER_PASSWORD before browser tests');
export default defineConfig({
    testDir: './tests/browser',
    fullyParallel: false,
    workers: 1,
    retries: 0,
    forbidOnly: Boolean(process.env.CI),
    timeout: 60000,
    expect: { timeout: 10000 },
    outputDir: './run/browser-results',
    reporter: 'line',
    use: { baseURL, browserName: 'chromium', headless: true, viewport: { width:1280, height:900 }, locale:'ru-RU', trace:'off', video:'off', screenshot:'off' }
});
