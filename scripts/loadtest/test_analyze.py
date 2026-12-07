import json
import tempfile
import unittest
from pathlib import Path

from analyze import analyze, timing

class PercentileTests(unittest.TestCase):
    def test_nearest_rank(self):
        self.assertEqual(timing([n * 1000000 for n in range(20, 0, -1)])['p95_ms'], 19)
        self.assertEqual(timing([500000000])['p95_ms'], 500)
    def test_missing_samples_are_not_success(self):
        with self.assertRaises(ValueError):
            timing([])


class EvidenceTests(unittest.TestCase):
    def make_evidence(self, root):
        measured = root / 'measured'
        measured.mkdir()
        metadata = {'counts': {'tours': 1000, 'departures': 5000, 'bookings': 10000},
                    'app': {'nano_cpus': 1000000000, 'memory': 1073741824, 'cpuset': '0', 'image_id': 'synthetic'},
                    'db': {'nano_cpus': 1000000000, 'memory': 3221225472, 'cpuset': '1'},
                    'generator': {'cpuset': '2'}, 'source_manifest_sha256': '0' * 64,
                    'base_commit': '0' * 40, 'working_tree_dirty': True}
        (root / 'environment.json').write_text(json.dumps(metadata), encoding='utf-8')
        summary = {'clients': 20, 'duration_seconds': 300, 'warmup_seconds': 30,
                   'started_at': '2026-12-03T00:00:00Z', 'completed_at': '2026-12-03T00:05:00Z'}
        (measured / 'client-summary.json').write_text(json.dumps(summary), encoding='utf-8')
        rows = [{'request_id': str(n), 'route': route, 'status': 200}
                for n, route in enumerate(['/api/v1/tours', '/api/v1/staff/bookings'])]
        (measured / 'requests.jsonl').write_text(''.join(json.dumps(r) + '\n' for r in rows), encoding='utf-8')
        logs = [dict(r, duration=1000000) for r in rows]
        log = root / 'server.jsonl'
        log.write_text(''.join(json.dumps(r) + '\n' for r in logs), encoding='utf-8')
        return measured, log, summary, logs

    def test_short_measurement_is_not_nfr_success(self):
        with tempfile.TemporaryDirectory() as path:
            measured, log, summary, _ = self.make_evidence(Path(path))
            self.assertTrue(analyze(measured, [log])['passed'])
            summary['completed_at'] = '2026-12-03T00:00:01Z'
            (measured / 'client-summary.json').write_text(json.dumps(summary), encoding='utf-8')
            self.assertFalse(analyze(measured, [log])['passed'])

    def test_missing_and_duplicate_server_evidence(self):
        with tempfile.TemporaryDirectory() as path:
            measured, log, _, rows = self.make_evidence(Path(path))
            log.write_text(json.dumps(rows[0]) + '\n', encoding='utf-8')
            self.assertFalse(analyze(measured, [log])['passed'])
            log.write_text((json.dumps(rows[0]) + '\n') * 2, encoding='utf-8')
            with self.assertRaises(ValueError):
                analyze(measured, [log])


if __name__ == '__main__':
    unittest.main()
