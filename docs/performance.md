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
measured. Production deployments usually run on Linux in a container. The
statistics, history, diagnostics and user list benchmarks were also run at
1M plays on a GitHub-hosted Linux runner with the `bench` workflow; see
[Linux](#linux-github-hosted-runner). The load tests and memory figures are
Windows only.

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
| 1,000,000 | 4,000,402 | 1,000 | 1,771 | 717.7 MiB before migration 0014, 818.8 MiB with it, 1,069.2 MiB with migration 0020 | about 1 minute (about 7 minutes with migration 0020, most of it building the rollups and search index) |
| 5,000,000 | 20,001,087 | 1,000 | 1,771 | 5,481.4 MiB | 25 minutes, with other work running |

Datasets are cached between runs in `WAYWATCH_BENCH_CACHE` (default
`waywatch-bench` under the system temp directory). The cache file name
includes a hash of the migrations, so a dataset generated before a schema
change is not reused. Delete the directory when done; the 1M dataset takes
about 1.1 GB.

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

`WAYWATCH_BENCH_DB` points the benchmarks at a database written by
`scripts/benchgen` instead of the cache; it must have the same shape as the
benchmark asks for (same `-plays` and `WAYWATCH_BENCH_PLAYS`, other
`benchgen` flags left at their defaults), or the benchmark stops with an
error. Benchmarks that open a private copy (`internal/api`,
`internal/sessions`) copy the file first; the import and retention
benchmarks use datasets of their own shape and cannot use it.

```sh
go run ./scripts/benchgen -out /path/outside/the/repo/synthetic-1m.db -plays 1000000
WAYWATCH_BENCH_PLAYS=1000000 WAYWATCH_BENCH_DB=/path/outside/the/repo/synthetic-1m.db \
  go test -p 1 -run '^$' -bench 'BenchmarkConcurrency|BenchmarkOverview' -benchmem -count 5 -benchtime 3x \
  ./internal/analytics/ ./internal/diagnostics/
```

The `bench` workflow (`.github/workflows/bench.yml`, run by hand from the
Actions tab) does the same on `ubuntu-latest`: it builds Waywatch, generates
the 1M play dataset with `scripts/benchgen`, runs the statistics, history,
diagnostics and report benchmarks (median of 5 runs of 3 iterations each)
and writes the results table to the job summary. It uses no secrets and
publishes nothing.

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
| Long-range statistics and monthly reports | Summary, time series, breakdowns and top lists read every finished play in the range | Pre-aggregated play rollups by UTC hour, day and month (see [play rollups](#play-rollups)) |
| History filtered by method, type or outcome | The count and the page read every play of the table | Partial indexes per filter on finished plays; the count reads only the index |
| History text search | `LIKE '%…%'` on four columns of every play | Trigram full-text index narrows the candidates; the `LIKE` condition still decides (see [history search](#history-search)) |
| Top lists | The number of users per listed title read every play of that title | Covering partial indexes per title and per series (`plays_ended_item`, `plays_ended_series`) |
| Peak concurrency | Overlap search read whole play rows | The end-time index also holds the start time and server (`plays_end_cover`) |
| Diagnostics overview | Three event counts per play, and the server availability count read whole play rows | One event lookup per play through a partial index of the counted kinds (`play_events_flags`); index of offline ends (`plays_server_offline`) |
| Year-long peak concurrency | One connection read the start and end of every overlapping play (about 330,000 at 1M) and sorted all their edges at once | The plays are read in parallel parts of the end-time range on the read pool (each play ends in exactly one part); edges are sorted per bucket (see [parallel reads](#1-million-plays-parallel-reads)) |
| Diagnostics overview over 30 days | One query read and analysed up to 20,000 wide play rows on one connection; with a server scope it computed the event counts of every play in the window before sorting and keeping the newest 20,000 | The newest ids are read first from the start time index, then the plays are read and analysed in parallel parts of 2,500; server availability is read meanwhile |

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

### 1 million plays, migration 0020

"Before" is commit 5002cab, "after" adds migration 0020 (play rollups,
history search and the indexes above), with the rollups and search index up
to date. Same dataset and method: median of 5 runs of 3 iterations each.
The machine was shared with other heavy work during these runs, so timings
are noisier than above (spreads up to 30%, a few short benchmarks more);
differences under about 20% are noise.

| Benchmark | Before | After | After / before |
|---|---:|---:|---:|
| `Summary/30d` | 41.6 ms | 23.2 ms | 0.56 |
| `Summary/365d` | 434 ms | 53.4 ms | 0.12 |
| `Summary/all` | 1.00 s | 107 ms | 0.11 |
| `Timeseries/30d-day` | 27.9 ms | 2.80 ms | 0.10 |
| `Timeseries/365d-day` | 302 ms | 23.8 ms | 0.08 |
| `Timeseries/365d-week` | 313 ms | 25.1 ms | 0.08 |
| `Timeseries/7d-hour` | 5.26 ms | 1.35 ms | 0.26 |
| `Breakdown/user/30d` | 66.7 ms | 76.8 ms | 1.15 |
| `Breakdown/user/365d` | 856 ms | 80.2 ms | 0.09 |
| `Breakdown/client/30d` | 65.8 ms | 2.58 ms | 0.04 |
| `Breakdown/client/365d` | 795 ms | 3.09 ms | < 0.01 |
| `Breakdown/device/30d` | 66.9 ms | 72.2 ms | 1.08 |
| `Breakdown/device/365d` | 874 ms | 86.3 ms | 0.10 |
| `Breakdown/method/30d` | 31.0 ms | 1.45 ms | 0.05 |
| `Breakdown/method/365d` | 377 ms | 1.37 ms | < 0.01 |
| `Breakdown/server/30d` | 32.6 ms | 3.28 ms | 0.10 |
| `Breakdown/server/365d` | 403 ms | 29.6 ms | 0.07 |
| `Breakdown/video_codec/30d` | 65.9 ms | 2.29 ms | 0.03 |
| `Breakdown/video_codec/365d` | 757 ms | 2.07 ms | < 0.01 |
| `Breakdown/hour_of_day/30d` | 88.4 ms | 4.79 ms | 0.05 |
| `Breakdown/hour_of_day/365d` | 960 ms | 40.4 ms | 0.04 |
| `Breakdown/transcode_reason/30d` | 79.5 ms | 2.87 ms | 0.04 |
| `Breakdown/transcode_reason/365d` | 909 ms | 2.85 ms | < 0.01 |
| `Breakdown/stream_resolution/30d` | 74.3 ms | 2.49 ms | 0.03 |
| `Breakdown/stream_resolution/365d` | 792 ms | 2.21 ms | < 0.01 |
| `Top/movie/30d` | 51.1 ms | 45.0 ms | 0.88 |
| `Top/movie/365d` | 543 ms | 84.7 ms | 0.16 |
| `Top/show/30d` | 64.4 ms | 64.9 ms | 1.01 |
| `Top/show/365d` | 807 ms | 86.9 ms | 0.11 |
| `Top/episode/30d` | 74.5 ms | 79.2 ms | 1.06 |
| `Top/episode/365d` | 869 ms | 175 ms | 0.20 |
| `Top/track/30d` | 61.4 ms | 59.9 ms | 0.98 |
| `Top/track/365d` | 698 ms | 131 ms | 0.19 |
| `Concurrency/7d-hour` | 18.4 ms | 4.56 ms | 0.25 |
| `Concurrency/30d-day` | 77.8 ms | 18.7 ms | 0.24 |
| `Concurrency/365d-day` | 809 ms | 231 ms | 0.29 |
| `HistoryList/default` | 32.8 ms | 37.6 ms | 1.15 |
| `HistoryList/page-100` | 41.0 ms | 45.9 ms | 1.12 |
| `HistoryList/server` | 21.9 ms | 22.9 ms | 1.05 |
| `HistoryList/user` | 1.63 ms | 2.11 ms | 1.29 |
| `HistoryList/last-30d` | 1.44 ms | 1.52 ms | 1.06 |
| `HistoryList/provider` | 30.9 ms | 35.8 ms | 1.16 |
| `HistoryList/method` | 720 ms | 24.6 ms | 0.03 |
| `HistoryList/search` | 1.09 s | 95.3 ms | 0.09 |
| `HistoryList/sort-watched` | 36.3 ms | 39.5 ms | 1.09 |
| `HistoryList/include-active` | 37.4 ms | 37.9 ms | 1.01 |
| `StatsEndpoints/summary` | 39.6 ms | 22.6 ms | 0.57 |
| `StatsEndpoints/timeseries` | 28.3 ms | 2.87 ms | 0.10 |
| `StatsEndpoints/breakdown-user` | 67.0 ms | 74.3 ms | 1.11 |
| `StatsEndpoints/top-movie` | 48.5 ms | 45.4 ms | 0.94 |
| `StatsEndpoints/concurrency` | 77.7 ms | 18.9 ms | 0.24 |
| `Overview/1d` | 25.3 ms | 16.2 ms | 0.64 |
| `Overview/7d` | 204 ms | 129 ms | 0.63 |
| `Overview/30d` | 486 ms | 273 ms | 0.56 |
| `Build/weekly` | 234 ms | 141 ms | 0.60 |
| `Build/monthly` | 974 ms | 85.1 ms | 0.09 |

Rows near 1.00 are unchanged within noise. The 30-day user and device
breakdowns and 30-day top lists are read from the plays as before: those
dimensions are kept per month only, and a 30-day range contains no whole
month. Write-path measurements are under
[migration 0020: size and write cost](#migration-0020-size-and-write-cost).

The remaining slow queries at 1M plays are listed under
[known limits](#known-limits).

### 1 million plays, parallel reads

Year-long peak concurrency and the 30-day diagnostics overview were the
two statistics still over 200 ms at 1M plays. Most of their time was spent
reading rows through SQLite on one connection, so both now read in parallel
parts on the read pool (as many connections as CPUs, between 2 and 4; 4 on
the test machine). No index or table was added.

"Before" is commit e266ae9, "after" this change, against the same 1M play
dataset written by `scripts/benchgen` (`WAYWATCH_BENCH_DB`). Before and after
were run interleaved (before, after, before, ...), 5 runs of 3 iterations
each; median and spread. The machine was busier than during the runs above:
"before" is slower here than the 231 ms and 273 ms measured then.

| Benchmark | Before | After | After / before |
|---|---:|---:|---:|
| `Concurrency/7d-hour` | 5.54 ms (20%) | 6.28 ms (164%) | 1.13 |
| `Concurrency/30d-day` | 21.8 ms (17%) | 14.4 ms (18%) | 0.66 |
| `Concurrency/365d-day` | 279 ms (22%) | 138 ms (3%) | 0.49 |
| `StatsEndpoints/concurrency` (30 days) | 25.3 ms (18%) | 18.5 ms (39%) | 0.73 |
| `Overview/1d` | 22.6 ms (20%) | 19.1 ms (14%) | 0.85 |
| `Overview/7d` | 167 ms (23%) | 72.4 ms (19%) | 0.43 |
| `Overview/30d` | 343 ms (20%) | 147 ms (12%) | 0.43 |

`Concurrency/7d-hour` is within noise (one slow run out of five). The
slowest single run after the change was 140 ms for year-long concurrency and
151 ms for the 30-day overview. On a machine with fewer CPUs the read pool
is smaller and so is the gain; that was not measured.

**Same results.** `internal/analytics/concurrency_equivalence_test.go`
compares peak concurrency with the previous implementation (kept in the
test) for 1 to 7 parts, hour and day buckets, three time zones (one with a
45 minute offset), ranges from empty to 500 days and server filters, on
synthetic data with active plays plus plays of zero length, plays ending
before they start, back-to-back plays and edges exactly on bucket
boundaries. `internal/diagnostics/overview_equivalence_test.go` compares
the overview with the previous implementation on 24,000 plays (so the
20,000 play limit and several parts are used), including plays starting at
the same instant. Two details were made deterministic: plays starting at
the same instant are ordered newest id first (the order the unscoped query
already returned; with a server scope SQLite used to pick it), and the
overview's findings of equal severity are in a fixed order (they followed
Go map order before, so they could change between two requests).

### 5 million plays

Measured on 2026-12-30 on the Windows machine above, with a `benchgen`
database of 5,000,000 plays (`-plays 5000000`), with no other heavy work running.
Median of 5 runs of 3 iterations each.

Most statistics stay under 250 ms. Above that are the ones that read plays
instead of rollups: top lists and the user and device breakdowns (0.23 to
0.73 s), year-long peak concurrency (0.74 s), the user list (0.73 s), text
search (0.53 s) and the weekly report (0.71 s, with a wide spread).

This run found a mistake. To count the finished plays, the history list
subtracts the unfinished ones, but since 0.1.0-beta.30 SQLite read an index
of every play to find those few. The queries now name the small index:

| Benchmark | Before | After |
|---|---:|---:|
| `HistoryList/server` | 1.04 s | 128 ms |
| `HistoryList/last-30d` | 901 ms | 12.4 ms |
| `HistoryList/include-active` | 762 ms | 207 ms |

All results, with that fix:

| Benchmark | Median | Spread |
|---|---:|---:|
| `Summary/30d` | 130 ms | 12% |
| `Summary/365d` | 171 ms | 11% |
| `Summary/all` | 224 ms | 7% |
| `Timeseries/30d-day` | 6.70 ms | 75% |
| `Timeseries/365d-day` | 39.6 ms | 26% |
| `Timeseries/365d-week` | 42.6 ms | 24% |
| `Timeseries/7d-hour` | 5.05 ms | 43% |
| `Breakdown/user/30d` | 473 ms | 11% |
| `Breakdown/user/365d` | 492 ms | 15% |
| `Breakdown/server/30d` | 7.19 ms | 26% |
| `Breakdown/server/365d` | 44.0 ms | 27% |
| `Breakdown/client/30d` | 12.3 ms | 19% |
| `Breakdown/client/365d` | 12.6 ms | 11% |
| `Breakdown/device/30d` | 462 ms | 9% |
| `Breakdown/device/365d` | 523 ms | 16% |
| `Breakdown/method/30d` | 5.96 ms | 22% |
| `Breakdown/method/365d` | 5.04 ms | 23% |
| `Breakdown/video_codec/30d` | 12.3 ms | 25% |
| `Breakdown/video_codec/365d` | 11.0 ms | 15% |
| `Breakdown/hour_of_day/30d` | 20.2 ms | 11% |
| `Breakdown/hour_of_day/365d` | 56.0 ms | 12% |
| `Breakdown/transcode_reason/30d` | 19.2 ms | 29% |
| `Breakdown/transcode_reason/365d` | 16.8 ms | 15% |
| `Breakdown/stream_resolution/30d` | 14.5 ms | 20% |
| `Breakdown/stream_resolution/365d` | 13.3 ms | 33% |
| `Top/movie/30d` | 229 ms | 9% |
| `Top/movie/365d` | 369 ms | 8% |
| `Top/show/30d` | 373 ms | 16% |
| `Top/show/365d` | 498 ms | 12% |
| `Top/episode/30d` | 430 ms | 10% |
| `Top/episode/365d` | 731 ms | 5% |
| `Top/track/30d` | 331 ms | 7% |
| `Top/track/365d` | 526 ms | 5% |
| `Concurrency/7d-hour` | 18.1 ms | 28% |
| `Concurrency/30d-day` | 77.4 ms | 5% |
| `Concurrency/365d-day` | 739 ms | 3% |
| `Availability` | 22.6 ms | 10% |
| `Overview/1d` | 62.1 ms | 22% |
| `Overview/7d` | 227 ms | 34% |
| `Overview/30d` | 196 ms | 29% |
| `HistoryList/default` | 207 ms | 11% |
| `HistoryList/page-100` | 213 ms | 16% |
| `HistoryList/server` | 128 ms | 19% |
| `HistoryList/user` | 7.47 ms | 29% |
| `HistoryList/last-30d` | 12.4 ms | 16% |
| `HistoryList/provider` | 129 ms | 17% |
| `HistoryList/method` | 139 ms | 14% |
| `HistoryList/search` | 528 ms | 10% |
| `HistoryList/sort-watched` | 203 ms | 18% |
| `HistoryList/include-active` | 207 ms | 12% |
| `StatsEndpoints/summary` | 128 ms | 25% |
| `StatsEndpoints/timeseries` | 6.45 ms | 39% |
| `StatsEndpoints/breakdown-user` | 435 ms | 12% |
| `StatsEndpoints/top-movie` | 233 ms | 9% |
| `StatsEndpoints/concurrency` | 73.8 ms | 46% |
| `UserList/default` | 733 ms | 6% |
| `UserList/page-5` | 45.7 ms | 24% |
| `UserList/search` | 18.4 ms | 17% |
| `Build/weekly` | 705 ms | 115% |
| `Build/monthly` | 205 ms | 15% |

### Linux (GitHub-hosted runner)

Measured on 2026-12-18 with the `bench` workflow
(`.github/workflows/bench.yml`) at commit `8c8eb28`, on a GitHub-hosted
`ubuntu-latest` runner: 4 CPUs (AMD EPYC 7763), linux/amd64. Dataset: the
`benchgen` 1M play database (5 servers, 1,000 users, 1,000,000 plays). Median
of 5 runs of 3 iterations each; spread is (max − min) / median. Runners are
shared machines, so treat single numbers with care.

Every benchmark is under 200 ms. The slowest are the 30-day diagnostics
overview (median 144 ms, slowest run 183 ms), the year-long episode top list
(125 ms) and year-long peak concurrency (122 ms).

| Benchmark | Median | Spread |
|---|---:|---:|
| `Summary/30d` | 17.3 ms | 5% |
| `Summary/365d` | 40.9 ms | 2% |
| `Summary/all` | 85.0 ms | 6% |
| `Timeseries/30d-day` | 2.85 ms | 6% |
| `Timeseries/365d-day` | 21.8 ms | 4% |
| `Timeseries/365d-week` | 23.0 ms | 3% |
| `Timeseries/7d-hour` | 1.44 ms | 17% |
| `Breakdown/user/30d` | 44.6 ms | 4% |
| `Breakdown/user/365d` | 50.5 ms | 4% |
| `Breakdown/server/30d` | 3.08 ms | 4% |
| `Breakdown/server/365d` | 25.2 ms | 1% |
| `Breakdown/client/30d` | 3.02 ms | 11% |
| `Breakdown/client/365d` | 3.63 ms | 12% |
| `Breakdown/device/30d` | 45.9 ms | 2% |
| `Breakdown/device/365d` | 59.2 ms | 22% |
| `Breakdown/method/30d` | 1.47 ms | 20% |
| `Breakdown/method/365d` | 1.76 ms | 17% |
| `Breakdown/video_codec/30d` | 2.35 ms | 6% |
| `Breakdown/video_codec/365d` | 2.80 ms | 2% |
| `Breakdown/hour_of_day/30d` | 4.33 ms | 2% |
| `Breakdown/hour_of_day/365d` | 28.4 ms | 2% |
| `Breakdown/transcode_reason/30d` | 3.00 ms | 9% |
| `Breakdown/transcode_reason/365d` | 3.34 ms | 3% |
| `Breakdown/stream_resolution/30d` | 2.60 ms | 4% |
| `Breakdown/stream_resolution/365d` | 2.90 ms | 6% |
| `Top/movie/30d` | 23.9 ms | 12% |
| `Top/movie/365d` | 55.5 ms | 2% |
| `Top/show/30d` | 37.2 ms | 3% |
| `Top/show/365d` | 53.9 ms | 2% |
| `Top/episode/30d` | 50.1 ms | 2% |
| `Top/episode/365d` | 125 ms | 4% |
| `Top/track/30d` | 37.0 ms | 2% |
| `Top/track/365d` | 90.4 ms | 2% |
| `Concurrency/7d-hour` | 2.64 ms | 44% |
| `Concurrency/30d-day` | 12.2 ms | 23% |
| `Concurrency/365d-day` | 122 ms | 5% |
| `Availability` | 19.1 ms | 2% |
| `Overview/1d` | 12.9 ms | 17% |
| `Overview/7d` | 71.5 ms | 12% |
| `Overview/30d` | 144 ms | 32% |
| `HistoryList/default` | 7.52 ms | 21% |
| `HistoryList/page-100` | 11.4 ms | 3% |
| `HistoryList/server` | 14.4 ms | 8% |
| `HistoryList/user` | 1.54 ms | 10% |
| `HistoryList/last-30d` | 1.44 ms | 10% |
| `HistoryList/provider` | 14.1 ms | 4% |
| `HistoryList/method` | 13.1 ms | 9% |
| `HistoryList/search` | 39.1 ms | 1% |
| `HistoryList/sort-watched` | 7.37 ms | 12% |
| `HistoryList/include-active` | 7.06 ms | 5% |
| `StatsEndpoints/summary` | 17.5 ms | 2% |
| `StatsEndpoints/timeseries` | 2.77 ms | 6% |
| `StatsEndpoints/breakdown-user` | 45.9 ms | 8% |
| `StatsEndpoints/top-movie` | 24.9 ms | 5% |
| `StatsEndpoints/concurrency` | 12.3 ms | 15% |
| `UserList/default` | 89.9 ms | 2% |
| `UserList/page-5` | 6.75 ms | 3% |
| `UserList/search` | 3.48 ms | 21% |
| `Build/weekly` | 77.3 ms | 9% |
| `Build/monthly` | 64.0 ms | 20% |

### 100,000 plays (after)

Measured before migration 0020 (not re-measured since). Median of 5 runs (`-benchtime` 1 s; retention and import 1 iteration each).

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

## Play rollups

Migration `0020_play_rollups_search.sql` and `internal/rollups` add three
tables derived from finished plays:

- `play_rollup_hours`: per UTC hour and server, the totals the summary and
  time series need (plays, watched, paused, estimated bytes, plays per
  method, completed, abandoned);
- `play_rollups`: per dimension (user, client, device, method, media type,
  video codec, outcome, source and stream resolution, transcode reason,
  show, and one per media type for top titles), per UTC day or UTC month and
  server, the plays and watched time per value;
- `play_rollup_dirty`: UTC days (and months) whose rows are out of date.

**Kept exact by marking, not by updating counters.** Triggers on `plays`
mark the UTC day of every finished play that is inserted, deleted or changed
(and the old day when a play moves). This covers every path that changes
finished plays (a live play ending, imports and their rollback, deleting
plays, privacy deletion, forgetting a user, removing a device or server,
retention pruning) without changes to those paths. A worker
(`rollups.Worker`, every minute) recomputes marked days from the plays,
then rebuilds complete months whose days are all clean; the current month
is always served from day rows. Statistics never read a marked day or month
from the rollups: those parts of the range, the partial days at either end
of the range and, for zones whose offset is not a whole hour, the hours that
straddle a local bucket, are read from the plays directly. Results are
therefore the same as reading the plays directly at any time, whether or not
the worker has run; only the speed depends on it.

**Time zones.** Statistics bucket by the viewer's time zone. Hour rows are
in UTC, so any local day, week or month that starts on a whole UTC hour is a
sum of hour rows; for zones with 30 or 45 minute offsets (for example
Asia/Kathmandu) the hour rows that cross a bucket boundary are read from the
plays instead. Day and month rows are only used for whole UTC days and
months inside the range, and only where the bucket does not matter (totals
and breakdowns), so the result does not depend on the zone.

**Space.** User, device, show and per-title rows are kept per month only
(they have many values and day rows tripled the size); ranges of whole days
outside whole months read those dimensions from the plays. The rollups are
derived data bounded by the plays: retention pruning of plays removes their
rows at the next refresh, so they have no retention policy of their own.

**Equivalence.** `internal/analytics/rollup_equivalence_test.go` compares
every statistic (summary, time series at each interval, every breakdown, top
lists, server and scope filters) computed with rollups against the direct
query, in UTC, America/New_York and Asia/Kathmandu, after random edits
(deletions, inserts, moved start times, method, outcome, watched time and
title changes, plays ending and reopening, forgotten users, removed devices,
plays moved between servers), after a partial refresh and after a full one,
and after a server is removed. `internal/rollups/rollups_test.go` checks
that each of these changes marks the right days.

**Upgrading.** The migration marks every day with finished plays; until the
worker has worked through them, statistics read the plays directly (as fast
as before the migration). On a copy of the 1M play dataset (818.8 MiB) the
migration took 31.7 s (building the search index and indexes) and grew the
file to 1,001.1 MiB; the first refresh recomputed 1,096 days and 36 months
in 15.3 s, in short transactions, and the file was then 1,048.8 MiB. After
20,000 more finished plays were added, the next refresh took 229 ms.

## History search

History text search (`q`) still matches a substring of the title, series
title, user name or device name with SQLite `LIKE` (case-insensitive for
ASCII letters only). A trigram full-text index (`plays_search`, SQLite FTS5,
contentless, without positions) finds the plays that contain every
three-character piece of the search text; the `LIKE` condition is then
checked on those candidates, so results and their order are exactly those
of the scan. Text shorter than three characters is searched by scan, as
before.

New and changed plays are queued (`plays_search_queue`) rather than written
into the index one by one: FTS5 writes an index segment per statement, which
made imports 1.8 times slower when every imported play was indexed directly.
The worker indexes the queue in batches of 2,000 plays (10,000 queued plays
took 90 to 160 ms at 1M plays); searches also check every queued play, so a
play is found as soon as it is written.
`internal/api/search_equivalence_test.go` compares search results with a
plain `LIKE` scan for text with mixed case, accents, `%`, `_` and quotes,
with filters, sorting and paging, after random renames, inserts and
deletions, both while the changes are queued and once they are indexed.

## Migration 0020: size and write cost

On the 1M play dataset the database grows from 818.8 to 1,069.2 MiB (+31%),
measured with `dbstat` on a freshly generated dataset:

| Structure | Size |
|---|---:|
| Play rollups (`play_rollups`, `play_rollup_hours`) | 47.6 MiB |
| Search index (`plays_search`) | 39.6 MiB |
| Top list indexes (`plays_ended_item`, `plays_ended_series`) | 59.5 MiB |
| Method, type and outcome indexes | 79.7 MiB |
| `plays_end_cover` (replaces `plays_end`, 16.4 MiB) | 25.7 MiB |
| `play_events_flags` | 13.5 MiB |
| `plays_server_offline` | 1.1 MiB |

Write paths, measured interleaved (before, after, before, ...) five times
on the 1M play dataset; median:

| Benchmark | Before | After | |
|---|---:|---:|---|
| `Commit` (import of 20,000 rows) | 3.41 s | 4.95 s | +77 µs per row: the new indexes, the queue and day marks |
| `PollPersist/sessions=10` | 1.58 ms | 1.73 ms | |
| `PollPersist/sessions=100` | 10.6 ms | 13.1 ms | +26 µs per session; `plays_end_cover` is wider and is updated by every poll |
| `PollPersist/sessions=500` | 78.9 ms | 53.1 ms | too noisy to compare: before ranged from 45 to 409 ms, after from 52 to 93 ms |

An earlier version that indexed every imported play directly took 7.0 s
for the same import; the search queue removed most of that. A live play ending marks one
day and queues nothing new (its text is already queued or indexed).

## Large libraries

`BenchmarkLibrary` (`internal/library`) runs what each tab of the Libraries
page asks for. Measured with 1,000,000 tracked items and 100,000 plays,
before and after migration 0026, single runs:

| Request | Before | After |
|---|---:|---:|
| Status | 3.5 s | 1.4 ms |
| Overview, 24 months | 20.8 s | 2.2 ms |
| Items by date added, title or size | about 5 s | 1.5 to 3 ms |
| Items by size, one server | 1.45 s | 1.5 ms |
| Items, page 1,000 | 6.1 s | 45 ms |
| Item search (see [item search](#item-search)) | 4.7 s | 0.65 s |
| Most watched | 0.67 s | 0.2 to 0.26 s |
| Never watched | 44.3 s | 0.16 s |
| Cold content | 10.2 s | 0.76 s |
| Per-library table | 11.2 s | 0.61 s |
| Transcoding | 1.25 s | 0.30 s |
| Recommendations | 0.81 s | 0.27 s |
| Duplicates | 8.4 s | 2.3 s |

What changed:

- **Kept totals.** Triggers keep item counts, sizes and run times per server,
  library and format (`library_totals`) and additions and removals per month
  (`library_months`), so summaries do not read the items.
- **One index per sort.** The ids of a page are read in order from an index
  over present items, and only those rows are then loaded.
- **Subtraction.** "Not watched" figures are the kept totals minus the items
  that were played, which are far fewer.

Popular genres and actors, and the genres on a person's page, start from the
plays and look up their items. Before 0.1.0-beta.21 SQLite could start from
every tag in the library instead, and with a million tagged items neither
finished in 15 to 20 s. They now take 0.24 s, and all the queries for the page of a
person with 16,600 plays about 0.5 s.

Every read endpoint was then timed on that data for 0.1.0-beta.22. That found
three more, fixed with migrations 0027 and 0028:

| Work | Before | After |
|---|---:|---:|
| Requests page, 200 requests (without the request manager) | 23.6 s | 0.25 s |
| Devices page | over 6 s | 0.03 s |
| Deleting 500 removed items (250,000 change events) | over 25 s | 0.13 s |

The other pages answer in at most 1.3 s. The cold content export lists every
matching item, so with 964,000 of them it takes 30 s or more.

The cost, on the same data (one run, database `synchronous=NORMAL`):

| | Before | After |
|---|---:|---:|
| Migration 0026 | | 30 s, once |
| Database size | 346 MiB | 493 MiB |
| Item seen again, unchanged | 72 µs | 59 µs |
| Item changed | 63 µs | 347 µs |
| New item | 85 µs | 282 µs |

A page of 100 new items therefore takes about 20 ms more to save, against the
0.5 s pause between pages. Finding
duplicates still reads every movie and episode, so it keeps growing with the
library.

```sh
WAYWATCH_BENCH_ITEMS=1000000 go test ./internal/library -run '^$' -bench Library -benchtime 3x
```

### Library database size

Migration 0029 stores each genre and actor name once (`library_names`) and
only numbers per item (`library_item_names`). It also drops three indexes:
two that newer indexes had replaced, and one over the names of all items.
Measured with 1,043,568 items, each with three genres and twelve actors out of
160,000 people:

| | Before | After |
|---|---:|---:|
| Genres and actors | 933 MiB | 198 MiB |
| Database, compacted | 1,437 MiB | 670 MiB |
| Popular genres | 0.76 s | 0.59 s |
| Popular actors | 1.48 s | 0.89 s |
| Page of 100 items, unchanged | 7.0 ms | 7.0 ms |
| Page of 100 items, all changed | 102 ms | 103 ms |
| Page of 100 items, all new | 102 ms | 96 ms |
| Deleting 100 items | 46 ms | 11 ms |

The popular lists are averages of two runs, saved pages medians of nine and
deletes of three, old and new in turn on a busy machine; the differences for
saved pages are noise. The other Libraries page queries take the same time as
before.

**The upgrade** starts in 2 to 4 s at this size. The names are then moved in the
background, in batches of about 60 ms with a pause as long after each. That took
about ten minutes here; a slow disk needs longer. Pages and syncs work normally
meanwhile and show the same results, though popular genres and actors are
slower until it is done. A restart continues where it stopped. The file does not
grow, because the new rows use the space the old ones free, and the write-ahead
log stayed below 30 MiB. Half of the
other writes went through at once and 99% waited less than 0.2 s; the longest
waited 3.4 s, on a disk that was busy with other work.

**The file keeps its size** until you choose **Compact database** under Settings
→ Privacy & data retention ([privacy.md](privacy.md#disk-space)). Do that after
the log says that library genres and actors are smaller now; before that there is
less to gain.

A name that no item has any more is removed by a daily check, on the second day
it is found unused. The check reads every item's names, in short steps: 12 s of
background reading at this size.

### Item search

Item search (`q`) matches a substring of the title or the series title.
Migration 0030 adds a trigram index of the item titles (`library_search`) and
a list of the distinct series titles (`library_search_parents`). They find the
candidates, and the original `LIKE` condition checks each one, so results,
order and totals are those of the scan. `internal/library/search_test.go`
compares the two.

Measured with 1,018,568 items, 25,598 series and generated titles of 15.5
characters on average. Medians of three runs (ten for the last two
rows), sorted by date added, with other work on the machine:

| Search | Matches | Before | After |
|---|---:|---:|---:|
| Word that is not there | 0 | 484 ms | 8 ms |
| Two words | 100 | 7.0 s | 39 ms |
| One word | 4,654 | 624 ms | 75 ms |
| One word | 10,886 | 700 ms | 188 ms |
| Part of common words | 14,382 | 556 ms | 226 ms |
| `Episode 1` (scan) | 52,057 | 672 ms | 679 ms |
| `the` (scan) | 289,401 | 620 ms | 617 ms |

Reading many candidates one by one would be slower than the scan, so the scan
still runs when more than one item in 25 (at most 20,000; three quarters of
that by title) is a candidate. Finding that out takes up to about 30 ms, most
of it won back by a simpler `LIKE` in the scan: in ten alternating runs these
two and `ing` were between 1 and 17 ms slower than before (3% at most). The
scan also serves text of one or two characters, series and removed items. The
`items/search` benchmark went from 655 ms to 88 ms.

Size was the reason for this layout. The same titles indexed in other ways:

| Index | Size |
|---|---:|
| Item titles, `detail=none` (used) | 16.8 MiB |
| Item and series title of every item, `detail=none` | 26.8 MiB |
| Item titles, `detail=full` | 43.4 MiB |
| Item and series title of every item, `detail=column` | 73.6 MiB |

The list of series titles takes 0.45 MiB. Together that is 3% of that database
(579 MiB).

New, renamed and deleted items are queued (`library_search_queue`) and indexed
in batches of 2,000 every minute; searches check queued items too. The
migration only queues the existing items: 1.4 to 4.5 s for the million. The
index is then built in the background in about 25 s, in batches that hold the
writer for 15 ms (median; 0.4 s at most). Until few enough are left, searches
use the scan.

Saving a page of 100 items, before and after. The trigger only queues, and
each statement is now prepared once per page rather than once per item, which
saves more than the trigger costs:

| Page of 100 | Before | After |
|---|---:|---:|
| Seen again, unchanged | 9.3 ms | 3.3 ms |
| Metadata changed | 58 ms | 16 ms |
| Renamed | 61 ms | 13 ms |
| New | 10.3 ms | 3.7 ms |

## Database cache

`WAYWATCH_DB_CACHE_MB` is the memory the page caches of all database
connections (one writer, two to four readers) may use together; each gets an
equal share. Until 0.1.0-beta.23 every connection had SQLite's default of
2,000 KiB.

The setting counts real memory. A cached 4 KiB page takes 9.1 KiB of the
process, because the SQLite driver's allocator rounds a page and its header up
to 8 KiB and fits seven in a 64 KiB block. SQLite's own `cache_size` in KiB
does not count that: 64 MiB for each of five connections measured 620 MiB, not
320.

Memory with every connection's cache full, 1,000,000 items (593 MB database),
five connections. Windows is the working set, Linux the resident memory (RSS)
in a container limited to 256 MB. The process itself is about 15 MB of it.

| Total | Windows | Linux | Windows, after the readers closed |
|---|---:|---:|---:|
| Before (SQLite's default) | 38 MiB | 38 MiB | 22 MiB |
| 32 MB | 47 MiB | not measured | 23 MiB |
| **64 MB (default)** | 75 MiB | 75 MiB | 25 to 30 MiB |
| 128 MB | 131 MiB | 132 MiB | 40 MiB |
| 256 MB | 244 MiB | 244 MiB | 60 MiB |
| 700 MB (`cache_size` of 64 MiB each) | 634 MiB | not measured | 135 MiB |

Speed on the same data, with a commit before every query, because a commit
empties the readers' caches. Each cell is the median of four processes run in
alternating order (each the median of three to five runs):

| Windows | Before | 32 MB | **64 MB** | 128 MB | 256 MB | 700 MB |
|---|---:|---:|---:|---:|---:|---:|
| Popular actors | 360 ms | 278 ms | 223 ms | 153 ms | 154 ms | 150 ms |
| Popular genres | 327 ms | 265 ms | 206 ms | 162 ms | 169 ms | 159 ms |
| Transcoding | 320 ms | 268 ms | 224 ms | 168 ms | 165 ms | 162 ms |
| Recommendations | 298 ms | 255 ms | 215 ms | 172 ms | 179 ms | 173 ms |
| Cold content | 590 ms | 527 ms | 505 ms | 525 ms | 528 ms | 393 ms |
| Duplicates | 1.70 s | 1.69 s | 1.60 s | 1.65 s | 1.62 s | 1.46 s |

| Linux | Before | 32 MB | **64 MB** | 128 MB | 256 MB | 700 MB |
|---|---:|---:|---:|---:|---:|---:|
| Popular actors | 126 ms | 127 ms | 122 ms | 137 ms | 117 ms | 121 ms |
| Popular genres | 144 ms | 125 ms | 128 ms | 137 ms | 135 ms | 124 ms |
| Cold content | 331 ms | 315 ms | 322 ms | 347 ms | 333 ms | 367 ms |
| Duplicates | 1.22 s | 1.17 s | 1.18 s | 1.25 s | 1.24 s | 1.29 s |

| Read from the file | Before | 32 MB | **64 MB** | 128 MB |
|---|---:|---:|---:|---:|
| Popular actors | 50 MB | 32 MB | 17 MB | 0 MB |
| Popular genres | 38 MB | 25 MB | 12 MB | 0 MB |
| Saving 100 changed items | 10.5 MB | not measured | 5.5 MB | 5.2 MB |
| Saving 100 unchanged items | 0.05 MB | 0.05 MB | 0.05 MB | 0.04 MB |

So most of the gain is on Windows, where reading a page the system already
holds in memory is expensive. On Linux (a container on the same machine, with
the file on a local volume) the differences are within noise, and the cache
mainly saves reads. Slow or network disks were not measured.

64 MB is the default because it saves about two thirds of those reads and half
of the reads of a sync that changes items, for at most 37 MB more memory than
before. 128 MB is faster still on Windows, but adds up to 93 MB, too much for
the 256 MB container limit in `compose.yml` once a sync or an export runs as
well. Past 128 MB little improves until the cache holds most of the tables a
query reads.

Readers unused for 5 minutes close, which frees their caches; with a shorter
timeout set for the test, memory fell as shown above. The writer stays open
and keeps its share, at most 13 MB of the default.

To compare totals, keep the seeded database and run one size per process: the
connections of a process share one pool of pages, so several sizes open at
once in one process all look alike.

```sh
WAYWATCH_BENCH_LIBRARY_DB=/tmp/library.db WAYWATCH_BENCH_ITEMS=1000000 WAYWATCH_DB_CACHE_MB=128 \
  go test ./internal/library -run '^$' -bench '^BenchmarkLibrary$' -benchtime 3x
```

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

## Requests to media servers

`scripts/apiload` runs Waywatch against SYNTHETIC Plex and Silo servers in
the same process and counts every request. Players report their position every
10 s; on every server with streams one pauses or resumes every 4 s, and one
stops and another starts every 10 s. Ten browsers load the same 24 posters of
the large servers. Both versions ran at the same time on Linux (Docker, 10
CPUs) for 60 s.

| Server | Session list requests/min, beta.26 | now | MiB/min, beta.26 | now | Change visible after, median (slowest), beta.26 | now |
|---|---:|---:|---:|---:|---:|---:|
| Plex, 5 streams | 42 | 12 | 0.41 | 0.12 | 0.23 s (0.90 s) | 0.13 s (0.32 s) |
| Plex, 200 streams | 69 | 12 | 26.6 | 4.6 | 0.69 s (1.16 s) | 0.26 s (0.39 s) |
| Plex, 1,000 streams | 46 | 5 | 88.1 | 9.6 | 1.32 s (2.08 s) | 0.28 s (6.45 s) |
| Silo, 5 streams | 24 | 2 | 0.11 | 0.01 | 0.22 s (0.80 s) | 0.13 s (0.85 s) |
| Silo, 200 streams | 24 | 2 | 4.4 | 0.4 | 0.27 s (0.80 s) | 0.16 s (0.95 s) |
| Silo, 1,000 streams | 88 | 5 | 16.3 | 0.9 | 3.0 s (5.4 s) | 0.25 s (1.06 s) |

No change was missed in either version. Each poster was requested 10 times
before and once now.

- Requests no longer grow with the number of streams, only with how often
  something starts, stops or changes: the simulated churn causes nearly all
  of the 12 requests a minute on Plex. Without any, about one a minute is scheduled.
- With 1,000 streams the simulated Plex takes half a second to list them.
  Waywatch then leaves up to 10 s between two fetches, so a start can show
  later than before when another one just happened.
- The servers only imitate the notifications of Plex and Silo. The test shows
  how often Waywatch asks, not how a real server copes. Emby and Jellyfin push
  whole session lists and were already fetched about once a minute; they are
  not part of the test.

## Targets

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
| Standard API responses under 200 ms for common indexed queries | **Pass** at 100k plays; **partial** at 1M | At 100k, history pages (other than the method filter at 83 ms and text search at 131 ms) and 30-day statistics take under 12 ms (measured before migration 0020). At 1M with migration 0020, single requests for history pages (including method/type/outcome filters and text search), the user list, 30-day, year-long and all-time statistics take 1.4 to 175 ms. Under the 500 stream saturation test (measured before migration 0020) their p95 was 82 to 230 ms (two endpoints above 200 ms). Year-long peak concurrency (231 ms) and the 30-day diagnostics overview (273 ms) exceeded 200 ms at 1M until they were read in parallel: now 138 ms and 147 ms (median; slowest run 140 and 151 ms) on this 16 core machine with a 4 connection read pool (see [parallel reads](#1-million-plays-parallel-reads)) |
| Zero external runtime dependencies | **Pass** | One binary with embedded SQLite; the load tests ran it with nothing else but the test fixture |

Larger installations (50+ servers, 500+ streams, thousands of users,
millions of plays) were exercised by the large load test above: 50 servers,
500 streams and 1M plays ran without errors.

## Known limits

- **Year-long peak concurrency** still reads the start and end of every
  play that overlaps the range (from an index), now in parallel parts: 138 ms
  at 1M plays with 4 read connections. Peaks cannot be added up from
  rollups, because plays overlap day boundaries. With fewer CPUs (a smaller
  read pool) or under load it is slower.
- **Diagnostics overview** for 30 days reads up to 20,000 plays with one
  event lookup each, now in parallel parts: 147 ms at 1M plays with 4 read
  connections; the same caveat applies.
- **30-day user and device breakdowns and top lists** read the plays of the
  range (45 to 80 ms at 1M plays); those dimensions are kept per month only,
  to keep the rollups small. Year-long top episodes (175 ms) and tracks
  (131 ms) count users per listed title from the plays.
- **Statistics right after an upgrade or a large import** read the plays
  directly until the rollup worker (every minute) has caught up; that took
  15 s for the whole 1M play history.
- **History export** of 30 days (41,087 plays at 1M) takes 0.3 s (CSV)
  to 0.4 s (JSON).
- **Retention pruning** of 22,329 plays took about 3.6 s at 100k plays,
  dominated by disk writes (WAL checkpoints). It deletes in batches of 1,000
  with a pause between them, so other writes are not held up for long.
- **Import commit** runs at about 250 µs per row at 1M plays (20,000 rows in
  4.95 s; 3.41 s before migration 0020).
- **`/metrics` cold scrape** reads every play (0.6 s at 1M); results are
  cached between scrapes.
- The load tests were not run again after migration 0020.
- At 5M plays only the single-request benchmarks were measured
  ([5 million plays](#5-million-plays)), not load, memory or imports.
- Linux was measured only for the single-request benchmarks at 1M plays, on a
  4-CPU GitHub-hosted runner ([Linux](#linux-github-hosted-runner)). Load
  tests, memory and the container image were measured on Windows only or not
  at all.

### Silo local changed-item reads

Incremental PostgreSQL catalog pages find candidate IDs from item updates,
enabled-library memberships and present non-extra files before loading library
metadata. This avoids probing every unchanged item's memberships and files for
sparse update windows. The minimum enabled-membership time, file ownership,
library scope and keyset boundaries retain their original meaning.

Candidate grouping has overhead: broad windows with many changed items can be
slower than the old ordered scan. Full catalog pages and recently-added reads
keep their existing query. Read-only sessions and the 30-second statement limit
remain enforced.

The optional PostgreSQL semantic fixture test uses CTE data without writing to
the configured database: set `WAYWATCH_SILO_TEST_DSN` and run
`go test ./internal/providers/silo -run TestCatalogPageChangedSinceFixture`.
Keep connection credentials private.
