# Performance

This page records how Waywatch performs, how it was measured and how to
reproduce the measurements. Every number here was measured on the machine
described below; nothing is extrapolated. Where something was not measured,
the page says so.

The benchmark data is **synthetic**: made-up servers, users and plays
produced by `internal/benchdata` for performance testing only. It is labelled
as synthetic inside the database (a `benchdata.synthetic` settings row), it is
never shipped, and it must not be used as demo or sample data.

## Test machine

| | |
|---|---|
| CPU | AMD Ryzen 9 3950X, 16 cores / 32 threads |
| Memory | 63.9 GiB |
| Disk | Crucial P3 NVMe SSD (CT2000P3PSSD8), NTFS |
| OS | Windows 11 Pro 10.0.26300 (a Windows development machine, not a server) |
| Go | go1.27.5 windows/amd64 |

The machine was shared with other work while measuring, so timings are
noisy. Every benchmark was run 5 times (`-count 5`); the tables give the
median and, where it matters, the spread ((max − min) / median). Treat
differences under about 15% as noise. Memory figures are the Windows working
set of the process (what Task Manager shows as memory); Linux RSS was not
measured. Production deployments usually run on Linux in a container;
nothing here was measured there.

## Datasets

`internal/benchdata` generates a dataset from a seed, so runs are
repeatable. Defaults (`benchdata.DefaultSpec`):

- 5 media servers (Jellyfin, Emby and Silo), 200 users each, about 2.2
  devices per user, 6 libraries per server; a catalogue of 1,500 films, 120
  series and 3,000 music tracks per server
- plays spread over 3 years with growth over time and a daily rhythm (more
  in the evening); user and title popularity follow a Zipf distribution, so a
  few users and titles account for most plays
- playback methods about 65% direct play, 12% direct stream, 23% transcode
  (music mostly direct); outcomes completed, partial, interrupted and stale
- about 4 play events per play (start, pauses, seeks, stalls, stop),
  diagnostic samples for about half of video transcodes, and server health
  checks every 5 minutes for the last 90 days

| Plays | Play events | Users | Devices | Database size | Generation time |
|---:|---:|---:|---:|---:|---:|
| 100,000 | 399,915 | 1,000 | 1,771 | 77.9 MiB before migration 0014, 86.4 MiB with its first three indexes | 6 to 56 s (machine noise) |
| 1,000,000 | 4,000,402 | 1,000 | 1,771 | 717.7 MiB before migration 0014, 818.8 MiB with it | about 1 minute |

A 5 million play dataset was **not measured**; the generator supports it.

Datasets are cached between runs in `WAYWATCH_BENCH_CACHE` (default
`waywatch-bench` under the system temp directory). The cache file name
includes a hash of the migrations, so a dataset generated before a schema
change is not reused. Delete the directory when done; the 1M dataset takes
800 MiB.

## Reproducing

```sh
make bench                         # every benchmark, 100k plays, -count 5
make bench BENCH_PLAYS=1000000     # same against 1M plays
make bench BENCH=BenchmarkSummary  # a subset (a -bench regular expression)
make loadtest                      # load test against a 1M play database
make loadtest LOADTEST_ARGS="-servers 50 -sessions 10 -clients 8 -sse 20 -duration 3m"
```

Without make (the Windows machine above has none):

```sh
WAYWATCH_BENCH_PLAYS=1000000 go test -p 1 -run '^$' -bench . -benchmem -count 5 ./internal/analytics/
go run ./scripts/benchgen -out bench-results/synthetic-1m.db -plays 1000000
go run ./scripts/loadtest -db bench-results/synthetic-1m.db -servers 50 -sessions 10 -clients 8 -sse 20 -duration 3m -out bench-results/lt.json
```

Benchmarks only run with `-bench`; a normal `go test ./...` compiles them but
does not run them. CI runs every benchmark once against a 2,000 play dataset
(`-benchtime 1x`) so they keep compiling and working; it does not compare
timings, because shared CI runners are too noisy for a timing gate.

### What the benchmarks cover

