import { test, expect } from '@playwright/test';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { randomUUID } from 'node:crypto';

const fixture = path.resolve('tests/browser/fixtures/synthetic.png');
const errors = new WeakMap();

test('BOOK-05/06: lost create response retries the same key and shows the current server status', async ({ page, browser }) => {
    await login(page, 'client');
    await page.goto('/tours?q=Казань');
    await page.getByRole('link', { name: 'Подробнее', exact: true }).click();
    await page.getByLabel(/Синтетический пассажир Анна/).check();
    await page.getByRole('button', { name: 'Проверить условия и стоимость', exact: true }).click();
    await expect(page.locator('#quoteSection')).toBeVisible();
    await page.getByLabel('Я проверил(а) состав и согласен(на) с указанной стоимостью', { exact: true }).check();
    let booking, key, attempts = 0;
    await page.route('**/api/v1/bookings', async route => {
        if (route.request().method() !== 'POST') return route.continue();
        const currentKey = route.request().headers()['idempotency-key'];
        if (attempts++ === 0) {
            key = currentKey;
            const response = await route.fetch();
            expect(response.status()).toBe(201);
            booking = await response.json();
            await route.abort('failed');
        } else {
            expect(currentKey).toBe(key);
            await route.continue();
        }
    });
    const staff = await browser.newContext({ baseURL: process.env.BROWSER_BASE_URL });
    try {
        await page.getByRole('button', { name: 'Отправить заявку', exact: true }).click();
        await expect(page.locator('#bookingStatus')).toContainText('Не удалось связаться с сервером');
        expect(booking.status).toBe('pending');
        const manager = await staff.newPage();
        await login(manager, 'manager');
        const token = (await (await staff.request.get('/api/v1/csrf')).json()).csrf_token;
        const confirmation = await staff.request.post(`/api/v1/staff/bookings/${booking.id}/confirm`, { data: {}, headers: { 'X-CSRF-Token': token, Origin: new URL(page.url()).origin } });
        expect(confirmation.status()).toBe(200);
        const replay = page.waitForResponse(response => response.url().endsWith('/api/v1/bookings') && response.request().method() === 'POST' && response.status() === 200);
        await page.getByRole('button', { name: 'Отправить заявку', exact: true }).click();
        expect((await (await replay).json()).status).toBe('confirmed');
        await expect(page.locator('#bookingStatus')).toContainText('Подтверждена');
        await expect(page.locator('#bookingStatus')).not.toContainText('Места подтвердит менеджер');
        expect(attempts).toBe(2);
    } finally {
        if (booking) {
            const token = (await (await page.request.get('/api/v1/csrf')).json()).csrf_token;
            expect((await page.request.post(`/api/v1/bookings/${booking.id}/cancel`, { data: {}, headers: { 'X-CSRF-Token': token, Origin: new URL(page.url()).origin } })).status()).toBe(200);
        }
        await staff.close();
    }
});
test('BOOK-04: changed real departure price requires a fresh quote and explicit consent', async ({ page, browser }) => {
    await login(page, 'client');
    await page.goto('/tours?q=Казань');
    await page.getByRole('link', { name: 'Подробнее', exact: true }).click();
    await page.getByLabel(/Синтетический пассажир Анна/).check();
    const quoted = page.waitForResponse(response => response.url().endsWith('/api/v1/booking-quotes') && response.status() === 201);
    await page.getByRole('button', { name: 'Проверить условия и стоимость', exact: true }).click();
    const original = await (await quoted).json();
    const consent = page.getByLabel('Я проверил(а) состав и согласен(на) с указанной стоимостью', { exact: true });
    await consent.check();
    const admin = await browser.newContext({ baseURL: process.env.BROWSER_BASE_URL });
    let token, booking;
    try {
        await login(await admin.newPage(), 'admin');
        token = (await (await admin.request.get('/api/v1/csrf')).json()).csrf_token;
        expect((await admin.request.patch(`/api/v1/admin/departures/${original.departure_id}`, { data: { unit_price_minor: original.unit_price_minor + 100 }, headers: { 'X-CSRF-Token': token, Origin: new URL(page.url()).origin } })).status()).toBe(200);
        const conflict = page.waitForResponse(response => response.url().endsWith('/api/v1/bookings') && response.status() === 409);
        await page.getByRole('button', { name: 'Отправить заявку', exact: true }).click();
        const changed = await (await conflict).json();
        expect(changed.error.code).toBe('price_changed');
        expect(changed.quote.unit_price_minor).toBe(original.unit_price_minor + 100);
        expect(changed.quote.id).not.toBe(original.id);
        await expect(consent).not.toBeChecked();
        await expect(page.getByRole('button', { name: 'Отправить заявку', exact: true })).toBeDisabled();
        await expect(page.locator('#bookingStatus')).toContainText('Цена');
        await consent.check();
        const created = page.waitForResponse(response => response.url().endsWith('/api/v1/bookings') && response.status() === 201);
        await page.getByRole('button', { name: 'Отправить заявку', exact: true }).click();
        booking = await (await created).json();
        expect(booking.unit_price_minor).toBe(changed.quote.unit_price_minor);
        expect(booking.total_price_minor).toBe(changed.quote.total_price_minor);
    } finally {
        if (booking) {
            const clientToken = (await (await page.request.get('/api/v1/csrf')).json()).csrf_token;
            expect((await page.request.post(`/api/v1/bookings/${booking.id}/cancel`, { data: {}, headers: { 'X-CSRF-Token': clientToken, Origin: new URL(page.url()).origin } })).status()).toBe(200);
        }
        if (token) expect((await admin.request.patch(`/api/v1/admin/departures/${original.departure_id}`, { data: { unit_price_minor: original.unit_price_minor }, headers: { 'X-CSRF-Token': token, Origin: new URL(page.url()).origin } })).status()).toBe(200);
        await admin.close();
    }
});
test('BOOK-04/CAT-02: changed departure dates replace the displayed quote and require renewed consent', async ({ page, browser }) => {
    const admin = await browser.newContext({ baseURL: process.env.BROWSER_BASE_URL });
    const origin = new URL(process.env.BROWSER_BASE_URL).origin;
    // Форматирует календарный день для проверочного выезда
    const day = n => new Date(Date.now() + n * 86400000).toISOString().slice(0, 10);
    let token, tour, booking;
    try {
        await login(await admin.newPage(), 'admin');
        token = (await (await admin.request.get('/api/v1/csrf')).json()).csrf_token;
        const headers = { 'X-CSRF-Token': token, Origin: origin };
        const createdTour = await admin.request.post('/api/v1/admin/tours', { headers, data: { title: `Synthetic date consent ${randomUUID()}`, description: 'Synthetic quote date consent scenario', country: 'Россия', tour_type: 'excursion', is_active: true, included: [], excluded: [] } });
        expect(createdTour.status()).toBe(201);
        tour = await createdTour.json();
        const createdDeparture = await admin.request.post('/api/v1/admin/departures', { headers, data: { tour_id: tour.id, starts_on: day(30), ends_on: day(31), capacity: 10, unit_price_minor: 12345, is_active: true } });
        expect(createdDeparture.status()).toBe(201);
        const departure = await createdDeparture.json();
        await login(page, 'client');
        await page.goto(`/tour/${tour.id}`);
        await page.getByLabel(/Синтетический пассажир Анна/).check();
        const quoted = page.waitForResponse(response => response.url().endsWith('/api/v1/booking-quotes') && response.status() === 201);
        await page.getByRole('button', { name: 'Проверить условия и стоимость', exact: true }).click();
        const original = await (await quoted).json();
        expect(original.starts_on).toBe(departure.starts_on);
        expect(original.ends_on).toBe(departure.ends_on);
        const consent = page.getByLabel('Я проверил(а) состав и согласен(на) с указанной стоимостью', { exact: true });
        await consent.check();
        const starts = day(32), ends = day(33);
        expect((await admin.request.patch(`/api/v1/admin/departures/${departure.id}`, { headers, data: { starts_on: starts, ends_on: ends } })).status()).toBe(200);
        const conflict = page.waitForResponse(response => response.url().endsWith('/api/v1/bookings') && response.status() === 409);
        await page.getByRole('button', { name: 'Отправить заявку', exact: true }).click();
        const changed = await (await conflict).json();
        expect(changed.error.code).toBe('departure_changed');
        expect(changed.quote.starts_on).toBe(starts);
        expect(changed.quote.ends_on).toBe(ends);
        expect(changed.quote.unit_price_minor).toBe(original.unit_price_minor);
        await expect(page.locator('#quoteContent')).toContainText(`${starts} — ${ends}`);
        await expect(consent).not.toBeChecked();
        await expect(page.getByRole('button', { name: 'Отправить заявку', exact: true })).toBeDisabled();
        await consent.check();
        const created = page.waitForResponse(response => response.url().endsWith('/api/v1/bookings') && response.status() === 201);
        await page.getByRole('button', { name: 'Отправить заявку', exact: true }).click();
        booking = await (await created).json();
        expect(booking.starts_on).toBe(starts);
        expect(booking.ends_on).toBe(ends);
    } finally {
        if (booking) {
            const clientToken = (await (await page.request.get('/api/v1/csrf')).json()).csrf_token;
            expect((await page.request.post(`/api/v1/bookings/${booking.id}/cancel`, { data: {}, headers: { 'X-CSRF-Token': clientToken, Origin: origin } })).status()).toBe(200);
        }
        if (tour) expect((await admin.request.post(`/api/v1/admin/tours/${tour.id}/archive`, { data: {}, headers: { 'X-CSRF-Token': token, Origin: origin } })).status()).toBe(204);
        await admin.close();
    }
});
test.beforeEach(({ page }) => {
    const found = [];
    errors.set(page, found);
    page.on('pageerror', () => found.push('unhandled application error'));
    page.on('console', message => { if (/Content Security Policy|Refused to (execute|load)/i.test(message.text())) found.push('CSP violation'); });
});
test.afterEach(async ({ page }, info) => {
    // Трассировка выключена, чтобы запросы входа и cookie не попали в артефакты
    if (info.status !== info.expectedStatus) {
        await page.locator('input[type=password],input[autocomplete$="-password"]').evaluateAll(inputs => inputs.forEach(input => { input.value = ''; })).catch(() => { });
        await page.screenshot({ path: info.outputPath('failure.jpg'), type: 'jpeg', fullPage: true }).catch(() => { });
    }
    expect(errors.get(page)).toEqual([]);
});
// Заполняет форму входа демонстрационными данными
async function credentials(page, role) {
    try {
        await page.locator('#loginForm').getByLabel('Email', { exact: true }).fill(`${role}@synthetic.test`);
        await page.locator('#loginForm').getByLabel('Пароль', { exact: true }).fill(process.env.BROWSER_PASSWORD);
        await page.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
        await expect(page).not.toHaveURL(/\/auth(?:\?|$)/);
    } catch {
        await page.locator('input[type=password],input[autocomplete$="-password"]').evaluateAll(inputs => inputs.forEach(input => { input.value = ''; })).catch(() => { });
        throw new Error('Synthetic login failed; inspect safe UI status');
    }
}
// Выполняет вход в проверяемом браузере
async function login(page, role) {
    const csrf = await (await page.request.get('/api/v1/csrf')).json();
    const origin = new URL(process.env.BROWSER_BASE_URL || 'http://localhost:18087').origin;
    await page.request.post('/api/v1/auth/logout', { headers: { 'X-CSRF-Token': csrf.csrf_token, Origin: origin } });
    await page.goto('/auth');
    await credentials(page, role);
}

