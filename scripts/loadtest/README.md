# Load fixture and generator

The fixture is isolated in configs/compose.load.yml, database tourgor_load.
App: CPU set 0, quota 1 CPU, memory 1 GiB. PostgreSQL: CPU set 1, quota 1 CPU,
memory 3 GiB. Generator: separate container on CPU set 2, quota 1 CPU,512MiB.
Docker Desktop VM currently exposes 16 CPUs/~7.57GiB; physical host is shared.
Resource limits and CPU sets are recorded from actual Docker inspect output,
not inferred only from YAML. No bare-metal or separate physical machine is claimed.

seed.sql runs only in dedicated tourgor_load with one synthetic manager and
empty product tables. Create that manager using manage create-staff with
LOAD_PASSWORD via stdin, then feed seed.sql to psql -v ON_ERROR_STOP=1.
The script creates1000 tours / 5000 departures / 10000 bookings, 200 synthetic client/
passenger pairs and 17500 events; counters are derived from confirmed bookings.
It copies the explicitly generated fixture credential as dev seed does;
this database must never contain real users or be published.

Build generator with Go version from go.mod, GOOS=linux CGO_ENABLED=0:
go build -o build/loadtest ./scripts/loadtest

Start the fixture from a new project/volume with synthetic DB_PASSWORD and
TOURGOR_LOAD_IMAGE; never remove a real volume to prepare it. Generator reads
LOAD_BASE_URL=http://app:8080 and LOAD_PASSWORD from environment. Secrets must
not be written to command arguments, console, manifests or Git. Bind its Linux
binary read-only and an ignored results parent to /results; output directory
must be new to avoid silently replacing a measurement.

Default flags: -duration 5m -warmup 30s -clients 20 -out /results/measured.
Use spaces between flag/value when executing. Twenty closed-loop workers are
equally split: 10 catalog and 10 staff queue; four fixed request cases per route
exercise sorting, paging, type, text/date/price/traveler filters. Authentication
is completed before warmup and measurement. There are no downloads or writes
in the measured phase. This is a declared mixed 20-client workload, not 20
clients per endpoint separately. requests.jsonl stores request IDs/status,
case index, client duration and safe failure class. No cookie/CSRF/password.

## Output

The generator writes request IDs, response statuses and timings to `requests.jsonl` in its output directory. Cookie, CSRF token and password are excluded from this output. Keep generated files outside Git.

To summarize a run using the application's private request logs:

```text
python scripts/loadtest/analyze.py run/loadtest/measured run/loadtest/server-logs/tourgor-YYYY-MM-DD.jsonl
```

The analyzer matches request IDs to server durations and produces per-endpoint statistics. Supply the actual resource configuration and fixture counts alongside the generated output.