| Area | Benchmarks |
|---|---|
| Session state machine | `internal/sessions` `BenchmarkMachineObserve` (1 to 500 sessions) |
| Persisting a poll | `internal/sessions` `BenchmarkPollPersist` (10, 100, 500 sessions against the dataset) |
| History | `internal/api` `BenchmarkHistoryList` (filters, sort, paging), `BenchmarkHistoryGet`, `BenchmarkHistoryExport` (CSV, JSON) |
| Users | `internal/api` `BenchmarkUserList` |
| Statistics | `internal/analytics` `BenchmarkSummary`, `BenchmarkTimeseries`, `BenchmarkBreakdown` (every dimension), `BenchmarkTop`, `BenchmarkConcurrency`, `BenchmarkAvailability`; `internal/api` `BenchmarkStatsEndpoints` (HTTP handlers) |
| Reports | `internal/reports` `BenchmarkBuild` (weekly, monthly, rendered to HTML) |
| Diagnostics | `internal/diagnostics` `BenchmarkOverview`, `BenchmarkDiagnosePlay` |
| Rules | `internal/rules` `BenchmarkEvaluate` (every condition, 50 and 500 sessions) |
| Prometheus | `internal/metrics` `BenchmarkWrite` (cold: database read; cached) |
| Retention | `internal/retention` `BenchmarkPrunePlays` |
| Import | `internal/imports` `BenchmarkCommit` (20,000 rows; `WAYWATCH_BENCH_IMPORT_ROWS`) |

### The load test

`scripts/loadtest` starts a real Waywatch binary and the fake Jellyfin
**test fixture** from `e2e/fakejellyfin` (a simulator, not a media server)
on loopback ports, with a fresh data directory (optionally a copy of a
synthetic database). It measures:

1. startup: process start until `/api/v1/health` answers;
2. idle: 60 s with no media servers and nobody signed in;
3. load: fake servers with simulated sessions (10% of them replaced every
   30 s), API clients in a closed loop over history, statistics, sessions,
   servers and users, and SSE subscribers.

It reports latency percentiles per endpoint, requests per second, the delay
from a poll observing a change to an SSE client receiving it, CPU (% of one
core), memory (working set / RSS), Go heap and goroutines (from `/metrics`),
and database size. It stops only the processes it started, by PID.

## Bottlenecks found and fixed

Each fix has a test that compares the results before and after (the
`perf_equivalence_test.go` files and `internal/security/password_dummy_test.go`),
and none changes what a metric means (see [metric definitions](metrics.md)).

| Bottleneck | Cause | Fix |
|---|---|---|
| Persisting a poll | Every statement of the poll transaction was prepared again for every session (preparing is expensive in the pure-Go SQLite driver) | Statements are prepared once per poll transaction (`internal/sessions/store.go`) |
| Peak concurrency, statistics and reports | "Plays overlapping a window" could only search by start time, so it read the whole history before the window | Index on when a play ended (`plays_end`); the query is written so SQLite uses it |
| History list total | The total joined servers and counted every matching play, even when only the play table was needed | Count plays directly, subtracting active plays found through the active-play index |
| History sorted by watched time | Every finished play was read and sorted for each page | Partial index on watched time of finished plays (`plays_ended_watched`) |
| Statistics over finished plays | Summary, time series and breakdowns read whole (wide) play rows | Covering partial index of the columns they read (`plays_ended_stats`) |
| `/metrics` play totals | `GROUP BY` sorted every play | Rows are read from the covering index and summed in Go |
| User list | Play count and watched time were computed for every user before sorting and paging, by reading each user's plays row by row | The page of users is chosen first; covering partial index per user (`plays_ended_user`) |
| Idle memory | A 64 MiB Argon2 hash ran at startup (the dummy hash that hides whether a username exists) and stayed in memory | The dummy hash has the same parameters but a random key, so no hash runs at startup; it costs the same to verify |
| Memory after a sign-in | Each Argon2 hash (64 MiB) stayed in memory until the next garbage collection, minutes later in a quiet process | The work area is returned to the operating system after each hash |

The indexes are in `migrations/0014_performance_indexes.sql`. Write cost:
`plays_end` is updated on each poll of an active play (the play row is
already updated then); the three partial indexes (`WHERE state = 'ended'`)
are written once, when a play ends or is imported, and never by polls of
active plays. Together the four made the 1M play database 14% larger (717.7
to 818.8 MiB).

### Persisting a poll (100k plays, `BenchmarkPollPersist`)

| Sessions per poll | Before | After |
|---:|---:|---:|
| 10 | 3.0 ms | 2.0 ms |
| 100 | 26.4 ms (264 µs per session) | 8.7 ms (87 µs per session) |
| 500 | 131 ms (262 µs per session) | 42.8 ms (86 µs per session) |