test('ACL/UI: manager edits tours, departures and client profile/blocking in the staff workspace', async ({ page, browser, baseURL }) => {
    const origin = new URL(baseURL).origin;
    const client = await browser.newContext({ baseURL });
    const admin = await browser.newContext({ baseURL });
    let tour, account;
    try {
        const clientCSRF = (await (await client.request.get('/api/v1/csrf')).json()).csrf_token;
        const email = `manager-client-${randomUUID()}@synthetic.test`;
        const registered = await client.request.post('/api/v1/auth/register', {
            data: { full_name: 'Проверочный клиент', email, password: process.env.BROWSER_PASSWORD },
            headers: { Origin: origin, 'X-CSRF-Token': clientCSRF }
        });
        expect(registered.status()).toBe(201);
        expect((await client.request.post('/api/v1/auth/login', {
            data: { email, password: process.env.BROWSER_PASSWORD },
            headers: { Origin: origin, 'X-CSRF-Token': clientCSRF }
        })).status()).toBe(200);
        account = await (await client.request.get('/api/v1/me')).json();
        expect(account.id).toBeTruthy();
        await login(page, 'manager');
        await page.goto('/');
        await expect(page).toHaveURL(/\/manager(?:\?|$)/);
        await page.goto('/profile');
        await expect(page.getByRole('link', { name: 'Каталог', exact: true })).toHaveCount(0);
        await expect(page.locator('header a[href="/"]')).toHaveCount(0);
        await page.getByRole('link', { name: 'Туры и выезды', exact: true }).click();
        await page.getByRole('button', { name: 'Создать тур', exact: true }).click();
        const title = `Маршрут менеджера ${randomUUID()}`;
        await page.locator('#fields [name=title]').fill(title);
        await page.locator('#fields [name=description]').fill('Синтетический маршрут для проверки прав менеджера');
        await page.locator('#fields [name=country]').fill('Россия');
        const created = page.waitForResponse(r => r.url().endsWith('/api/v1/staff/tours') && r.status() === 201);
        await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
        tour = await (await created).json();
        const row = page.locator('#results article').filter({ hasText: title });
        await row.getByRole('button', { name: 'Редактировать', exact: true }).click();
        await page.locator('#fields [name=title]').fill(title + ' изменён');
        await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
        await expect(row.getByRole('heading')).toHaveText(title + ' изменён');
        await row.getByRole('button', { name: 'Выезды', exact: true }).click();
        await page.getByRole('button', { name: 'Добавить выезд', exact: true }).click();
        const date = new Date(Date.now() + 30 * 86400000).toISOString().slice(0, 10);
        await page.locator('#fields [name=starts_on]').fill(date);
        await page.locator('#fields [name=ends_on]').fill(date);
        await page.locator('#fields [name=unit_price_minor]').fill('1990000');
        await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
        await expect(page.locator('#departureRows')).toContainText(/19\s900/);
        await page.locator('#departureRows').getByRole('button', { name: 'Редактировать', exact: true }).click();
        await page.locator('#fields [name=unit_price_minor]').fill('2090000');
        await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
        await expect(page.locator('#departureRows')).toContainText(/20\s900/);
        await expect(page.locator('#editor')).not.toBeVisible();
        await page.locator('#closeDepartures').click();
        await page.getByRole('link', { name: 'Клиенты', exact: true }).click();
        await page.locator('#filters [name=q]').fill(email);
        const filteredClients = page.waitForResponse(response => {
            const url = new URL(response.url());
            return url.pathname === '/api/v1/staff/clients' && url.searchParams.get('q') === email && response.status() === 200;
        });
        await page.locator('#filters').getByRole('button', { name: 'Найти', exact: true }).click();
        await filteredClients;
        const clientRow = page.locator('#results article').filter({ hasText: email });
        const editClient = clientRow.getByRole('button', { name: 'Редактировать клиента', exact: true });
        await expect(page.locator('#results article')).toHaveCount(1);
        await editClient.click();
        await expect(page.locator('#fields [name=role]')).toHaveCount(0);
        await page.locator('#fields [name=full_name]').fill('Изменённый клиент');
        await page.locator('#fields [name=phone]').fill('+7 900 000-00-00');
        await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
        await expect(page.getByRole('heading', { name: 'Изменённый клиент', exact: true })).toBeVisible();
        expect((await (await client.request.get('/api/v1/me')).json()).phone).toBe('+7 900 000-00-00');
        await editClient.click();
        await page.locator('#fields [name=is_active]').uncheck();
        page.once('dialog', dialog => dialog.accept());
        await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
        await expect(page.locator('#results')).toContainText('Заблокирован');
        expect((await client.request.get('/api/v1/me')).status()).toBe(401);
        await editClient.click();
        await page.locator('#fields [name=is_active]').check();
        page.once('dialog', dialog => dialog.accept());
        await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
        await expect(page.locator('#results')).not.toContainText('Заблокирован');
    } finally {
        const token = (await (await admin.request.get('/api/v1/csrf')).json()).csrf_token;
        expect((await admin.request.post('/api/v1/auth/login', { data: { email: 'admin@synthetic.test', password: process.env.BROWSER_PASSWORD }, headers: { Origin: origin, 'X-CSRF-Token': token } })).status()).toBe(200);
        const csrf = (await (await admin.request.get('/api/v1/csrf')).json()).csrf_token;
        const headers = { Origin: origin, 'X-CSRF-Token': csrf };
        if (tour) expect((await admin.request.post(`/api/v1/admin/tours/${tour.id}/archive`, { headers })).status()).toBe(204);
        if (account?.id) expect((await admin.request.patch(`/api/v1/staff/clients/${account.id}`, { data: { is_active: true }, headers })).status()).toBe(204);
        await client.close();
        await admin.close();
    }
});

