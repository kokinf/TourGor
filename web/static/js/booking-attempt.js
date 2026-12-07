// Сохраняет ключ повторной отправки для неизменного состава
export function attemptFor(previous, payload, makeKey = () => crypto.randomUUID()) {
    const canonical = JSON.stringify({ ...payload, passenger_ids: [...payload.passenger_ids].sort() });
    return previous?.canonical === canonical ? previous : { canonical, key: makeKey(), payload: JSON.parse(canonical) };
}
