"""Join measured request IDs to private request logs; no timing guessed from HTTP."""
import json
import math
import sys
from datetime import datetime
from pathlib import Path


def timing(values):
    ordered = sorted(values)
    if not ordered:
        raise ValueError('no measured server samples')
    return {'samples': len(ordered), 'p95_ms': ordered[math.ceil(.95 * len(ordered)) - 1] / 1e6,
            'max_ms': ordered[-1] / 1e6, 'mean_ms': sum(ordered) / len(ordered) / 1e6}


def analyze(directory, logs):
    directory = Path(directory)
    client = json.loads((directory / 'client-summary.json').read_text(encoding='utf-8'))
    metadata = json.loads((directory.parent / 'environment.json').read_text(encoding='utf-8-sig'))
    expected = {}
    failures = 0
    for line in (directory / 'requests.jsonl').read_text(encoding='utf-8').splitlines():
        item = json.loads(line)
        failures += bool(item.get('failure'))
        key = item['request_id']
        if not key or key in expected:
            raise ValueError('missing or duplicate measured request ID')
        expected[key] = item
    durations = {}
    errors = {}
    matched = set()
    for path in logs:
        with open(path, encoding='utf-8') as stream:
            for line in stream:
                item = json.loads(line)
                key = item.get('request_id')
                if key not in expected:
                    continue
                if key in matched:
                    raise ValueError('duplicate server request ID')
                measured = expected[key]
                if item.get('route') != measured['route'] or item.get('status') != measured['status']:
                    raise ValueError('server/client request mapping differs')
                elapsed = item.get('duration')
                if not isinstance(elapsed, int) or elapsed < 0:
                    raise ValueError('server log has no duration in nanoseconds')
                matched.add(key)
                route = item['route']
                durations.setdefault(route, []).append(elapsed)
                errors[route] = errors.get(route, 0) + (item['status'] >= 500)
    routes = {route: dict(timing(values), server_errors=errors[route], server_error_rate=errors[route] / len(values))
              for route, values in durations.items()}
    counts = metadata['counts']
    actual_elapsed = (datetime.fromisoformat(client['completed_at']) - datetime.fromisoformat(client['started_at'])).total_seconds()
    app, db, generator = (metadata[k] for k in ('app', 'db', 'generator'))
    resources = (app['nano_cpus'] + db['nano_cpus'] >= 2_000_000_000 and
                 app['memory'] + db['memory'] >= 4 * 1024**3 and
                 app['cpuset'] == '0' and db['cpuset'] == '1' and generator['cpuset'] == '2')
    passed = (set(routes) == {'/api/v1/tours', '/api/v1/staff/bookings'} and
              len(matched) == len(expected) and bool(expected) and failures == 0 and
              client['clients'] == 20 and client['duration_seconds'] >= 300 and actual_elapsed >= 300 and client['warmup_seconds'] > 0 and
              all(counts[k] == n for k, n in [('tours', 1000), ('departures', 5000), ('bookings', 10000)]) and
              resources and all(r['p95_ms'] <= 500 and r['server_error_rate'] < .01 for r in routes.values()))
    result = {'passed': passed, 'requirement': 'NFR-02 / AT-32', 'routes': routes,
              'measured_requests': len(expected), 'matched_server_requests': len(matched), 'client_failures': failures,
              'clients': client['clients'], 'duration_seconds': client['duration_seconds'],
              'actual_elapsed_seconds': actual_elapsed,
              'warmup_seconds': client['warmup_seconds'], 'resource_limits_verified': resources,
              'counts': counts, 'app_image_id': app['image_id'], 'source_manifest_sha256': metadata['source_manifest_sha256'],
              'base_commit': metadata['base_commit'], 'working_tree_dirty': metadata['working_tree_dirty'],
              'environment_note': 'Docker Desktop VM on shared physical host; app/db CPU sets 0/1, generator CPU set 2; no physical host isolation claimed'}
    (directory / 'server-summary.json').write_text(json.dumps(result, indent=2, ensure_ascii=False) + '\n', encoding='utf-8')
    return result


if __name__ == '__main__':
    if len(sys.argv) < 3:
        raise SystemExit('usage: analyze.py result-directory server-log.jsonl [more logs]')
    report = analyze(sys.argv[1], sys.argv[2:])
    print(json.dumps(report, indent=2, ensure_ascii=False))
    raise SystemExit(0 if report['passed'] else 1)