test('ACL-03: administrator creates a staff member in the cabinet', async ({ page, browser }) => {
    await login(page, 'admin');
    await page.goto('/admin?view=users');
    const email = `cabinet-${randomUUID()}@synthetic.test`;
    const password = `Synthetic-${randomUUID()}`;
    let account;
    const staff = await browser.newContext({ baseURL: process.env.BROWSER_BASE_URL });
    try {
        await page.getByRole('button', { name: 'Создать сотрудника', exact: true }).click();
        const editor = page.locator('#editor');
        await editor.getByLabel('Имя сотрудника', { exact: true }).fill('Синтетический сотрудник');
        await editor.getByLabel('Email', { exact: true }).fill(email);
        await editor.locator('input[name=password]').fill(password);
        await editor.getByLabel('Роль', { exact: true }).selectOption('manager');
        let attempts = 0;
        // Учитывает запросы проверяемой операции
        const observe = request => { if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/v1/admin/users') attempts++; };
        page.on('request', observe);
        page.once('dialog', dialog => dialog.dismiss());
        await editor.getByRole('button', { name: 'Сохранить', exact: true }).click();
        await expect(editor).toBeVisible();
        expect(attempts).toBe(0);
        expect(await editor.locator('input[name=password]').inputValue() === password).toBe(true);
        page.once('dialog', dialog => dialog.accept());
        const created = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/admin/users' && response.request().method() === 'POST');
        await editor.getByRole('button', { name: 'Сохранить', exact: true }).click();
        const response = await created;
        expect(response.status()).toBe(201);
        account = await response.json();
        expect(account.role).toBe('manager');
        await expect(editor).not.toBeVisible();
        await expect(page.locator('#filters input[name=q]')).toHaveValue(email);
        await expect(page.locator('#results')).toContainText(email);
        expect(await page.locator('#fields input[name=password]').inputValue()).toBe('');
        expect((await page.locator('body').textContent()).includes(password)).toBe(false);
        const member = await staff.newPage();
        await member.goto('/auth');
        await member.locator('#loginForm').getByLabel('Email', { exact: true }).fill(email);
        await member.locator('#loginForm').getByLabel('Пароль', { exact: true }).fill(password);
        await member.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
        await expect(member).toHaveURL(/\/manager/);
        expect((await staff.request.get('/api/v1/admin/users')).status()).toBe(403);
        page.off('request', observe);
    } finally {
        await staff.close();
        if (account) {
            const token = (await (await page.request.get('/api/v1/csrf')).json()).csrf_token;
            expect((await page.request.patch(`/api/v1/admin/users/${account.id}`, { data: { is_active: false }, headers: { 'X-CSRF-Token': token, Origin: new URL(page.url()).origin } })).status()).toBe(204);
        }
    }
});
// Проверяет ширину содержимого страницы
async function noOverflow(page) {
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1)).toBe(true);
}

