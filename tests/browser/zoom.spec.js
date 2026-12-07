import { test, expect, chromium } from '@playwright/test';
import path from 'node:path';
import { writeFile } from 'node:fs/promises';

test('AT-27/UI-16: real browser zoom 200% preserves forms and modal keyboard focus', async ({ baseURL }, info) => {
    const extension = path.resolve('tests/browser/zoom-extension');
    // Пустой путь создаёт временный профиль вместо использования браузера пользователя
    const context = await chromium.launchPersistentContext('', {
        channel: 'chromium', headless: true, viewport: null, baseURL, locale: 'ru-RU',
        args: [`--disable-extensions-except=${extension}`, `--load-extension=${extension}`, '--window-size=1280,900']
    });
    const observations = [], errors = [];
    try {
        const worker = context.serviceWorkers()[0] || await context.waitForEvent('serviceworker');
        const page = context.pages()[0] || await context.newPage();
        const cdp = await context.newCDPSession(page);
        page.on('pageerror', () => errors.push('Unhandled application error'));
        await page.goto('/tours');
        await expect(page.locator('.tour-card')).toHaveCount(3);
        const before = await page.evaluate(() => ({ width: innerWidth, dpr: devicePixelRatio }));
        const zoom = await worker.evaluate(async () => {
            const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
            await chrome.tabs.setZoom(tab.id, 2);
            return chrome.tabs.getZoom(tab.id);
        });
        expect(zoom).toBe(2);
        await expect.poll(() => page.evaluate(() => devicePixelRatio)).toBeCloseTo(before.dpr * 2, 2);
        const after = await page.evaluate(() => ({ width: innerWidth, dpr: devicePixelRatio, cssZoom: getComputedStyle(document.documentElement).zoom }));
        expect(after.width).toBeCloseTo(before.width / 2, 0);
        expect(after.cssZoom).toBe('1');
        observations.push({ zoom, before, after });
        // Проверяет масштаб и сохраняет изображение страницы
        async function check(name) {
            expect(await worker.evaluate(async () => { const [tab] = await chrome.tabs.query({ active: true, currentWindow: true }); return chrome.tabs.getZoom(tab.id); })).toBe(2);
            const layout = await page.evaluate(() => ({ width: document.documentElement.clientWidth, scrollWidth: document.documentElement.scrollWidth, dpr: devicePixelRatio }));
            expect(layout.scrollWidth).toBeLessThanOrEqual(layout.width + 1);
            // Сохраняем изображение браузера без изменения метрик страницы при масштабировании
            const captured = await cdp.send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false });
            const png = Buffer.from(captured.data, 'base64');
            const screenshot = { width: png.readUInt32BE(16), height: png.readUInt32BE(20) };
            expect(screenshot.width).toBeGreaterThanOrEqual(Math.floor(layout.width * layout.dpr));
            observations.push({ page: name, ...layout, screenshot });
            await writeFile(info.outputPath(`zoom200-${name}.png`), png);
        }
        await check('catalog');
        const tourURL = await page.getByRole('link', { name: 'Подробнее', exact: true }).first().getAttribute('href');
        await page.goto(tourURL);
        await expect(page.locator('#bookingSection')).toBeVisible();
        await check('tour');
        for (const role of ['client', 'manager', 'admin']) {
            await page.goto('/auth');
            await check('auth-' + role);
            try {
                await page.locator('#loginForm').getByLabel('Email', { exact: true }).fill(`${role}@synthetic.test`);
                await page.locator('#loginForm').getByLabel('Пароль', { exact: true }).fill(process.env.BROWSER_PASSWORD);
                await page.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
                await expect(page).not.toHaveURL(/\/auth(?:\?|$)/);
            } finally {
                for (const field of await page.locator('input[type=password]').all()) await field.fill('').catch(() => { });
            }
            await page.goto(role === 'client' ? '/profile' : role === 'manager' ? '/manager' : '/admin');
            await page.keyboard.press('Tab');
            const skip = page.getByRole('link', { name: 'К содержимому', exact: true });
            await expect(skip).toBeFocused(); await page.keyboard.press('Enter');
            await expect(page.locator('#main')).toBeFocused();
            await check(role);
            let opener, dialog;
            if (role === 'client') {
                await expect(page.locator('#accountEmail')).toContainText('client@synthetic.test');
                opener = page.getByRole('button', { name: 'Добавить пассажира', exact: true }); dialog = page.locator('#personDialog');
            } else if (role === 'manager') {
                opener = page.getByRole('button', { name: 'Открыть заявку', exact: true }).first(); dialog = page.locator('#details');
            } else {
                opener = page.getByRole('button', { name: 'Создать тур', exact: true }); dialog = page.locator('#editor');
            }
            await opener.focus(); await page.keyboard.press('Enter');
            await expect(dialog).toBeVisible();
            expect(await dialog.evaluate(node => node.contains(document.activeElement))).toBe(true);
            await check(role + '-dialog');
            const control = role === 'manager' ? page.locator('#closeDetails') : dialog.getByRole('button', { name: 'Сохранить', exact: true });
            for (let step = 0; step < 24 && !await control.evaluate(node => node === document.activeElement); step++)await page.keyboard.press('Tab');
            await expect(control).toBeFocused();
            await expect(control).toBeInViewport();
            await check(role + '-dialog-controls');
            await page.keyboard.press('Escape');
            await expect(dialog).not.toBeVisible(); await expect(opener).toBeFocused();
            const loggedOut = page.waitForResponse(response => response.url().endsWith('/api/v1/auth/logout') && response.status() === 204);
            await page.getByRole('button', { name: 'Выйти', exact: true }).click();
            await loggedOut;
            await expect(page).toHaveURL(new URL('/', baseURL).href);
        }
        expect(errors).toEqual([]);
        await writeFile(info.outputPath('zoom-observations.json'), JSON.stringify(observations, null, 2) + '\n');
    } finally { await context.close(); }
});