### 1 million plays, before and after

"Before" is the code this work started from (commit 4f6679e) with the same
benchmarks and dataset; "after" includes all fixes above. Median of 5 runs of
3 iterations each.

| Benchmark | Before | After | After / before |
|---|---:|---:|---:|
| `Summary/30d` | 108 ms | 46.4 ms | 0.43 |
| `Summary/365d` | 849 ms | 463 ms | 0.55 |
| `Summary/all` | 1.89 s | 1.00 s | 0.53 |
| `Timeseries/30d-day` | 64.1 ms | 27.3 ms | 0.43 |
| `Timeseries/365d-day` | 726 ms | 291 ms | 0.40 |
| `Breakdown/user/30d` | 79.0 ms | 62.7 ms | 0.79 |
| `Breakdown/user/365d` | 961 ms | 844 ms | 0.88 |
| `Breakdown/method/30d` | 69.4 ms | 30.0 ms | 0.43 |
| `Breakdown/method/365d` | 773 ms | 410 ms | 0.53 |
| `Top/movie/30d` | 56.8 ms | 51.1 ms | 0.90 |
| `Top/movie/365d` | 656 ms | 559 ms | 0.85 |
| `Top/show/30d` | 70.1 ms | 60.8 ms | 0.87 |
| `Top/show/365d` | 861 ms | 784 ms | 0.91 |
| `Concurrency/7d-hour` | 1.17 s | 19.4 ms | 0.02 |
| `Concurrency/30d-day` | 957 ms | 76.8 ms | 0.08 |
| `Concurrency/365d-day` | 1.23 s | 827 ms | 0.67 |
| `HistoryList/default` | 1.03 s | 30.9 ms | 0.03 |
| `HistoryList/page-100` | 876 ms | 37.7 ms | 0.04 |
| `HistoryList/server` | 687 ms | 21.2 ms | 0.03 |
| `HistoryList/user` | 118 ms | 1.58 ms | 0.01 |
| `HistoryList/last-30d` | 40.2 ms | 1.37 ms | 0.03 |
| `HistoryList/provider` | 977 ms | 29.7 ms | 0.03 |
| `HistoryList/method` | 797 ms | 743 ms | 0.93 |
| `HistoryList/search` | 1.09 s | 1.07 s | 0.98 |
| `HistoryList/sort-watched` | 1.85 s | 35.3 ms | 0.02 |
| `HistoryList/include-active` | 110 ms | 32.6 ms | 0.29 |
| `HistoryExport/csv/30d` | 314 ms | 327 ms | 1.04 |
| `HistoryExport/json/30d` | 406 ms | 405 ms | 1.00 |
| `StatsEndpoints/summary` | 72.9 ms | 40.4 ms | 0.55 |
| `StatsEndpoints/timeseries` | 63.7 ms | 25.8 ms | 0.40 |
| `StatsEndpoints/breakdown-user` | 69.2 ms | 63.4 ms | 0.92 |
| `StatsEndpoints/top-movie` | 52.7 ms | 47.5 ms | 0.90 |
| `StatsEndpoints/concurrency` | 842 ms | 71.4 ms | 0.08 |
| `UserList/default` | 10.78 s | 114 ms | 0.01 |
| `UserList/page-5` | 15.14 s | 6.87 ms | < 0.01 |
| `UserList/search` | 837 ms | 3.40 ms | < 0.01 |
| `Write/cold` | 4.32 s | 600 ms | 0.14 |
| `Write/cached` | 269 µs | 290 µs | 1.08 |
| `Overview/1d` | 26.0 ms | 27.1 ms | 1.04 |
| `Overview/7d` | 218 ms | 210 ms | 0.96 |
| `Overview/30d` | 516 ms | 494 ms | 0.96 |
| `Build/weekly` | 1.15 s | 234 ms | 0.20 |
| `Build/monthly` | 1.94 s | 1.00 s | 0.51 |

Notes: the before run of `Summary/30d` was noisy (spread 51%); the other
rows were within the usual spread. `UserList` before was measured with the
old query on the same dataset (the per-user index did not exist; the old
query used the existing `plays_user_started` index either way). Rows close
to 1.00 are unchanged within noise: those queries were not changed, or
their remaining cost is elsewhere (see known limits).