test('AT-26: search, return-to login, quote, manager confirm, client cancel and private download', async ({ page, browser }, info) => {
    await page.goto('/tours');
    await page.getByLabel('Куда хотите поехать?', { exact: true }).fill('Казань');
    await page.getByRole('button', { name: 'Найти путешествие', exact: true }).click();
    await expect(page.locator('.tour-card')).toHaveCount(1);
    await expect(page).toHaveURL(/q=/);
    await page.getByRole('link', { name: 'Подробнее', exact: true }).click();
    const tourURL = page.url();
    await page.getByRole('link', { name: 'Войдите, чтобы выбрать пассажиров и отправить заявку', exact: true }).click();
    await credentials(page, 'client');
    await expect(page).toHaveURL(tourURL);
    await page.getByLabel(/Синтетический пассажир Анна/).check();
    await page.getByRole('button', { name: 'Проверить условия и стоимость', exact: true }).click();
    await expect(page.locator('#quoteSection')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Отправить заявку', exact: true })).toBeDisabled();
    await page.getByLabel('Я проверил(а) состав и согласен(на) с указанной стоимостью', { exact: true }).check();
    const created = page.waitForResponse(response => response.url().endsWith('/api/v1/bookings') && response.request().method() === 'POST' && response.status() === 201);
    await page.getByRole('button', { name: 'Отправить заявку', exact: true }).click();
    const booking = await (await created).json();
    expect(booking.status).toBe('pending');
    await expect(page.locator('#bookingStatus')).toContainText('Места подтвердит менеджер');
    const staffContext = await browser.newContext({ baseURL: process.env.BROWSER_BASE_URL || 'http://localhost:18087' });
    try {
        const manager = await staffContext.newPage();
        await login(manager, 'manager');
        const queueRow = manager.locator('#results article').filter({ has: manager.locator(`[data-booking-id="${booking.id}"]`) });
        await expect(queueRow).toContainText('Взрослых: 1, детей: 0');
        await expect(queueRow).toContainText('Демо client (синтетические данные)');
        await manager.locator(`[data-booking-id="${booking.id}"]`).click();
        await manager.locator('#details').getByRole('button', { name: 'Подтвердить', exact: true }).click();
        await expect(manager.locator('#actionStatus')).toHaveText('Статус обновлён');
        await expect(manager.locator('#detailContent')).toContainText('Подтверждена');
    } finally { await staffContext.close(); }
    await page.getByRole('link', { name: 'Открыть мои заявки', exact: true }).click();
    const opener = page.locator(`[data-booking-id="${booking.id}"]`);
    await opener.click();
    await expect(page.locator('#bookingDetails')).toContainText('Подтверждена');
    let cancellationPrompt = '';
    page.once('dialog', async dialog => { cancellationPrompt = dialog.message(); await dialog.accept(); });
    await page.getByRole('button', { name: 'Отменить заявку', exact: true }).click();
    await expect(page.locator('#bookingStatus')).toHaveText('Заявка отменена');
    expect(cancellationPrompt).toContain(booking.tour_title);
    expect(cancellationPrompt).toContain(String(booking.public_number));
    expect(cancellationPrompt).toContain(booking.starts_on);
    await page.locator('#bookingDialog').getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(opener).toBeFocused();
    const state = await page.request.get(`/api/v1/bookings/${booking.id}`);
    expect((await state.json()).events.map(event => event.to_status)).toEqual(['pending', 'confirmed', 'cancelled']);
    const documents = page.locator('#people article').filter({ hasText: 'Синтетический пассажир Анна' }).getByRole('button', { name: 'Документы', exact: true });
    await documents.click();
    const filename = `synthetic-${randomUUID().slice(0, 8)}.png`;
    await page.locator('#documentForm input[type=file]').setInputFiles({ name: filename, mimeType: 'image/png', buffer: await readFile(fixture) });
    const uploaded = page.waitForResponse(response => response.request().method() === 'POST' && /\/passengers\/[^/]+\/documents$/.test(response.url()) && response.status() === 201);
    await page.getByRole('button', { name: 'Загрузить документ', exact: true }).click();
    const document = await (await uploaded).json();
    await expect(page.locator('#documentStatus')).toHaveText('Документ загружен');
    const documentRow = page.locator('#documents article').filter({ hasText: filename });
    const downloaded = page.waitForEvent('download');
    await documentRow.getByRole('button', { name: 'Скачать', exact: true }).click();
    const download = await downloaded;
    expect(download.suggestedFilename()).toBe(filename);
    const destination = info.outputPath('synthetic-download.png');
    await download.saveAs(destination);
    expect(await readFile(destination)).toEqual(await readFile(fixture));
    page.once('dialog', dialog => dialog.accept());
    await documentRow.getByRole('button', { name: 'Удалить документ', exact: true }).click();
    await expect(page.locator('#documentStatus')).toHaveText('Документ удалён');
    await expect(documentRow).toHaveCount(0);
    expect((await page.request.get(`/api/v1/documents/${document.id}/download`)).status()).toBe(404);
    await page.locator('#documentsDialog').getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(documents).toBeFocused();
    await page.setViewportSize({ width: 390, height: 844 });
    await noOverflow(page);
    await page.screenshot({ path: info.outputPath('client-390.jpg'), type: 'jpeg', fullPage: true });
});

test('AT-27: admin nested editor restores focus after save and exposes server field errors', async ({ page }, info) => {
    await login(page, 'admin');
    await expect(page.getByRole('link', { name: 'Пользователи', exact: true })).toBeVisible();
    const tour = page.locator('#results article').filter({ hasText: 'Экскурсионные выходные в Казани' });
    const departures = tour.getByRole('button', { name: 'Выезды', exact: true });
    await departures.click();
    const row = page.locator('#departureRows article').first();
    const edit = row.getByRole('button', { name: 'Редактировать', exact: true });
    await edit.click();
    await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
    await expect(page.locator('#editor')).not.toBeVisible();
    await expect(edit).toBeFocused();
    await page.locator('#departures').getByRole('button', { name: 'Закрыть', exact: true }).click();
    await expect(departures).toBeFocused();
    const editTour = tour.getByRole('button', { name: 'Редактировать', exact: true });
    await editTour.click();
    const title = page.locator('#editForm input[name=title]');
    const original = await title.inputValue();
    await title.fill('X');
    await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
    await expect(title).toHaveAttribute('aria-invalid', 'true');
    await expect(title).toHaveAttribute('aria-describedby', /editForm-title-error/);
    await expect(page.locator('#editForm-title-error')).toBeVisible();
    await expect(title).toBeFocused();
    await title.fill(original);
    await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
    await expect(page.locator('#editor')).not.toBeVisible();
    await expect(editTour).toBeFocused();
    await editTour.click();
    await page.keyboard.press('Escape');
    await expect(editTour).toBeFocused();
    await page.screenshot({ path: info.outputPath('admin-1280.jpg'), type: 'jpeg', fullPage: true });
});

test('AT-27: passenger save, Escape and described validation errors keep keyboard focus', async ({ page }) => {
    await login(page, 'client');
    await page.getByRole('link', { name: 'Мой кабинет', exact: true }).click();
    const edit = page.locator('#people article').filter({ hasText: 'Синтетический пассажир Анна' }).getByRole('button', { name: 'Редактировать', exact: true });
    await edit.click();
    const birth = page.locator('#personForm input[name=birth_date]');
    const original = await birth.inputValue();
    await birth.fill('2099-01-01');
    await page.locator('#personDialog').getByRole('button', { name: 'Сохранить', exact: true }).click();
    await expect(birth).toHaveAttribute('aria-invalid', 'true');
    await expect(birth).toBeFocused();
    await birth.fill(original);
    await page.locator('#personDialog').getByRole('button', { name: 'Сохранить', exact: true }).click();
    await expect(page.locator('#personDialog')).not.toBeVisible();
    await expect(edit).toBeFocused();
    await edit.click();
    await page.keyboard.press('Escape');
    await expect(edit).toBeFocused();
});

test('UI-01/02: responsive catalogue, tour and staff pages, reduced motion and skip navigation', async ({ page }, info) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.goto('/tours');
    await expect(page.locator('.tour-card')).toHaveCount(3);
    const tourURL = await page.getByRole('link', { name: 'Подробнее', exact: true }).first().getAttribute('href');
    for (const width of [360, 390, 768, 1280, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto('/tours');
        await expect(page.locator('.tour-card')).toHaveCount(3);
        await noOverflow(page);
        await page.screenshot({ path: info.outputPath(`catalog-${width}.jpg`), type: 'jpeg', fullPage: true });
        if (width === 390) await page.screenshot({ path: info.outputPath('catalog-390-viewport.jpg'), type: 'jpeg' });
        await page.goto('/auth');
        await expect(page.locator('#loginForm')).toBeVisible();
        await noOverflow(page);
        await page.screenshot({ path: info.outputPath(`auth-${width}.jpg`), type: 'jpeg', fullPage: true });
        await page.goto(tourURL);
        await expect(page.locator('#bookingSection')).toBeVisible();
        await noOverflow(page);
    }
    await login(page, 'client');
    for (const width of [360, 390, 768, 1280, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto('/profile');
        await expect(page.locator('#accountEmail')).toContainText('client@synthetic.test');
        await noOverflow(page);
        await page.screenshot({ path: info.outputPath(`profile-${width}.jpg`), type: 'jpeg', fullPage: true });
    }
    await login(page, 'admin');
    for (const width of [360, 390, 768, 1280, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto('/admin');
        await expect(page.locator('#results article').first()).toBeVisible();
        await noOverflow(page);
        await page.screenshot({ path: info.outputPath(`admin-${width}.jpg`), type: 'jpeg', fullPage: true });
    }
    await login(page, 'manager');
    for (const width of [360, 390, 768, 1280, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto('/manager');
        await expect(page.locator('#status')).not.toHaveText('Загрузка…');
        await noOverflow(page);
        await page.screenshot({ path: info.outputPath(`manager-${width}.jpg`), type: 'jpeg', fullPage: true });
        if (width === 1280) await page.screenshot({ path: info.outputPath('manager-1280-viewport.jpg'), type: 'jpeg' });
    }
    await page.goto('/manager');
    await page.keyboard.press('Tab');
    const skip = page.getByRole('link', { name: 'К содержимому', exact: true });
    await expect(skip).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#main')).toBeFocused();
    await expect(page.getByRole('link', { name: 'Мой профиль', exact: true })).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    expect(await page.evaluate(() => Array.from(document.fonts).some(font => font.family === 'Golos Text' && font.status === 'loaded'))).toBe(true);
});


test('UI-01: failed search keeps URL/filters, clears stale results and can be retried', async ({ page }) => {
    let fail = true;
    await page.route('**/api/v1/tours?**', route => {
        if (fail) { fail = false; return route.abort('failed'); }
        return route.continue();
    });
    await page.goto('/tours?q=' + encodeURIComponent('Казань'));
    await expect(page.locator('#status')).toContainText('Не удалось связаться с сервером');
    await expect(page.locator('.tour-card')).toHaveCount(0);
    await expect(page.getByLabel('Куда хотите поехать?', { exact: true })).toHaveValue('Казань');
    await expect(page).toHaveURL(/q=/);
    await page.getByRole('button', { name: 'Повторить поиск', exact: true }).click();
    await expect(page.locator('.tour-card')).toHaveCount(1);
    await expect(page.getByRole('button', { name: 'Повторить поиск', exact: true })).not.toBeVisible();
    await expect(page.getByRole('button', { name: 'Найти путешествие', exact: true })).toBeFocused();
});


test('UI-01: mobile filter panel preserves URL and moves focus to results', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/tours');
    await expect(page.locator('.tour-card')).toHaveCount(3);
    await expect(page.locator('#filterPanel')).not.toHaveAttribute('open');
    await page.locator('#filterSummary').click();
    await page.getByLabel('Куда хотите поехать?', { exact: true }).fill('Казань');
    await page.getByRole('button', { name: 'Найти путешествие', exact: true }).click();
    await expect(page.locator('.tour-card')).toHaveCount(1);
    await expect(page.locator('#filterPanel')).not.toHaveAttribute('open');
    await expect(page.locator('#resultsTitle')).toBeFocused();
    await expect(page).toHaveURL(/q=/);
    await page.locator('#filterSummary').click();
    await expect(page.getByLabel('Куда хотите поехать?', { exact: true })).toHaveValue('Казань');
    await noOverflow(page);
});


test('AT-25: staff catalogue renders title as text and does not invent a zero price', async ({ page }) => {
    await login(page, 'admin');
    const title = 'Синтетический <img src=x onerror=alert(1)> тур ' + randomUUID().slice(0, 8);
    let dialogs = 0;
    page.on('dialog', async dialog => { dialogs++; await dialog.dismiss(); });
    await page.getByRole('button', { name: 'Создать тур', exact: true }).click();
    await page.locator('#editForm input[name=title]').fill(title);
    await page.locator('#editForm textarea[name=description]').fill('Синтетическая проверка безопасного текстового вывода');
    await page.locator('#editForm input[name=country]').fill('Россия');
    const created = page.waitForResponse(response => response.url().endsWith('/api/v1/admin/tours') && response.status() === 201);
    await page.locator('#editor').getByRole('button', { name: 'Сохранить', exact: true }).click();
    const tour = await (await created).json();
    await expect(page.locator('#editor')).not.toBeVisible();
    await page.locator('#filters input[name=q]').fill(title);
    await page.locator('#filters').getByRole('button', { name: 'Найти', exact: true }).click();
    await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible();
    await page.goto('/manager/tours?q=' + encodeURIComponent(title));
    await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible();
    const row = page.locator('#results article').filter({ hasText: title });
    await expect(row).toContainText('Нет выездов по выбранным условиям');
    await expect(row.locator('img')).toHaveCount(0);
    expect(dialogs).toBe(0);
    const csrf = await (await page.request.get('/api/v1/csrf')).json();
    const archive = await page.request.post(`/api/v1/admin/tours/${tour.id}/archive`, { headers: { 'X-CSRF-Token': csrf.csrf_token, Origin: new URL(page.url()).origin } });
    expect(archive.status()).toBe(204);
});


test('UI-15: access changes explain consequences, cancel does not submit, untouched role stays current', async ({ page, browser }) => {
    await login(page, 'admin');
    const origin = new URL(page.url()).origin;
    const target = await browser.newContext({ baseURL: origin });
    try {
        const suffix = randomUUID().slice(0, 8), email = `access-${suffix}@synthetic.test`, name = `Синтетический доступ ${suffix}`;
        let token = (await (await target.request.get('/api/v1/csrf')).json()).csrf_token;
        const headers = { 'X-CSRF-Token': token, Origin: origin };
        expect((await target.request.post('/api/v1/auth/register', { headers, data: { email, full_name: name, password: process.env.BROWSER_PASSWORD } })).status()).toBe(201);
        token = (await (await target.request.get('/api/v1/csrf')).json()).csrf_token;
        expect((await target.request.post('/api/v1/auth/login', { headers: { 'X-CSRF-Token': token, Origin: origin }, data: { email, password: process.env.BROWSER_PASSWORD } })).status()).toBe(200);
        const user = await (await target.request.get('/api/v1/me')).json();
        await page.goto('/admin?view=users&q=' + encodeURIComponent(email));
        const row = page.locator('#results article').filter({ hasText: email });
        const edit = row.getByRole('button', { name: 'Изменить доступ', exact: true });
        await edit.click();
        await page.locator('#editForm select[name=role]').selectOption('manager');
        const patches = [];
        page.on('request', request => { if (request.method() === 'PATCH' && request.url().endsWith('/api/v1/admin/users/' + user.id)) patches.push(request.postDataJSON()); });
        let cancelledMessage = '';
        page.once('dialog', async dialog => { cancelledMessage = dialog.message(); await dialog.dismiss(); });
        await page.locator('#save').click();
        await expect(page.locator('#save')).toBeEnabled();
        await expect(page.locator('#editor')).toBeVisible();
        await expect(page.locator('#editForm select[name=role]')).toHaveValue('manager');
        expect(cancelledMessage).toContain('сессии'); expect(patches).toHaveLength(0);
        page.once('dialog', async dialog => { expect(dialog.message()).toContain(email); await dialog.accept(); });
        await page.locator('#save').click();
        await expect(page.locator('#save')).toBeEnabled();
        await expect(page.locator('#editor')).not.toBeVisible();
        expect(patches.at(-1)).toEqual({ role: 'manager' });
        expect((await target.request.get('/api/v1/me')).status()).toBe(401);
        await edit.click();
        // Другой администратор меняет роль, пока редактор показывает прежнее значение
        const csrf = (await (await page.request.get('/api/v1/csrf')).json()).csrf_token;
        expect((await page.request.patch('/api/v1/admin/users/' + user.id, { headers: { 'X-CSRF-Token': csrf, Origin: origin }, data: { role: 'client' } })).status()).toBe(204);
        await page.locator('#editForm input[name=is_active]').uncheck();
        const beforeCancel = patches.length;
        page.once('dialog', async dialog => { expect(dialog.message()).toContain('войти'); await dialog.dismiss(); });
        await page.locator('#save').click();
        await expect(page.locator('#save')).toBeEnabled();
        await expect(page.locator('#editor')).toBeVisible(); expect(patches).toHaveLength(beforeCancel);
        page.once('dialog', dialog => dialog.accept());
        await page.locator('#save').click();
        await expect(page.locator('#save')).toBeEnabled();
        await expect(page.locator('#editor')).not.toBeVisible();
        expect(patches.at(-1)).toEqual({ is_active: false });
        const accounts = await (await page.request.get('/api/v1/admin/users?q=' + encodeURIComponent(email))).json();
        expect(accounts.items[0].role).toBe('client'); expect(accounts.items[0].is_active).toBe(false);
        await expect(edit).toBeFocused();
    } finally { await target.close(); }
});

test('UI-15: capacity confirmation preserves input on cancel and applies only after consent', async ({ page }) => {
    await login(page, 'admin');
    const tour = page.locator('#results article').filter({ hasText: 'Экскурсионные выходные в Казани' });
    await tour.getByRole('button', { name: 'Выезды', exact: true }).click();
    const row = page.locator('#departureRows article').first();
    await row.getByRole('button', { name: 'Редактировать', exact: true }).click();
    const capacity = page.locator('#editForm input[name=capacity]');
    const original = Number(await capacity.inputValue());
    await capacity.fill(String(original + 1));
    let patches = 0, message = '';
    page.on('request', request => { if (request.method() === 'PATCH' && request.url().includes('/api/v1/admin/departures/')) patches++; });
    page.once('dialog', async dialog => { message = dialog.message(); await dialog.dismiss(); });
    await page.locator('#save').click();
    await expect(page.locator('#save')).toBeEnabled();
    await expect(page.locator('#editor')).toBeVisible();
    await expect(capacity).toHaveValue(String(original + 1));
    expect(patches).toBe(0); expect(message).toContain('Подтверждённые места');
    page.once('dialog', dialog => dialog.accept());
    await page.locator('#save').click();
    await expect(page.locator('#save')).toBeEnabled();
    await expect(page.locator('#editor')).not.toBeVisible();
    expect(patches).toBe(1); await expect(row).toContainText('/' + (original + 1) + ' мест');
    await row.getByRole('button', { name: 'Редактировать', exact: true }).click();
    await capacity.fill(String(original));
    page.once('dialog', dialog => dialog.accept());
    await page.locator('#save').click();
    await expect(page.locator('#save')).toBeEnabled();
    await expect(page.locator('#editor')).not.toBeVisible();
    await expect(row).toContainText('/' + original + ' мест');
});

test('AT-03: password form validates, rotates sessions and accepts only the new password', async ({ page, browser }) => {
    const email = `password-${randomUUID().slice(0, 8)}@synthetic.test`;
    const original = `Synthetic-old-${randomUUID()}`, replacement = `Synthetic-new-${randomUUID()}`;
    let other;
    try {
        await page.goto('/auth');
        await page.getByRole('button', { name: 'Регистрация', exact: true }).click();
        const register = page.locator('#registerForm');
        await register.getByLabel('Полное имя', { exact: true }).fill('Синтетическая смена пароля');
        await register.getByLabel('Email', { exact: true }).fill(email);
        await register.getByLabel('Пароль', { exact: true }).fill(original);
        await register.getByRole('button', { name: 'Зарегистрироваться', exact: true }).click();
        await expect(page.locator('#loginStatus')).toContainText('Кабинет создан');
        const loginForm = page.locator('#loginForm');
        await expect(loginForm.getByLabel('Email', { exact: true })).toHaveValue(email);
        await loginForm.getByLabel('Пароль', { exact: true }).fill(original);
        await loginForm.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
        await expect(page).not.toHaveURL(/\/auth(?:\?|$)/);
        await page.goto('/profile');
        await expect(page.locator('#accountEmail')).toContainText(email);
        const origin = new URL(page.url()).origin;
        other = await browser.newContext({ baseURL: origin });
        const token = (await (await other.request.get('/api/v1/csrf')).json()).csrf_token;
        expect((await other.request.post('/api/v1/auth/login', { headers: { 'X-CSRF-Token': token, Origin: origin }, data: { email, password: original } })).status()).toBe(200);
        const form = page.locator('#passwordForm'), current = form.locator('input[name=current_password]'), next = form.locator('input[name=new_password]'), confirmation = form.locator('input[name=confirmation]');
        let passwordRequests = 0;
        page.on('request', request => { if (request.method() === 'POST' && request.url().endsWith('/api/v1/me/password')) passwordRequests++; });
        await current.fill(original); await next.fill(replacement); await confirmation.fill(original);
        await form.getByRole('button', { name: 'Изменить пароль', exact: true }).click();
        await expect(confirmation).toBeFocused();
        await expect(confirmation).toHaveAttribute('aria-invalid', 'true');
        expect(passwordRequests).toBe(0);
        expect(await next.evaluate(node => node.value.length > 0)).toBe(true);
        await confirmation.fill(replacement); await current.fill('Synthetic-wrong-current');
        const rejected = page.waitForResponse(response => response.url().endsWith('/api/v1/me/password') && response.status() === 422);
        await form.getByRole('button', { name: 'Изменить пароль', exact: true }).click(); await rejected;
        await expect(current).toBeFocused(); await expect(current).toHaveAttribute('aria-invalid', 'true');
        await expect(page.locator('#passwordStatus')).toContainText('Проверьте текущий пароль');
        expect((await other.request.get('/api/v1/me')).status()).toBe(200);
        await current.fill(original);
        await form.getByRole('button', { name: 'Изменить пароль', exact: true }).click();
        await expect(page.locator('#passwordStatus')).toContainText('Пароль изменён');
        for (const field of [current, next, confirmation]) expect(await field.evaluate(node => node.value.length === 0)).toBe(true);
        expect(passwordRequests).toBe(2);
        expect((await other.request.get('/api/v1/me')).status()).toBe(401);
        expect((await page.request.get('/api/v1/me')).status()).toBe(200);
        await page.locator('#profileForm').getByLabel('Телефон', { exact: true }).fill('+70000000000');
        await page.getByRole('button', { name: 'Сохранить профиль', exact: true }).click();
        await expect(page.locator('#profileStatus')).toContainText('Профиль сохранён');
        await page.locator('[data-logout]').click(); await expect(page).toHaveURL(origin + '/');
        await page.goto('/auth');
        await loginForm.getByLabel('Email', { exact: true }).fill(email);
        await loginForm.getByLabel('Пароль', { exact: true }).fill(original);
        await loginForm.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
        await expect(page.locator('#loginStatus')).toContainText('Неверный email или пароль');
        await expect(loginForm.getByLabel('Email', { exact: true })).toHaveValue(email);
        await loginForm.getByLabel('Пароль', { exact: true }).fill(replacement);
        await loginForm.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
        await expect(page).not.toHaveURL(/\/auth(?:\?|$)/);
        await page.goto('/profile'); await expect(page.locator('#accountEmail')).toContainText(email);
    } finally {
        await page.locator('input[type=password],input[autocomplete$="-password"]').evaluateAll(inputs => inputs.forEach(input => { input.value = ''; })).catch(() => { });
        await other?.close();
    }
});

test('UI-12: password visibility is keyboard accessible and does not submit either form', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/auth');
    let submissions = 0;
    page.on('request', request => { if (request.method() === 'POST' && /\/api\/v1\/auth\/(login|register)$/.test(request.url())) submissions++; });
    for (const name of ['login', 'register']) {
        if (name === 'register') await page.getByRole('button', { name: 'Регистрация', exact: true }).click();
        const form = page.locator('#' + name + 'Form'), input = form.locator('input[name=password]');
        const show = form.getByRole('button', { name: 'Показать пароль', exact: true });
        await expect(show).toBeVisible(); await expect(show).toHaveAttribute('type', 'button');
        await expect(show).toHaveAttribute('aria-controls', await input.getAttribute('id'));
        await input.fill('Synthetic-visibility'); await show.focus(); await page.keyboard.press('Space');
        await expect(input).toHaveAttribute('type', 'text');
        const hide = form.getByRole('button', { name: 'Скрыть пароль', exact: true });
        await expect(hide).toBeFocused(); await expect(hide).toHaveAttribute('aria-pressed', 'true');
        expect(await form.evaluate(node => new FormData(node).get('password') === 'Synthetic-visibility')).toBe(true);
        await page.keyboard.press('Space'); await expect(input).toHaveAttribute('type', 'password');
        await expect(form.getByRole('button', { name: 'Показать пароль', exact: true })).toHaveAttribute('aria-pressed', 'false');
        await input.fill(''); await noOverflow(page);
    }
    expect(submissions).toBe(0);
});

test('UI-12: network failure and 429 show different guidance and preserve email', async ({ page }) => {
    await page.goto('/auth');
    const form = page.locator('#loginForm'), email = 'network-check@synthetic.test';
    await form.getByLabel('Email', { exact: true }).fill(email);
    await form.getByLabel('Пароль', { exact: true }).fill('Synthetic-network-password');
    let mode = 'network';
    await page.route('**/api/v1/auth/login', route => mode === 'network' ? route.abort('failed') : route.fulfill({ status: 429, headers: { 'Content-Type': 'application/json', 'Retry-After': '37' }, body: JSON.stringify({ error: { code: 'rate_limited', message: 'Слишком много попыток. Попробуйте позже.', fields: null, request_id: 'synthetic-ui12' } }) }));
    await form.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
    await expect(page.locator('#loginStatus')).toContainText('Не удалось связаться с сервером');
    await expect(form.getByLabel('Email', { exact: true })).toHaveValue(email);
    mode = 'limited';
    await form.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
    await expect(page.locator('#loginStatus')).toContainText('37');
    await expect(form.getByLabel('Email', { exact: true })).toHaveValue(email);
    await expect(form.getByRole('button', { name: 'Войти в кабинет', exact: true })).toBeEnabled();
    await form.getByLabel('Пароль', { exact: true }).fill('');
});

test('UI-10: catalogue hero, sidebar, card type and matching departure are real', async ({ page }) => {
    await page.goto('/tours');
    const photo = page.locator('.catalog-hero img');
    await expect(photo).toBeVisible();
    await expect(page.locator('#activeFilters')).not.toBeVisible();
    expect(await photo.evaluate(node => node.complete && node.naturalWidth > 0)).toBe(true);
    await expect(page.locator('.tour-card')).toHaveCount(3);
    for (const width of [1280, 1440, 768, 390]) {
        await page.setViewportSize({ width, height: 900 });
        const layout = await page.locator('#filterPanel').evaluate(node => ({ filter: node.getBoundingClientRect().toJSON(), results: document.querySelector('[aria-labelledby=resultsTitle]').getBoundingClientRect().toJSON() }));
        if (width >= 1280) expect(layout.filter.right).toBeLessThanOrEqual(layout.results.left);
        const columns = await page.locator('#results').evaluate(node => getComputedStyle(node).gridTemplateColumns.split(' ').length);
        expect(columns).toBe(width >= 1280 ? 3 : width === 768 ? 2 : 1);
        await noOverflow(page);
    }
    await page.setViewportSize({ width: 1280, height: 900 });
    const data = await (await page.request.get('/api/v1/tours')).json();
    for (const tour of data.items) {
        const card = page.locator('.tour-card').filter({ has: page.getByRole('heading', { name: tour.title, exact: true }) });
        await expect(card).toContainText({ beach: 'Пляжный отдых', excursion: 'Экскурсии', ski: 'Горные лыжи' }[tour.tour_type]);
        await expect(card.locator('time')).toHaveAttribute('datetime', tour.next_departure_on);
        await expect(card).toContainText('Ближайший выезд');
    }
    const kazan = data.items.find(tour => tour.tour_type === 'excursion');
    const departures = await (await page.request.get(`/api/v1/tours/${kazan.id}/departures`)).json();
    const end = departures.items[0].ends_on;
    await page.goto('/tours?type=excursion&min_price_minor=1000&sort=price_asc');
    await page.setViewportSize({ width: 390, height: 844 });
    const quick = page.locator('#heroSearch');
    await quick.getByLabel('Куда поедем?', { exact: true }).fill('Казань');
    await quick.getByLabel('Начало поездки от', { exact: true }).fill(kazan.next_departure_on);
    await quick.getByLabel('Окончание поездки до', { exact: true }).fill(end);
    await quick.getByLabel('Участников в поездке', { exact: true }).fill('2');
    await quick.getByRole('button', { name: 'Подобрать выезд', exact: true }).click();
    await expect(page).toHaveURL(/travelers=2/);
    expect(new URL(page.url()).searchParams.get('type')).toBe('excursion');
    expect(new URL(page.url()).searchParams.get('min_price_minor')).toBe('1000');
    await expect(page.locator('#activeFilters')).toContainText('Направление: Казань');
    await expect(page.locator('#activeFilters')).toContainText('Участников: 2');
    await expect(page.locator('.tour-card')).toHaveCount(1);
    await expect(page.locator('#resultsTitle')).toBeFocused();
    await expect(page.locator('#filterPanel')).not.toHaveAttribute('open');
    await expect(page.getByLabel('Куда хотите поехать?', { exact: true })).toHaveValue('Казань');
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.getByLabel('Куда хотите поехать?', { exact: true }).fill('');
    await page.getByRole('button', { name: 'Найти путешествие', exact: true }).click();
    await expect(quick.getByLabel('Куда поедем?', { exact: true })).toHaveValue('');
    await page.goBack();
    await expect(quick.getByLabel('Куда поедем?', { exact: true })).toHaveValue('Казань');
    await expect(quick.getByLabel('Начало поездки от', { exact: true })).toHaveValue(kazan.next_departure_on);
    await expect(quick.getByLabel('Окончание поездки до', { exact: true })).toHaveValue(end);
    await page.getByRole('button', { name: 'Сбросить', exact: true }).click();
    await expect(quick.getByLabel('Куда поедем?', { exact: true })).toHaveValue('');
    await expect(quick.getByLabel('Начало поездки от', { exact: true })).toHaveValue('');
    await expect(quick.getByLabel('Окончание поездки до', { exact: true })).toHaveValue('');
    await expect(page.locator('#activeFilters')).not.toBeVisible();
    await expect(page.locator('.tour-card')).toHaveCount(3);
});
