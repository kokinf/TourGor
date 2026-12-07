import { apiFetch } from './api-client.js';
export
    // Форматирует целую сумму в рублях
    const money = value => new Intl.NumberFormat('ru-RU', { style: 'currency', currency: 'RUB' }).format(value / 100);
// Создаёт элемент с безопасным текстовым содержимым
export function text(parent, tag, value, className) { const element = document.createElement(tag); element.textContent = value; if (className) element.className = className; parent.append(element); return element; }
// Разбирает ответ API и формирует понятную ошибку
export async function request(path, options) {
    let response;
    try { response = await apiFetch(path, options); }
    catch { throw new Error('Не удалось связаться с сервером. Повторите попытку.'); }
    let data;
    try { data = response.status === 204 ? null : await response.json(); }
    catch {
        const error = new Error('Не удалось обработать ответ сервера. Повторите запрос.');
        error.status = response.status;
        throw error;
    }
    if (!response.ok) {
        const error = new Error(data?.error?.message || 'Не удалось выполнить запрос');
        const wait = Number(response.headers.get('Retry-After'));
        if (response.status === 429 && Number.isFinite(wait) && wait > 0) error.message += ` Повторите через ${Math.ceil(wait)} с.`;
        Object.assign(error, { status: response.status, data });
        throw error;
    }
    return data;
}
// Создаёт изображение с локальной заменой при ошибке
export function image(element, url) { element.addEventListener('error', () => { element.src = '/static/images/tour-placeholder.svg'; }, { once: true }); element.src = url || '/static/images/tour-placeholder.svg'; }
// Преобразует строку рублей в целые копейки
export function rublesToMinor(raw) { if (raw === '') return ''; if (!/^\d+(?:\.\d{1,2})?$/.test(raw)) throw new Error('Цена: положительное число, не более двух знаков после запятой'); const [whole, fraction = ''] = raw.split('.'); const value = BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0')); if (value > 10000000000n) throw new Error('Цена превышает допустимую'); return value.toString(); }
// Проверяет адрес возврата к каталогу
export function catalogReturn(raw) { try { const url = new URL(raw, location.origin); return url.origin === location.origin && ['/', '/tours'].includes(url.pathname) ? url.pathname + url.search : '/tours'; } catch { return '/tours'; } }
// Связывает ошибки с полями и переводит фокус
export function formError(form, error, status) {
    if (form) {
        for (const node of form.querySelectorAll('[data-field-error]')) node.remove();
        for (const input of form.elements) {
            const previous = input.getAttribute('aria-errormessage');
            const descriptions = (input.getAttribute('aria-describedby') || '').split(/\s+/).filter(id => id && id !== previous);
            if (descriptions.length) input.setAttribute('aria-describedby', descriptions.join(' '));
            else input.removeAttribute('aria-describedby');
            input.removeAttribute('aria-invalid');
            input.removeAttribute('aria-errormessage');
        }
        let first;
        for (const [name, message] of Object.entries(error?.data?.error?.fields || {})) {
            const input = form.elements.namedItem(name);
            if (!input?.setAttribute) continue;
            const node = document.createElement('p');
            node.dataset.fieldError = '';
            node.className = 'field-error';
            node.id = `${form.id}-${name}-error`;
            node.textContent = message;
            input.setAttribute('aria-invalid', 'true');
            input.setAttribute('aria-errormessage', node.id);
            input.setAttribute('aria-describedby', [input.getAttribute('aria-describedby'), node.id].filter(Boolean).join(' '));
            input.after(node);
            first ??= input;
        }
        first?.focus();
    }
    if (status) status.textContent = error?.message || '';
}
