let csrfRequest;

// Получает актуальный токен защиты запросов
async function csrfToken() {
    if (!csrfRequest) {
        csrfRequest = (async () => {
            const response = await fetch('/api/v1/csrf', {
                credentials: 'same-origin', headers: { Accept: 'application/json' }, cache: 'no-store'
            });
            const data = await response.json();
            if (!response.ok || typeof data.csrf_token !== 'string') {
                throw new Error(data.error?.message || 'Не удалось подготовить защищённый запрос');
            }
            return data.csrf_token;
        })().finally(() => { csrfRequest = undefined; });
    }
    return csrfRequest;
}

// Перед изменением получаем актуальный токен после смены сессии или работы в другой вкладке
export async function apiFetch(path, options = {}) {
    const url = new URL(path, location.origin);
    if (url.origin !== location.origin) throw new Error('Допустимы только запросы к этому сайту');
    const headers = new Headers(options.headers);
    headers.set('Accept', 'application/json');
    const method = (options.method || 'GET').toUpperCase();
    if (!['GET', 'HEAD', 'OPTIONS'].includes(method)) headers.set('X-CSRF-Token', await csrfToken());
    return fetch(path, { ...options, method, headers, credentials: 'same-origin' });
}

if (typeof document !== 'undefined') {
    document.addEventListener('click', async event => {
        const button = event.target.closest('[data-logout]');
        if (!button || button.disabled) return;
        event.preventDefault();
        button.disabled = true;
        try {
            const response = await apiFetch('/api/v1/auth/logout', { method: 'POST' });
            if (response.ok || response.status === 401) location.assign('/');
            else throw new Error((await response.json()).error?.message || 'Не удалось выйти');
        } catch (error) {
            let status = document.getElementById('sessionStatus');
            if (!status) {
                status = document.createElement('p');
                status.id = 'sessionStatus';
                status.setAttribute('role', 'alert');
                button.after(status);
            }
            status.textContent = error.message;
            button.disabled = false;
        }
    });
}
