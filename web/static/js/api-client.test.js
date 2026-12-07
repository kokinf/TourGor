import test from 'node:test';
import assert from 'node:assert/strict';
import { apiFetch } from './api-client.js';
import { request } from './ui.js';

test('UI request reports safe localized network and malformed response errors', async t => {
    globalThis.location = { origin: 'http://localhost:8080' };
    t.after(() => { delete globalThis.location; });
    const fetch = t.mock.method(globalThis, 'fetch', async () => { throw new Error('transport-secret-marker'); });
    await assert.rejects(request('/api/v1/tours'), error => error.message === 'Не удалось связаться с сервером. Повторите попытку.');
    fetch.mock.mockImplementation(async () => new Response('<private-proxy-marker>', {status:502}));
    await assert.rejects(request('/api/v1/tours'), error => error.status === 502 && error.message === 'Не удалось обработать ответ сервера. Повторите запрос.');
});

test('API client protects mutations, shares concurrent CSRF fetch and refreshes after rotation', async t => {
    globalThis.location = { origin: 'http://localhost:8080' };
    t.after(() => { delete globalThis.location; });
    const calls = [];
    let tokens = 0;
    t.mock.method(globalThis, 'fetch', async (path, options) => {
        calls.push({ path, options });
        if (path === '/api/v1/csrf') return Response.json({ csrf_token: String(++tokens).repeat(43) });
        return Response.json({ success: true });
    });
    await apiFetch('/read');
    assert.equal(tokens, 0);
    await Promise.all([
        apiFetch('/first', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' }),
        apiFetch('/second', { method: 'DELETE' })
    ]);
    assert.equal(tokens, 1);
    for (const { options } of calls.filter(call => ['/first', '/second'].includes(call.path))) {
        assert.equal(options.headers.get('X-CSRF-Token'), '1'.repeat(43));
        assert.equal(options.credentials, 'same-origin');
    }
    const data = new FormData();
    data.set('file', new Blob(['synthetic']), 'synthetic.txt');
    await apiFetch('/upload', { method: 'POST', body: data });
    assert.equal(tokens, 2);
    const upload = calls.at(-1).options;
    assert.equal(upload.body, data);
    assert.equal(upload.headers.has('Content-Type'), false);
    assert.equal(upload.headers.get('X-CSRF-Token'), '2'.repeat(43));
});

test('API client does not send CSRF to another origin or retry mutations', async t => {
    globalThis.location = { origin: 'http://localhost:8080' };
    t.after(() => { delete globalThis.location; });
    let calls = 0;
    t.mock.method(globalThis, 'fetch', async path => {
        calls++;
        return path === '/api/v1/csrf'
            ? Response.json({ csrf_token: 'a'.repeat(43) })
            : Response.json({ error: { code: 'csrf_invalid' } }, { status: 403 });
    });
    await assert.rejects(apiFetch('https://evil.test/', { method: 'POST' }));
    assert.equal(calls, 0);
    const response = await apiFetch('/change', { method: 'POST' });
    assert.equal(response.status, 403);
    assert.equal(calls, 2);
});
