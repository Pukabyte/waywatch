# CDN and origin comparisons

An **endpoint group** puts several addresses of one media server side by
side: for example its CDN hostname, the origin behind it and a reverse proxy.
A **comparison** runs the bounded [endpoint test](diagnostics.md#endpoint-tests)
against every endpoint of the group and stores the results, so you can see
whether the CDN path is faster or slower than the origin, whether the test
file is served from a cache, and how that changes over time.

Find it under **Diagnostics → Compare** (`/diagnostics?tab=compare`).

## What a comparison measures, and what it does not

Every number is **observed from the Waywatch host**: the network path from
the machine running Waywatch to each endpoint, at the time of the
comparison. It is not what viewers experience. Viewers are on other
networks, reach other CDN edge locations, and take other paths. A slow CDN
endpoint in a comparison means the CDN was slow *from the Waywatch host*; it
does not prove the CDN is slow for viewers, and a fast one does not prove it
is fast for them.

Waywatch never blames a CDN without evidence:

- Findings that compare a CDN endpoint with the origin are **Suspected**
  after one comparison, and say that the two endpoints were measured minutes
  apart.
- The `cdn_degraded` notification and rule condition need several
  comparisons in a row, and are **Likely** only when the origin, measured in
  the same comparisons, did better in all of them, at least three (see
  [Degradation](#degradation)).
- Caching is reported only when a cache header says so (see
  [Cache headers](#cache-headers)). A faster second request on its own is
  never called a cache hit.

## Endpoint groups

| Rule | Limit |
|---|---|
| Endpoints per group | 2 to 6, all of the same server, each at most once |
| Groups per server | 10 |
| Remote probe checks per group | 10, linked to the same server |
| Schedule | Off (default), or every 30 to 1440 minutes |

The group's order is the test order. Give each endpoint its kind under
**Endpoint tests**: endpoints of kind `cdn` are compared with the **first
endpoint of kind `origin`** in the group. Without an origin endpoint, only
absolute limits can be used for degradation.

Deleting an endpoint removes it from its groups; deleting a group removes its
stored comparisons but keeps the endpoints. Creating, changing, deleting and
running a group is written to the audit log.

## Running a comparison

*Compare now* runs the endpoints **one after another, never in parallel**, so
two tests never compete for the same origin or link. Each endpoint uses its
own limits (bytes, time, parallel connections and bandwidth), the same as a
single endpoint test, and only the configured test file is downloaded.
Waywatch never picks or downloads media on its own.

Bounds:

- A comparison takes one of the two test slots shared by all diagnostics, so
  at most two tests run at once across Waywatch.
- A group cannot be compared while it is already running, or while one of its
  endpoints is being tested on its own (`409`).
- After a manual comparison, the same group can be compared manually again
  only after **1 minute** (`429` with `Retry-After`).
- The bytes a comparison downloads are at most the sum of its endpoints'
  byte limits plus the small probe requests (at most 4 × 64 KiB per
  endpoint). The total is shown with every comparison.

The request waits for the whole comparison, which can take a few minutes for
a group of six endpoints with long time limits.

### Schedule

A schedule is **off by default**. When on, a group is compared every 30 to
1440 minutes (60 suggested). Waywatch checks once a minute for a due group
and runs at most one group per check, so schedules never pile up. If the
group is busy, it is retried 5 minutes later. Every scheduled run downloads
up to every endpoint's byte limit, so choose limits and intervals with your
traffic in mind.

### Side by side

| Row | Source |
|---|---|
| DNS lookup, TCP connect, TLS handshake | The first request, on a fresh connection |
| Time to first byte | The first request (includes connection setup) |
| Range request | Whether `Range: bytes=0-0` on the test file returns `206`, and its first-byte time |
| Throughput, one connection / parallel | The throughput test, within the byte, time and bandwidth limits. *At the bandwidth limit* means the link may be faster |
| Failed requests | Requests that failed (transport error or HTTP 4xx/5xx) out of all requests the test sent |
| CDN (from headers) | Provider and edge location (POP) read from headers that name them; *None detected* otherwise |
| Cache: first, repeat | The cache class of two identical 64 KiB requests |
| Cache verdict | See below |

The best measured value of a row is in bold. That only says which endpoint
did best in this comparison.

An endpoint that answers the first request but fails on the test file (for
example `403` or `503`) counts as **failed** in the comparison.

Findings per comparison:

| Code | Class | When |
|---|---|---|
| `endpoint_failed` | Confirmed | An endpoint failed while another endpoint of the group succeeded |
| `http_errors` | Confirmed | A passing endpoint still had failed requests |
| `range_unsupported` | Confirmed | The test file did not answer a range request with `206` |
| `bandwidth_capped` | Confirmed | A transfer ran at the endpoint's bandwidth limit |
| `cache_hit` | Confirmed | A cache header reported the repeat as served from a cache |
| `cache_not_used` | Confirmed | Cache headers reported a miss or bypass for both requests |
| `no_cache_headers` | Confirmed | A CDN endpoint sent no documented cache header and no `Age` |
| `cdn_slower_than_origin` | Suspected | Single-connection throughput of a CDN endpoint below 75 % of the origin's (not when capped) |
| `cdn_ttfb_higher_than_origin` | Suspected | First byte of a CDN endpoint more than 1.5 × and at least 50 ms later than the origin's |

## Cache headers

Waywatch reads the first of these headers present on each of the two cache
requests: `CF-Cache-Status`, `X-Cache`, `X-Cache-Status`, `X-Proxy-Cache`,
`CDN-Cache`, `Akamai-Cache-Status`, `X-Bunny-Cache`. The value is classified:

| Class | Values (as documented by each vendor) |
|---|---|
| Hit | `HIT`, `STALE`, `UPDATING`, `HitStale`, `TCP_HIT`, `TCP_REMOTE_HIT`, `TCP_MEM_HIT`, `TCP_IMS_HIT`, `Hit from cloudfront` |
| Revalidated | `REVALIDATED`, `RefreshHit`, `TCP_REFRESH_HIT` |
| Miss | `MISS`, `EXPIRED`, `TCP_MISS`, `TCP_REFRESH_MISS`, `Miss from cloudfront` |
| Not cacheable | `BYPASS`, `DYNAMIC`, `NONE`, `UNKNOWN`, `NotCacheable`, `PRIVATE_NOSTORE`, `CONFIG_NOCACHE` |
| Unclassified | Anything else, and lists whose entries disagree (for example `MISS, HIT`), except Fastly lists (below) |

**Fastly lists.** With shielding, or with a site's own Varnish caches in front
of Fastly, `X-Cache` has several entries, for example `MISS, HIT, HIT` on
python.org. Fastly documents that "any entries in this header except MISS
indicate that the request was satisfied from cache" (the exception is a VCL
`restart`). It lists `HIT, MISS` and `MISS, HIT` as properly cached objects.
So when the response has Fastly's `X-Served-By` node names or
`X-Fastly-Request-ID`, a list of only `HIT` and `MISS` entries is a hit if
any entry is `HIT`, and a miss otherwise. Lists with other values, and mixed
lists from other CDNs, stay unclassified.

Without any of these headers, a positive `Age` header counts as a hit: RFC
9111 says its presence implies the response was not generated or validated
by the origin for this request. `Age: 0` and `Via` alone are not taken as
evidence.

Verdicts for the two requests:

| Verdict | Meaning |
|---|---|
| Cached on repeat | First a miss or not cacheable, then a hit or revalidated |
| Served from cache | Both hit or revalidated |
| Not cached | Both miss or not cacheable |
| No cache headers | Neither request had a documented header or a positive `Age` |
| Inconclusive | The headers disagree in another way, a request failed, or a value is unclassified |

Edge locations come from `CF-Ray` (Cloudflare, the three-letter suffix),
`X-Amz-Cf-Pop` (CloudFront) and the last entry of `X-Served-By` (Fastly).
Fastly node names come in two forms, `cache-iah1720089-IAH` and
`cache-dfw-kdfw8210023-DFW`; both are read.

**Small test files.** A test file of a few kilobytes is enough for the
cache, range and header checks. For such a file the throughput figures
mostly reflect latency, so `cdn_slower_than_origin` from one is not a
meaningful result. Compare throughput with a test file of a few megabytes
that you are allowed to download repeatedly.
Sources and what could not be confirmed: [research/cdn-headers.md](research/cdn-headers.md).

## Remote probes

A group can list probe checks of [monitoring agents](agent.md#probes) that
are linked to the same server. Each comparison then shows the **latest
result of each check at each probe location**: status, latency, first byte
and throughput where the probe kind measures them.

These rows describe **the probe agent's network at its location, not a
viewer's**, and they were not taken at the same moment as the comparison.
They are labelled so in the page and in the API (`regional_note`).

Attaching probe checks, and seeing their rows, needs `infrastructure.manage`
(like the probe pages). Other accounts can still run the group; the rows are
removed from their responses and `regional_hidden` is set. They cannot
change a group's probe checks (`403`).

## History and trends

Every comparison is stored with each endpoint's full result. The Compare tab
lists stored comparisons and draws one line per endpoint for the chosen
measurement (throughput, first byte, connect, TLS, DNS) over 24 hours to 90
days. Unmeasured values are left out, never drawn as zero, and lines break
where comparisons are missing. At most the newest 2000 points per endpoint
are drawn.

| Table | Kept by default | Notes |
|---|---|---|
| `diag_comparisons` | 90 days, and at most the newest 500 per group | Deleted with the group. Policy **Endpoint comparisons** under Settings → Privacy & data retention |
| `diag_comparison_points` | With their comparison | Numbers behind the trend charts; deleted with the comparison or the endpoint |
| `diag_endpoint_groups`, `diag_endpoint_group_members` | Until deleted | Deleted with the server |

## Degradation

The same evaluation backs the `cdn_degraded` and `cdn_recovered`
[notification triggers](notifications.md#triggers) and the
`cdn_degraded` [rule condition](rules.md). For every endpoint of kind `cdn`
in the newest comparison of a group, each recent comparison (newest first, at
most 20) is checked:

- **Degraded** when the measurement (single-connection throughput, or time to
  first byte) is beyond the absolute limit (throughput below *X* Mbit/s,
  first byte above *X* ms), or worse than the origin **in the same
  comparison** by more than *Y* %. Either can be turned off; at least one is
  required.
- A CDN endpoint whose test failed while the origin's succeeded counts as
  degraded.
- **Unknown** when the measurement is missing, both endpoints failed, or the
  relative check has no origin value. Unknown never counts as degraded: it
  ends a streak and never ends an episode.

The endpoint is degraded when the newest *N* comparisons in a row (default 3,
at most 20) are degraded, spanning at least the hold time if one is set.

**Confidence** is *Likely* only when the streak has at least three
comparisons, the origin did better **in every one of them** (worse than the
origin by more than *Y* %, or the CDN failed while the origin succeeded), and
the origin was never beyond the absolute limit too. Otherwise it is *Suspected*: an absolute limit alone
cannot tell a slow CDN from a slow Waywatch host network, and the message
says so when the origin was beyond the limit as well.

Degradation needs comparisons: turn on the group's schedule, or compare
manually. The rule condition ignores groups whose newest comparison is older
than three schedule intervals (one day without a schedule).

### Notifications

| Trigger | When | Default cooldown |
|---|---|---|
| `cdn_degraded` | A CDN endpoint becomes degraded by the rule's conditions. Fires once per episode. | 1 h |
| `cdn_recovered` | A CDN endpoint the rule saw degraded is within its conditions again in the newest comparison. Use the same conditions as the `cdn_degraded` rule it pairs with. | 5 min |

Conditions: `cdn_metric` (`throughput` or `ttfb`), `cdn_limit`,
`cdn_slower_percent`, `consecutive_runs`, `hold_minutes`. Alerts carry the
group's server: rules limited to servers match them, and the server's
maintenance windows suppress them (a suppressed episode notifies after the
window if it still holds). The default message starts with *Measured from
the Waywatch host, not from viewers*. Template fields and the sample used by
the preview: [notifications.md](notifications.md#fields).

Whether a rule already notified about an episode is kept in memory: after a
restart, an ongoing episode notifies once more, and a recovery during the
restart is not announced.

### Rule condition

`cdn_degraded` in [automated rules](rules.md) (category infrastructure,
notify only) uses the same parameters: *measurement*, *absolute limit*,
*worse than the origin by*, *consecutive comparisons*, plus the server
filter. The subject is the group and CDN endpoint. *Test now* evaluates the
comparisons of the last two days.

## API

Every route needs `diagnostics.run` and is limited to the servers the
account may see; groups of other servers answer `404`.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/diagnostics/groups?server_id=` | Groups with their newest comparison, the limits, the metrics, `probes_allowed` |
| POST | `/api/v1/diagnostics/groups` | `{server_id, name, endpoint_ids, probe_check_ids, schedule_minutes}`. Probe checks need `infrastructure.manage` |
| PATCH | `/api/v1/diagnostics/groups/{id}` | Replace a group. Changing probe checks needs `infrastructure.manage` |
| DELETE | `/api/v1/diagnostics/groups/{id}?confirm=true` | Deletes its comparisons; the endpoints stay |
| POST | `/api/v1/diagnostics/groups/{id}/compare` | Runs and stores a comparison; `429` with `Retry-After`, `409` while busy |
| GET | `/api/v1/diagnostics/groups/{id}/comparisons?limit=&before=` | Stored comparisons, newest first, with headline numbers |
| GET | `/api/v1/diagnostics/groups/{id}/trend?from=&to=` | Per-endpoint history, Unix ms, default 7 days, at most 90 |
| GET | `/api/v1/diagnostics/comparisons/{id}` | One comparison with every endpoint's full result |
| GET | `/api/v1/diagnostics/probe-options?server_id=` | Probe checks linked to the server; empty without `infrastructure.manage` |

Comparison events (`cdn.comparison`) are internal to the server: the
notification and rules engines consume them, and they are not forwarded to
browsers.

## Not verified

- **Checked live on 2026-12-18:** CDN detection, edge location and the cache
  verdict against public static files on Cloudflare (cdnjs, jsDelivr),
  Fastly (python.org, raw.githubusercontent.com, jsDelivr) and Amazon
  CloudFront (docs.aws.amazon.com). The headers these CDNs sent, the two
  fixes this led to and the exact requests are in
  [research/live-verification.md](research/live-verification.md#cdn-and-origin-comparison-against-public-cdns).
  Every response in that check was a cache hit. Live miss, expired, bypass
  and revalidated values were not observed. The comparison ran from one
  host only.
- **Not checked live:** Akamai, Azure Front Door and Bunny CDN. The degradation evaluation and the `cdn_degraded`
  notification are not checked live either: they need a CDN that is degraded
  compared with its origin over several comparisons.
- Header values not covered by vendor documentation are listed in
  [research/cdn-headers.md](research/cdn-headers.md#unverified).
