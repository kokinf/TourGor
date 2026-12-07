import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
const css = readFileSync(new URL('../css/tokens.css', import.meta.url), 'utf8');
// Читает значение цветового токена
function token(name) { const found = css.match(new RegExp(`--${name}:\\s*(#[0-9a-f]{6})`, 'i')); assert.ok(found, `missing ${name}`); return found[1]; }
// Вычисляет относительную яркость цвета
function luminance(hex) { return [.2126, .7152, .0722].reduce((sum, weight, i) => { const channel = parseInt(hex.slice(1 + i * 2, 3 + i * 2), 16) / 255; return sum + weight * (channel <= .04045 ? channel / 12.92 : ((channel + .055) / 1.055) ** 2.4); }, 0); }
// Вычисляет контраст двух цветов
function contrast(a, b) { const x = luminance(a), y = luminance(b); return (Math.max(x, y) + .05) / (Math.min(x, y) + .05); }
test('design tokens provide AA text and control boundary contrast', () => {
    for (const name of ['text', 'muted', 'error']) for (const surface of ['surface', 'background']) assert.ok(contrast(token(name), token(surface)) >= 4.5, `${name} on ${surface}`);
    assert.ok(contrast('#FFFFFF', token('primary')) >= 4.5, 'button text');
    for (const surface of ['surface', 'background']) assert.ok(contrast(token('control-border'), token(surface)) >= 3, `control boundary on ${surface}`);
});