The remaining slow queries at 1M plays are listed under
[known limits](#known-limits).

### 100,000 plays (after)

Median of 5 runs (`-benchtime` 1 s; retention and import 1 iteration each).

| Benchmark | Median | Spread |
|---|---:|---:|
| `MachineObserve/sessions=1` | 0.7 µs | 11% |
| `MachineObserve/sessions=10` | 7.8 µs | 9% |
| `MachineObserve/sessions=100` | 75 µs | 11% |
| `MachineObserve/sessions=500` | 244 µs | 8% |
| `PollPersist/sessions=10` | 1.24 ms | 5% |
| `PollPersist/sessions=100` | 8.14 ms | 5% |
| `PollPersist/sessions=500` | 38.9 ms | 6% |
| `Evaluate/concurrent_streams/sessions=50` | 59 µs | 13% |
| `Evaluate/server_transcodes/sessions=50` | 32 µs | 13% |
| `Evaluate/repeated_transcoding/sessions=50` | 10 µs | 11% |
| `Evaluate/server_offline/sessions=50` | 2.7 µs | 4% |
| `Evaluate/concurrent_addresses/sessions=50` | 95 µs | 25% |
| `Evaluate/concurrent_streams/sessions=500` | 754 µs | 12% |
| `Evaluate/server_transcodes/sessions=500` | 538 µs | 14% |
| `Evaluate/repeated_transcoding/sessions=500` | 97 µs | 7% |
| `Evaluate/server_offline/sessions=500` | 2.9 µs | 5% |
| `Evaluate/concurrent_addresses/sessions=500` | 1.12 ms | 18% |
| `Write/cold` | 65.2 ms | 10% |
| `Write/cached` | 355 µs | 12% |
| `Overview/1d` | 4.04 ms | 6% |
| `Overview/7d` | 20.8 ms | 5% |
| `Overview/30d` | 91.7 ms | 4% |
| `DiagnosePlay` | 295 µs | 5% |
| `Build/weekly` | 22.7 ms | 7% |
| `Build/monthly` | 97.6 ms | 2% |
| `Summary/30d` | 3.82 ms | 8% |
| `Summary/365d` | 46.7 ms | 4% |
| `Summary/all` | 107 ms | 9% |
| `Timeseries/30d-day` | 2.34 ms | 4% |
| `Timeseries/365d-day` | 30.7 ms | 5% |
| `Timeseries/365d-week` | 33.2 ms | 5% |
| `Timeseries/7d-hour` | 616 µs | 6% |
| `Breakdown/user/30d` | 4.45 ms | 7% |
| `Breakdown/user/365d` | 82.7 ms | 9% |
| `Breakdown/server/30d` | 3.03 ms | 7% |
| `Breakdown/server/365d` | 37.9 ms | 7% |
| `Breakdown/client/30d` | 4.34 ms | 7% |
| `Breakdown/client/365d` | 74.9 ms | 13% |
| `Breakdown/device/30d` | 4.75 ms | 11% |
| `Breakdown/device/365d` | 75.0 ms | 12% |
| `Breakdown/method/30d` | 2.88 ms | 11% |
| `Breakdown/method/365d` | 36.0 ms | 6% |
| `Breakdown/video_codec/30d` | 4.15 ms | 13% |
| `Breakdown/video_codec/365d` | 72.2 ms | 8% |
| `Breakdown/hour_of_day/30d` | 6.29 ms | 2% |
| `Breakdown/hour_of_day/365d` | 101 ms | 5% |
| `Breakdown/transcode_reason/30d` | 5.13 ms | 6% |
| `Breakdown/transcode_reason/365d` | 91.9 ms | 4% |
| `Breakdown/stream_resolution/30d` | 4.84 ms | 3% |
| `Breakdown/stream_resolution/365d` | 83.4 ms | 4% |
| `Top/movie/30d` | 2.76 ms | 11% |
| `Top/movie/365d` | 58.3 ms | 3% |
| `Top/show/30d` | 4.37 ms | 9% |
| `Top/show/365d` | 77.8 ms | 7% |
| `Top/episode/30d` | 5.24 ms | 13% |
| `Top/episode/365d` | 80.8 ms | 6% |
| `Top/track/30d` | 3.93 ms | 13% |
| `Top/track/365d` | 69.3 ms | 12% |
| `Concurrency/7d-hour` | 1.12 ms | 6% |
| `Concurrency/30d-day` | 4.63 ms | 6% |
| `Concurrency/365d-day` | 77.3 ms | 2% |
| `Availability` | 21.1 ms | 6% |
| `HistoryList/default` | 814 µs | 13% |
| `HistoryList/page-100` | 11.4 ms | 7% |
| `HistoryList/server` | 2.31 ms | 5% |
| `HistoryList/user` | 913 µs | 4% |
| `HistoryList/last-30d` | 903 µs | 3% |
| `HistoryList/provider` | 3.09 ms | 5% |
| `HistoryList/method` | 83.3 ms | 15% |
| `HistoryList/search` | 131 ms | 11% |
| `HistoryList/sort-watched` | 841 µs | 5% |
| `HistoryList/include-active` | 792 µs | 4% |
| `HistoryGet` | 227 µs | 4% |
| `HistoryExport/csv/30d` | 34.0 ms | 3% |
| `HistoryExport/json/30d` | 44.8 ms | 5% |
| `StatsEndpoints/summary` | 3.95 ms | 13% |
| `StatsEndpoints/timeseries` | 2.40 ms | 7% |
| `StatsEndpoints/breakdown-user` | 4.61 ms | 6% |
| `StatsEndpoints/top-movie` | 2.87 ms | 5% |
| `StatsEndpoints/concurrency` | 4.72 ms | 3% |
| `PrunePlays` | 3.57 s | 10% |
| `Commit` | 2.59 s | 7% |

`PrunePlays` deleted 22,329 plays per run; `Commit` imported 20,000 rows.

## Load tests

Both runs used the binary built with `go build -trimpath -ldflags "-s -w"`
(without the web UI assets, which add 1.7 MB when embedded) and Waywatch's
default 10 s poll interval. CPU is a percentage of one core; memory is the
Windows working set.

**Small installation**: empty database, 3 fake servers with 5 sessions
each, 4 API clients pausing 250 ms between requests, 5 SSE clients, 60 s
idle, 120 s load.

| | Before the memory fixes | After |
|---|---:|---:|
| Startup (process start to healthy) | 697 ms | 480 ms |
| Idle CPU | 0.00% | 0.00% |
| Idle memory | 86.8 MiB | 22.4 MiB |
| Load CPU | 1.46% | 1.62% |
| Load memory, average / max / at end | 158.2 / 159.5 / 159.5 MiB | 34.8 / 36.2 / 35.5 MiB |
| Go heap max under load | 115.6 MiB | 3.4 MiB |
| Goroutines max | 59 | 58 |
| Requests | 1,916 (15.9/s), 0 errors | 1,916 (15.9/s), 0 errors |
| API latency p99, slowest endpoint | 1.6 ms | 2.6 ms |
| Poll observed to SSE client, p50 / p95 / max | 1.6 / 3.2 / 3.7 ms | 1.6 / 3.1 / 6.1 ms |

**Large installation**: copy of the 1M play dataset, 50 fake servers with
10 sessions each (500 concurrent streams), 8 API clients with no pause
between requests (a saturation test: they use all the CPU they can get), 20
SSE clients, 60 s idle, 3 minutes load.

| | Before the user list fix | After |
|---|---:|---:|
| Startup | 218 ms | 516 ms |
| Idle CPU / memory | 0.49% / 30.0 MiB | 0.36% / 29.5 MiB |
| Load CPU | 359% | 406% |
| Load memory, average / max | 79.4 / 83.9 MiB | 81.4 / 87.9 MiB |
| Go heap max / goroutines max | 12.9 MiB / 336 | 13.3 MiB / 337 |
| Requests | 446 (2.5/s), 0 errors | 14,262 (79.2/s), 0 errors |
| Poll observed to SSE client, p50 / p95 / max | 7.7 / 44.7 / 14,222 ms | 13.5 / 60.0 / 301 ms |
| Database size before / after the run | 803.6 / 885.7 MiB | 818.8 / 898.3 MiB |
| Plays recorded during load | 745 | 746 |

Per endpoint after the fix (ms):

| Endpoint | p50 | p95 | p99 | max |
|---|---:|---:|---:|---:|
| history (first page) | 114.9 | 187.6 | 226.5 | 252.1 |
| history page 5 | 115.4 | 183.1 | 217.7 | 290.3 |
| history by watched time | 115.1 | 182.0 | 231.1 | 284.4 |
| servers | 47.5 | 106.3 | 141.2 | 201.9 |
| sessions | 33.3 | 82.0 | 113.2 | 208.6 |
| stats breakdown by method, 30 days | 112.4 | 187.3 | 222.9 | 311.8 |
| stats breakdown by user, 30 days | 163.7 | 229.5 | 267.1 | 322.5 |
| stats concurrency, 7 days | 73.1 | 135.7 | 175.2 | 242.9 |
| stats summary, 30 days | 91.5 | 156.6 | 189.7 | 271.9 |
| stats time series, 30 days | 75.1 | 134.5 | 162.8 | 270.8 |
| stats top movies, 30 days | 117.8 | 179.8 | 217.8 | 297.6 |
| stats top shows, 30 days | 136.8 | 197.5 | 235.1 | 268.3 |
| users | 60.6 | 131.5 | 167.3 | 236.4 |

Before the fix, the user list computed play totals for every user on each
request, which took most of the CPU; every other request queued behind it
and p95 latencies were around 20 s. Startup and idle differences between the
runs are within noise. Latencies under load are higher than the single-request
benchmarks because 8 clients compete for the CPU with 50 pollers and the
history writes of 500 streams.

## Targets (spec section 29)

For "a standard installation with a small number of connected media
servers", using the small installation load test, plus the larger runs for
context. Pass means it met the target on this machine.

| Target | Result | Measured |
|---|---|---|
| Idle memory under 50 MB | **Pass** | 22.4 MiB (empty database); 29.5 MiB with the 1M play database |
| Normal application memory under 150 MB | **Pass** | 36.2 MiB max under the small load; 87.9 MiB max with 500 streams and 1M plays |
| Idle CPU under 1% of one core | **Pass** | 0.00% (no servers); 0.36% with the 1M play database |
| Container image under 100 MB | **Unknown** | Not measured: Docker was not available on this machine. The Windows binary is 19.2 MB without UI assets; the built UI is 1.7 MB |
| Startup under 5 s | **Pass** | 480 to 697 ms (empty database), 218 to 516 ms (1M plays, already migrated) |
| Live dashboard updates within 2 s of event receipt | **Pass** | From a poll observing a change to an SSE client receiving it: p95 3.1 ms (small), p95 60 ms and max 301 ms (500 streams). For polled servers an event is only received at the next poll (default every 10 s); that interval is not included |
| Standard API responses under 200 ms for common indexed queries | **Pass** at 100k plays; **partial** at 1M | At 100k, history pages (other than the method filter at 83 ms and text search at 131 ms) and 30-day statistics take under 12 ms. At 1M, single requests for history pages, the user list and 30-day statistics take 1.4 to 114 ms; under the 500 stream saturation test their p95 was 82 to 230 ms (two endpoints above 200 ms). Year-long statistics, method/type/outcome filters and text search exceed 200 ms at 1M (see known limits) |
| Zero external runtime dependencies | **Pass** | One binary with embedded SQLite; the load tests ran it with nothing else but the test fixture |

Larger installations (spec: 50+ servers, 500+ streams, thousands of users,
millions of plays) were exercised by the large load test above: 50 servers,
500 streams and 1M plays ran without errors.

## Known limits

- **Year-long and all-time statistics** read every finished play in the
  range. At 1M plays a 365-day summary, breakdown or top list takes about
  0.3 to 0.9 s and an all-time summary about 1 s. Statistics are computed
  from the plays on each request; pre-aggregated play rollups would remove
  this, and Waywatch does not have them yet.
- **History filters on method, media type or outcome, and text search**
  (`q`) count every matching play by reading the table: about 0.7 s and 1.1 s
  at 1M plays. Text search uses `LIKE '%…%'`, which no index can serve.
- **Diagnostics overview** for 30 days reads every play of the period with
  per-play event lookups: 0.5 s at 1M plays (4,115 plays in 30 days at 100k).
- **Monthly reports** take about 1 s at 1M plays; they are built in the
  background, so nobody waits on them interactively.
- **History export** of 30 days (41,087 plays at 1M) takes 0.3 s (CSV)
  to 0.4 s (JSON).
- **Retention pruning** of 22,329 plays took about 3.6 s at 100k plays,
  dominated by disk writes (WAL checkpoints). It deletes in batches of 1,000
  with a pause between them, so other writes are not held up for long.
- **Import commit** runs at about 130 µs per row (20,000 rows in 2.6 s).
- **`/metrics` cold scrape** reads every play (0.6 s at 1M); results are
  cached between scrapes.
- Only Windows was measured. Linux (and containers) were not.
