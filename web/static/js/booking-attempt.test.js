import test from 'node:test';
import assert from 'node:assert/strict';
import { attemptFor } from './booking-attempt.js';
import { rublesToMinor } from './ui.js';
test('network retry preserves UUID and canonical participant ordering', () => {
    let calls = 0;
    // Возвращает предсказуемый ключ для проверки повтора
    const key = () => String(++calls); const input = { quote_id: 'q', departure_id: 'd', adults: 2, children: 0, passenger_ids: ['b', 'a'], accepted: true }; const first = attemptFor(undefined, input, key); assert.equal(attemptFor(first, { ...input, passenger_ids: ['a', 'b'] }, key), first); assert.equal(attemptFor(first, { ...input, quote_id: 'new-price' }, key).key, '2'); assert.deepEqual(first.payload.passenger_ids, ['a', 'b']); assert.equal(calls, 2);
});
test('prices convert decimal strings to integer kopecks without float arithmetic', () => { assert.equal(rublesToMinor('123.45'), '12345'); assert.equal(rublesToMinor('0.01'), '1'); assert.equal(rublesToMinor('100000000'), '10000000000'); for (const raw of ['1.234', '-1', '1e3', 'NaN', '100000001']) assert.throws(() => rublesToMinor(raw)); });
