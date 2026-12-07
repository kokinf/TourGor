import { test, expect } from '@playwright/test';
import { randomUUID } from 'node:crypto';

test('AT-25/UI-16: stored HTML and maximum Russian text stay inert and fit all screens', async ({ page, browser, baseURL }, info) => {
    const origin = new URL(baseURL).origin, suffix = randomUUID().slice(0, 8);
    const payload = '<img src=x onerror=alert(1)>';
    // Создаёт строку предельной длины для проверки интерфейса
    const full = (prefix, length) => prefix.padEnd(length, 'Ж');
    const name = full('Синтетический ' + payload + ' ', 120), passengerName = full('Пассажир ' + payload + ' ', 120);
    const title = full(`Контент ${suffix} ${payload} `, 200), description = full('Описание <svg onload=alert(2)> ', 20000);
    const country = full('Россия ', 200), citizenship = full('Гражданство ' + payload + ' ', 80), line = full('Услуга ' + payload + ' ', 500), reason = full('Причина ' + payload + ' ', 500);
    const client = await browser.newContext({ baseURL }), staff = await browser.newContext({ baseURL });
    const anomalies = [];
    let tour;
    // Отправляет проверочное изменение через API
    async function mutate(context, method, path, data, status) {
        const token = (await (await context.request.get('/api/v1/csrf')).json()).csrf_token;
        const response = await context.request[method](path, { headers: { Origin: origin, 'X-CSRF-Token': token }, data });
        expect(response.status()).toBe(status);
        return status === 204 ? null : response.json();
    }
    // Собирает ошибки страницы для проверки
    function watch(target) {
        target.on('dialog', async dialog => { anomalies.push('Unexpected ' + dialog.type()); await dialog.dismiss(); });
        target.on('pageerror', () => anomalies.push('Unhandled application error'));
        target.on('console', message => { if (/Content Security Policy|Refused to (execute|load)/i.test(message.text())) anomalies.push('CSP violation'); });
    }
    // Проверяет отсутствие горизонтального переполнения
    async function fits(target, label) {
        for (const width of [360, 390, 768, 1280, 1440]) {
            await target.setViewportSize({ width, height: 900 });
            const size = await target.evaluate(() => ({ width: document.documentElement.clientWidth, scrollWidth: document.documentElement.scrollWidth }));
            expect(size.scrollWidth, `${label} at ${width}px`).toBeLessThanOrEqual(size.width + 1);
            if (width === 390) await target.screenshot({ path: info.outputPath(`content-${label}-390.jpg`), type: 'jpeg' });
        }
    }
    try {
        watch(page);
        await page.goto('/auth');
        await page.locator('#loginForm').getByLabel('Email', { exact: true }).fill('admin@synthetic.test');
        await page.locator('#loginForm').getByLabel('Пароль', { exact: true }).fill(process.env.BROWSER_PASSWORD);
        await page.getByRole('button', { name: 'Войти в кабинет', exact: true }).click();
        await expect(page).not.toHaveURL(/\/auth(?:\?|$)/);
        tour = await mutate(page.context(), 'post', '/api/v1/admin/tours', { title, description, country, city: full('Город ', 120), tour_type: 'excursion', image_url: '', included: [line], excluded: [line], is_active: true }, 201);
        const date = new Date(Date.now() + 10 * 86400000).toISOString().slice(0, 10);
        const departure = await mutate(page.context(), 'post', '/api/v1/admin/departures', { tour_id: tour.id, starts_on: date, ends_on: date, capacity: 2, unit_price_minor: 12345, is_active: true }, 201);
        const email = `content-${suffix}@synthetic.test`;
        await mutate(client, 'post', '/api/v1/auth/register', { email, full_name: name, password: process.env.BROWSER_PASSWORD }, 201);
        await mutate(client, 'post', '/api/v1/auth/login', { email, password: process.env.BROWSER_PASSWORD }, 200);
        await mutate(client, 'patch', '/api/v1/me', { phone: '+7' + '9'.repeat(38) }, 200);
        const passenger = await mutate(client, 'post', '/api/v1/passengers', { full_name: passengerName, birth_date: '2000-01-01', citizenship }, 201);
        const customer = await client.newPage(); watch(customer);
        await customer.goto('/tours?q=' + suffix);
        await expect(customer.locator('.tour-card')).toHaveCount(1);
        await expect(customer.getByRole('heading', { name: title, exact: true })).toBeVisible();
        await expect(customer.locator('.card-content img,.card-content svg,.card-content script')).toHaveCount(0);
        await fits(customer, 'catalog');
        await customer.goto('/tour/' + tour.id);
        await expect(customer.locator('#title')).toHaveText(title);
        expect(await customer.locator('#description').evaluate((node, value) => node.textContent === value, description)).toBe(true);
        for (const id of ['included', 'excluded']) await expect(customer.locator('#' + id + ' li')).toHaveText(line);
        await expect(customer.locator('#title img,#description svg,#description script,#included img,#excluded img')).toHaveCount(0);
        await fits(customer, 'tour');
        await customer.setViewportSize({ width: 390, height: 900 });
        await customer.locator('#included').scrollIntoViewIfNeeded();
        await customer.screenshot({ path: info.outputPath('content-tour-list-390.jpg'), type: 'jpeg' });
        await customer.goto('/profile');
        await expect(customer.locator('#profileForm input[name=full_name]')).toHaveValue(name);
        await expect(customer.getByRole('heading', { name: passengerName, exact: true })).toBeVisible();
        await expect(customer.locator('#people img,#people svg,#people script')).toHaveCount(0);
        await fits(customer, 'profile');
        const selection = { departure_id: departure.id, adults: 1, children: 0, passenger_ids: [passenger.id] };
        const quote = await mutate(client, 'post', '/api/v1/booking-quotes', selection, 201);
        const token = (await (await client.request.get('/api/v1/csrf')).json()).csrf_token;
        const created = await client.request.post('/api/v1/bookings', { headers: { Origin: origin, 'X-CSRF-Token': token, 'Idempotency-Key': randomUUID() }, data: { ...selection, quote_id: quote.id, accepted: true } });
        expect(created.status()).toBe(201); const booking = await created.json();
        await mutate(staff, 'post', '/api/v1/auth/login', { email: 'manager@synthetic.test', password: process.env.BROWSER_PASSWORD }, 200);
        const manager = await staff.newPage(); watch(manager);
        await manager.goto('/manager?q=' + booking.public_number);
        const opener = manager.locator(`[data-booking-id="${booking.id}"]`);
        await expect(opener).toBeVisible(); await fits(manager, 'queue');
        await opener.click();
        await expect(manager.locator('#detailContent')).toContainText(name);
        await expect(manager.locator('#detailContent')).toContainText(passengerName);
        await expect(manager.locator('#detailContent img,#detailContent svg,#detailContent script')).toHaveCount(0);
        await manager.locator('#action textarea[name=reason]').fill(reason);
        await manager.getByRole('button', { name: 'Отклонить', exact: true }).click();
        await expect(manager.locator('#actionStatus')).toHaveText('Статус обновлён');
        await expect(manager.locator('#detailContent')).toContainText(reason);
        await fits(manager, 'queue-dialog');
        await customer.goto('/profile');
        await customer.locator(`[data-booking-id="${booking.id}"]`).click();
        await expect(customer.locator('#bookingDetails')).toContainText(reason);
        await expect(customer.locator('#bookingDetails img,#bookingDetails svg,#bookingDetails script')).toHaveCount(0);
        await fits(customer, 'booking-dialog');
        await page.goto('/admin?view=users&q=' + encodeURIComponent(email));
        await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
        await expect(page.locator('#results img,#results svg,#results script')).toHaveCount(0);
        await fits(page, 'admin-users');
        expect(anomalies).toEqual([]);
    } finally {
        if (tour) await mutate(page.context(), 'post', `/api/v1/admin/tours/${tour.id}/archive`, undefined, 204);
        await page.locator('input[type=password],input[autocomplete$="-password"]').evaluateAll(inputs => inputs.forEach(input => { input.value = ''; })).catch(() => { });
        await client.close(); await staff.close();
    }
});
