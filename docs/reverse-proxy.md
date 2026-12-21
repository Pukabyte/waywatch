# Running behind a reverse proxy

Waywatch serves plain HTTP on port 8181. To reach it over HTTPS, put a
reverse proxy in front. Waywatch does not need to be public: a proxy on your
LAN or VPN is enough. Examples below use `waywatch.example.com`.

## What Waywatch needs from the proxy

1. **Serve it at the root of a host name** (`https://waywatch.example.com/`).
   Serving it under a path such as `https://example.com/waywatch/` is not
   supported: the web interface and the API use absolute paths.
2. **Pass the `Host` header through unchanged**, or set `WAYWATCH_BASE_URL`
   to the public address. Waywatch rejects browser requests that change data
   when their `Origin` does not match the `Host` it sees or the base URL
   ([troubleshooting](troubleshooting.md#cross-origin-request-detected)).
3. **Do not buffer the event stream.** The live views use Server-Sent Events
   at `GET /api/v1/stream` (`Content-Type: text/event-stream`, with an
   `X-Accel-Buffering: no` header). The stream stays open; Waywatch sends a
   keepalive comment every 25 seconds. The proxy must forward each event as
   it arrives and must not close the connection for being idle in less than
   about a minute. If it does, the page reconnects (after 1 s, backing off to
   30 s) and live updates arrive late or in bursts.
4. **Tell Waywatch about the proxy**, so it can see client addresses and
   HTTPS:

| Setting | Why |
|---|---|
| `WAYWATCH_BASE_URL=https://waywatch.example.com` | Turns on the `Secure` cookie attribute, trusts this origin for cross-origin protection, and is shown as the server address with agent enrollment tokens. |
| `WAYWATCH_TRUSTED_PROXIES=<proxy address or CIDR>` | Waywatch uses `X-Forwarded-For` (client address for the audit log, sign-in rate limits and sign-in sessions) and `X-Forwarded-Proto` only from these peers. Without it, every request appears to come from the proxy, so the 10-per-minute sign-in limit is shared by everyone. |
| `WAYWATCH_SECURE_COOKIES` | Only needed to override the default derived from the base URL. |

The trusted address is the one Waywatch sees as the TCP peer: the proxy's
address on the Docker network (for example `172.16.0.0/12` for Docker's
default bridge ranges, or the exact subnet of a user-defined network),
`127.0.0.1` for a proxy on the same host, or the LAN address of a proxy on
another machine. Never trust a range that untrusted clients can connect from
directly, or they could forge their address.

Waywatch reads `X-Forwarded-For` from right to left and takes the first
address that is not a trusted proxy, so chains of proxies work when each one
is listed.

### The public status page

When an administrator enables it (**Settings → Status page**), two paths work
without signing in: `/status` (the page) and `/api/v1/public/status` (its
JSON, limited to 120 requests per minute per client address). When it is
disabled, both answer *not found*. To publish only the status page on the
internet and keep the rest of Waywatch private, route those two paths, plus
the static files the page loads (`/_app/`, `/icons/` and
`/manifest.webmanifest`), from a public host name, and everything else only on your
private one. Test the result from outside your network. See
[incidents.md](incidents.md#public-status-page).

### `/metrics`

The Prometheus endpoint is off by default and answers `404` until enabled
(**Settings → Metrics**). When enabled it needs a token with `metrics.view`
unless unauthenticated scraping is also turned on. Do not expose `/metrics`
to the internet: scrape it from your monitoring network, either directly on
port 8181 or through the proxy, and consider blocking the path on public
host names:

```nginx
location = /metrics { return 404; }
```

See [prometheus.md](prometheus.md).

### `/healthz`

`GET /healthz` needs no sign-in and answers `200 ok` or
`503 database unavailable`. It is safe to use as a proxy health check.

### Installing Waywatch as an app

Waywatch ships a web app manifest (`/manifest.webmanifest`, scope `/`, with
shortcuts to Live Activity and History) and a service worker
(`/service-worker.js`) that also shows browser push notifications. Browsers
only offer to install an app, and only run the service worker, over HTTPS
(or on `localhost`), so a proxy that terminates TLS is what makes Waywatch
installable on a phone. Because the app lives at the root of a host name, the
service worker's scope is the whole site; do not rewrite or cache these two
paths in the proxy, and serve both without a sign-in (the manifest is
fetched without cookies). Installing is offered in **Settings > Appearance**.
Offline, an installed Waywatch shows the last page it loaded; API data is
never cached.

## nginx

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name waywatch.example.com;

    ssl_certificate     /etc/ssl/waywatch/fullchain.pem;
    ssl_certificate_key /etc/ssl/waywatch/privkey.pem;

    client_max_body_size 1g;   # history import uploads; 1 MiB is enough otherwise

    location / {
        proxy_pass http://127.0.0.1:8181;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
    }

    # Live updates (Server-Sent Events).
    location = /api/v1/stream {
        proxy_pass http://127.0.0.1:8181;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 1h;
    }

    location = /metrics { return 404; }
}
```

Waywatch settings: `WAYWATCH_BASE_URL=https://waywatch.example.com`,
`WAYWATCH_TRUSTED_PROXIES=127.0.0.1` (or the proxy container's network).

nginx also honours the `X-Accel-Buffering: no` header Waywatch sends on the
stream, but setting `proxy_buffering off` makes the intent explicit. History
import uploads can be up to 1 GiB; nginx's default `client_max_body_size` of
1 MiB would reject them with `413`.

## Caddy

```caddy
waywatch.example.com {
    reverse_proxy 127.0.0.1:8181
}
```

Caddy passes the `Host` header through, sets `X-Forwarded-For` and
`X-Forwarded-Proto`, and flushes `text/event-stream` responses immediately,
so nothing else is needed for the event stream. To hide the metrics endpoint
on this host name:

```caddy
waywatch.example.com {
    respond /metrics 404
    reverse_proxy 127.0.0.1:8181
}
```

Waywatch settings as for nginx.

## Traefik (Docker labels)

```yaml
services:
  waywatch:
    image: ghcr.io/taakoofficial/waywatch:0.1.0-beta.13
    restart: unless-stopped
    volumes:
      - ./data:/data
    environment:
      WAYWATCH_BASE_URL: https://waywatch.example.com
      WAYWATCH_TRUSTED_PROXIES: 172.30.0.0/24     # the "proxy" network below
    networks: [proxy]
    read_only: true
    security_opt: ["no-new-privileges:true"]
    cap_drop: [ALL]
    labels:
      - traefik.enable=true
      - traefik.http.routers.waywatch.rule=Host(`waywatch.example.com`)
      - traefik.http.routers.waywatch.entrypoints=websecure
      - traefik.http.routers.waywatch.tls.certresolver=letsencrypt
      - traefik.http.services.waywatch.loadbalancer.server.port=8181

networks:
  proxy:
    external: true   # created with: docker network create --subnet 172.30.0.0/24 proxy
```

Traefik flushes streaming responses such as Server-Sent Events immediately.
Its `respondingTimeouts.writeTimeout`, if you set one on the entry point or
router, also applies to streaming responses: leave it unset (or `0`) for
Waywatch, otherwise the event stream is cut off after that time. No port
needs to be published on the Waywatch container.

## HAProxy

```haproxy
frontend https
    bind :443 ssl crt /etc/haproxy/certs/waywatch.pem
    mode http
    option forwardfor
    http-request set-header X-Forwarded-Proto https
    http-request deny deny_status 404 if { path /metrics }
    use_backend waywatch if { req.hdr(host) -i waywatch.example.com }

backend waywatch
    mode http
    timeout server 1h      # the event stream stays open
    server waywatch 127.0.0.1:8181 check
```

Keep `timeout client` (in `defaults` or the frontend) above the 25-second
keepalive interval, for example `1m`; an idle stream is otherwise closed and
reconnected. `option forwardfor` adds `X-Forwarded-For`; HAProxy keeps the
`Host` header as received. For the health check you can use
`option httpchk GET /healthz` in the backend.

## Cloudflare Tunnel

Cloudflare Tunnel is optional; Waywatch does not need Cloudflare. With a
tunnel, nothing has to listen on a public port.

`cloudflared` `config.yml`, with `cloudflared` on the same Docker network as
Waywatch:

```yaml
tunnel: <tunnel-id>
credentials-file: /etc/cloudflared/<tunnel-id>.json
ingress:
  - hostname: waywatch.example.com
    service: http://waywatch:8181
  - service: http_status:404
```

Waywatch settings:

```yaml
WAYWATCH_BASE_URL: https://waywatch.example.com
WAYWATCH_TRUSTED_PROXIES: <address or subnet of the cloudflared container>
```

- `cloudflared` streams responses with `Content-Type: text/event-stream`
  instead of buffering them, so live updates work. The 25-second keepalive
  keeps the stream well inside Cloudflare's idle timeout.
- Cloudflare sends the visitor's address in `X-Forwarded-For`, which
  Waywatch uses once the `cloudflared` peer is trusted.
- The base URL turns on Secure cookies, which is right because visitors
  always reach Cloudflare over HTTPS.
- Consider putting Cloudflare Access in front of everything except the
  status page, and block `/metrics` with a WAF rule or by not routing it.
- Through Cloudflare, uploads are limited by your Cloudflare plan's request
  body size, which can be smaller than the 1 GiB Waywatch accepts for history
  imports. Upload large imports on your LAN instead.

## Checking the setup

From a browser on the public address:

1. Sign in. If you are sent back to the sign-in page, see
   [troubleshooting](troubleshooting.md#sign-in-does-not-stick).
2. The connection indicator should read **Live** (*Receiving live updates
   from Waywatch*). If it keeps switching to **Reconnecting**, the proxy is
   closing or buffering the event stream. In the browser's developer tools,
   the `stream` request should stay open with type `eventsource`.
3. Open **Live Activity** while something is playing; changes should appear
   within a poll interval (10 s by default).
4. Check **Settings → Audit log**: your sign-in should show your own
   address, not the proxy's.
