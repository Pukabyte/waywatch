# Home Assistant

Home Assistant can read Waywatch with its built-in
[REST integration](https://www.home-assistant.io/integrations/rest/); no
custom component or add-on is needed. Waywatch offers one small, read-only
endpoint that returns flat JSON for this: `GET /api/v1/ha/summary`.

The examples were checked against the endpoint's real output (the field names
below are asserted by an automated test, which also fails when this page
mentions a field the endpoint does not return). They have **not** been run in a
live Home Assistant installation; they follow the documented `rest:` syntax of
Home Assistant 2024.10 or later. If a sensor stays `unknown`, open
**Developer tools → Template** and try the `value_template` against the JSON
from the `curl` command below.

If you prefer Prometheus, Home Assistant is not needed for graphs and alerts:
see [prometheus.md](prometheus.md).

## 1. Create a token

Create an API token under **Settings → API tokens** with exactly these scopes
and no others:

- `activity.view` (current streams)
- `servers.view` (server state)
- `history.view` (the last played item)

Home Assistant sends it in the `Authorization` header. Keep it in
`secrets.yaml`:

```yaml
# secrets.yaml
waywatch_auth: "Bearer wwt_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
```

See [api.md](api.md#api-tokens) for how tokens work. They can be revoked at
any time, and a token never does more than its account may. For a token
limited to some servers, the summary covers only those servers.

Try it first:

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/ha/summary
```

## 2. The endpoint

`GET /api/v1/ha/summary` needs all of `activity.view`, `servers.view` and
`history.view`. It reads the live state Waywatch already holds and one query
for the last play, so polling every 30 seconds costs almost nothing. Field
names are stable: fields may be added, but not renamed or removed within the
`/api/v1` API (while Waywatch is below 1.0, the changelog lists any change).

Real output of the endpoint's test (the user name is replaced; one server, two streams: a transcode of 40 Mbit/s and a paused
direct play without a reported bitrate):

```json
{
  "generated_at": 1797810675721,
  "streams": 2,
  "streams_playing": 1,
  "streams_paused": 1,
  "direct_play": 1,
  "direct_stream": 0,
  "transcodes": 1,
  "bandwidth_bps": 40000000,
  "bandwidth_mbps": 40,
  "streams_bitrate_unknown": 1,
  "servers_total": 1,
  "servers_online": 1,
  "servers_offline": 0,
  "servers_unknown": 0,
  "offline_servers": "",
  "server_online": { "Home": true },
  "servers": [
    { "id": 1, "name": "Home", "provider": "jellyfin", "status": "online", "online": true, "streams": 2 }
  ],
  "last_played_title": "A Film",
  "last_played_user": "alex",
  "last_played_server": "Home",
  "last_played_at": 1797810675715
}
```

| Field | Meaning |
|---|---|
| `generated_at` | When the answer was built, Unix milliseconds |
| `streams` | Every current stream, in any state |
| `streams_playing`, `streams_paused` | Streams by state |
| `direct_play`, `direct_stream`, `transcodes` | Streams by play method (streams whose method the server does not report are in none of them) |
| `bandwidth_bps`, `bandwidth_mbps` | Sum of the reported bitrates: the output bitrate when a stream is transcoded, the source bitrate otherwise. This is what the servers *report*, not a measurement of your network |
| `streams_bitrate_unknown` | Streams without a reported bitrate; they add nothing to the bandwidth |
| `servers_total`, `servers_online`, `servers_offline`, `servers_unknown` | Enabled servers by state (`unknown` is a server not polled yet) |
| `offline_servers` | Names of the offline servers, comma separated; empty when none |
| `server_online` | Object from server name to `true`/`false`; `true` only for `online` |
| `servers` | The same per server, with `id`, `name`, `provider`, `status`, `online` and `streams` |
| `last_played_title`, `last_played_user`, `last_played_server`, `last_played_at` | The most recently started play, live or finished (episodes read "Series - Episode"); all `null` when there is no history yet. The user name is shown as stored, so treat it as personal data inside your Home Assistant |

Disabled servers are not listed. Counts are from the latest poll, so a stream
that just started may take a poll interval to appear. An answer when every
server is offline is still `200`, with `servers_offline` set: that is the
point of the summary.

## 3. Sensors

Add to `configuration.yaml` (or a file it includes) and restart Home
Assistant, or reload the REST integration. One request feeds all the sensors.

```yaml
rest:
  - resource: https://waywatch.example.com/api/v1/ha/summary
    scan_interval: 30
    timeout: 10
    headers:
      Authorization: !secret waywatch_auth
    sensor:
      - name: Waywatch streams
        unique_id: waywatch_streams
        value_template: "{{ value_json.streams }}"
        state_class: measurement
        json_attributes:
          - streams_playing
          - streams_paused
          - direct_play
          - direct_stream

      - name: Waywatch transcodes
        unique_id: waywatch_transcodes
        value_template: "{{ value_json.transcodes }}"
        state_class: measurement

      - name: Waywatch bandwidth
        unique_id: waywatch_bandwidth
        value_template: "{{ value_json.bandwidth_mbps }}"
        unit_of_measurement: "Mbit/s"
        device_class: data_rate
        state_class: measurement
        json_attributes:
          - streams_bitrate_unknown

      - name: Waywatch servers online
        unique_id: waywatch_servers_online
        value_template: "{{ value_json.servers_online }}"
        state_class: measurement
        json_attributes:
          - servers_total
          - servers_offline
          - offline_servers

      - name: Waywatch last played
        unique_id: waywatch_last_played
        value_template: "{{ value_json.last_played_title or 'Nothing yet' }}"
        json_attributes:
          - last_played_user
          - last_played_server

    binary_sensor:
      # On when any enabled server is offline; the names are in an attribute.
      - name: Waywatch server offline
        unique_id: waywatch_server_offline
        value_template: "{{ value_json.servers_offline > 0 }}"
        device_class: problem
        json_attributes:
          - offline_servers

      # One server by name; the name must match the server's name in Waywatch.
      - name: Waywatch Home online
        unique_id: waywatch_home_online
        value_template: "{{ value_json.server_online.get('Home', false) }}"
        device_class: connectivity
```

If Waywatch itself is down or unreachable, the sensors become `unavailable`.
That is Home Assistant's signal that *Waywatch* cannot be reached, which is
different from `Waywatch server offline` (Waywatch is up and says a media
server is down).

## 4. Automation example

Tell a phone when a media server has been offline for five minutes, naming
the server, and say so again when it recovers. Replace the notify service with
your own.

```yaml
automation:
  - alias: Waywatch - media server offline
    triggers:
      - trigger: state
        entity_id: binary_sensor.waywatch_server_offline
        to: "on"
        for: "00:05:00"
    actions:
      - action: notify.mobile_app_my_phone
        data:
          title: Media server offline
          message: >-
            {{ state_attr('binary_sensor.waywatch_server_offline', 'offline_servers') }}
            has not answered Waywatch for five minutes.

  - alias: Waywatch - media server back
    triggers:
      - trigger: state
        entity_id: binary_sensor.waywatch_server_offline
        from: "on"
        to: "off"
    actions:
      - action: notify.mobile_app_my_phone
        data:
          message: All media servers are online again.
```

Waywatch's own [rules](rules.md) can act on streams themselves (send a message,
stop a stream); Home Assistant only gets the summary above.

## Alternatives

- **Notifications**: Waywatch can push to webhooks, ntfy, Gotify and others
  ([notifications.md](notifications.md)); a webhook trigger in Home Assistant
  reacts to events immediately instead of at the next poll.
- **Prometheus and Grafana**: [prometheus.md](prometheus.md) and the
  [example dashboard](grafana-dashboard.json).
- **Everything else**: the [REST API](api.md) and its OpenAPI document.
