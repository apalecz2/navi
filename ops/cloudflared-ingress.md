# Cloudflare Tunnel ingress

`cloudflared` already runs on this host and is not defined in
`docker-compose.yml`. Two things have to be true for it to reach navi.

## 1. Shared network

navi's compose file creates a network named `navi`. Either attach the existing
`cloudflared` service to it:

```yaml
# in the cloudflared compose file
services:
  cloudflared:
    networks:
      - default
      - navi

networks:
  navi:
    external: true
```

…or, if `cloudflared` runs on a network of its own, add that network to the
`navi` service instead. Either direction works; what matters is that
`http://navi:8000` resolves from inside the `cloudflared` container.

**Port 8000 on the host is not navi's.** Another service on this host owns it.
That does not matter to the tunnel: `navi:8000` is the container's own port on
the compose network, a different address from the host's `127.0.0.1:8000`. Only
the host-side publish moved, to `127.0.0.1:${NAVI_HOST_PORT:-8010}`, which is
for `curl` and debugging and which the tunnel never uses. The exception is a
`cloudflared` running directly on the host rather than in Docker: then it cannot
resolve `navi`, and the rule's `service:` must be `http://localhost:8010`.

## 2. Ingress rules

The app answers on every path, so the tunnel passes everything except Telegram's
webhook and two paths meant only for the container network:

```yaml
ingress:
  # Telegram's webhook goes to telegram-service, not to navi (D-031).
  - hostname: navi.example.com
    path: ^/webhook/telegram$
    service: http://telegram-service:8000

  # Refused at the edge.
  - hostname: navi.example.com
    path: ^/(metrics|internal)(/.*)?$
    service: http_status:404

  - hostname: navi.example.com
    service: http://navi:8000

  - service: http_status:404
```

`/internal/*` is refused because only telegram-service calls it, over the
container network. `/metrics` describes usage in detail and Prometheus scrapes it
over the same network, so nothing outside the host needs it. Litestream's metrics
are on `navi:9200`, which no rule here can reach.

## 3. Protection per path

Set up in the Cloudflare dashboard, not here. **Navi has no login of its own:
Access is the login.** Cover the whole hostname, then let through only what has
its own credential:

| Path | Protection |
|---|---|
| everything, including `/` and `/api/*` | Cloudflare Access, one-time PIN |
| `/mcp` | Bypass Access: needs the access key or a token from it |
| `/oauth/*`, `/.well-known/oauth-*` | Bypass Access: how Claude signs in; approving asks for the access key |
| `/calendar/*` (the feed, not the `/calendar` page) | Bypass Access: long random path token |
| `/webhook/telegram` | Bypass Access: goes to telegram-service, which checks a shared secret and the sender allowlist |
| `/healthz` | Bypass Access: open |

**`/calendar` is live (session 24) and must stay outside Access.** The ingress
rules already match it. Google and Apple fetch the feed from their own servers and
cannot do the PIN flow. Its only credential is the path token, which
is `calendar_token` in the data directory (generated on first run, never logged;
the request logger prints `/calendar/[redacted]`). The URL to subscribe to is
`https://<host>/calendar/<contents of that file>.ics`. To rotate it: delete the
file, restart, and re-subscribe on each device. Print it with
`docker compose exec navi cat /data/calendar_token` - the image is `scratch`, so
read it from the volume (`docker run --rm -v navi_data:/d alpine cat /d/calendar_token`)
if exec has no `cat`. The token also sits in the cloudflared and proxy access logs
as part of the path, which is why the route sends `Cache-Control: no-store` and
`Referrer-Policy: no-referrer`; treat those logs as sensitive.

Notification actions do not appear in this table. A button tap arrives as a
callback query on `/webhook/telegram`, already authenticated by the shared secret
and already filtered by the sender allowlist (D8, D-006). There is no
session-less public action path in this service.

### Dashboard walkthrough: Access with an emailed one-time PIN

Do this **before** pointing the tunnel at navi. Replace `navi.example.com` with
your hostname and `you@example.com` with your email.

1. **Open Zero Trust.** Cloudflare dashboard → *Zero Trust* (one.dash.cloudflare.com).
   First time only: pick a team name and the Free plan (free up to 50 users).
2. **Enable the PIN login method.** *Settings → Authentication → Login methods*.
   *One-time PIN* is normally present by default; if not, *Add new* → *One-time PIN*
   → *Save*.
3. **Create the policy once, reusable.** *Access controls → Policies → Add a policy*.
   - Name: `navi-owner-only`
   - Action: **Allow**
   - Include rule: selector **Emails**, value `you@example.com`
   - Leave Require/Exclude empty. Session duration: pick e.g. 1 month, so you
     are not re-prompted constantly on the phone. Save.
   Nothing else can match: an address not on the list is never sent a code.
4. **Create the application for the whole hostname.** *Access controls →
   Applications → Add an application → Self-hosted*.
   - Application name: `navi`
   - Session duration: 1 month
   - *Add public hostname*: Domain `navi.example.com`, Path empty.
   - Policies: select `navi-owner-only`.
   - Login methods: untick everything but *One-time PIN*.
   - Save.
5. **Create the bypass policy.** *Policies → Add a policy*: name `navi-bypass`,
   Action **Bypass**, Include selector **Everyone**.
6. **Create a second application for the paths that carry their own key.** Name
   `navi-open`, policy `navi-bypass`, and these destinations on
   `navi.example.com`: `mcp`, `oauth/*`, `.well-known/*`, `calendar/*`,
   `healthz` and `webhook/telegram`. Cloudflare applies the most specific path, so
   everything else still asks for the PIN. Telegram cannot pass it: telegram-service
   protects the webhook with a shared secret and the sender allowlist.
7. **Add the tunnel's public hostname.** *Networks → Tunnels →* your tunnel →
   *Edit → Published application routes (Public Hostname) → Add*:
   Hostname `navi.example.com`, Service type `HTTP`, URL `navi:8000`.
   Then add a second route and put it **above** that one: the same hostname,
   Path `webhook/telegram`, URL `telegram-service:8000`. Add two more above it
   for the same hostname, Paths `^/metrics` and `^/internal`, both with Service
   type `HTTP_STATUS`, URL `404`. If you
   manage ingress through a local `config.yml` instead, use the rules in
   section 2 and skip this step. Save.
8. **Verify, once, by hand.**
   - Private window → `https://navi.example.com/`: you should land on a
     Cloudflare login asking for an email. Enter yours, then the 6-digit code
     from your inbox (check spam; codes expire after 10 minutes). You should
     then see the app.
   - `curl -i https://navi.example.com/mcp`: expect `401` from Navi, not a
     redirect.
   - `curl -i https://navi.example.com/api/ws/state` with no cookie: expect a
     `302` to `cloudflareaccess.com` (or `403`), **not** JSON.
   - `curl -i https://navi.example.com/metrics`: expect `404`.
   - `curl -i -X POST https://navi.example.com/internal/messages`: expect `404`.
   - `curl -i https://navi.example.com/healthz`: expect `200`.
   - Telegram: send the bot a message; it should still reply (the webhook
     is unaffected).
9. **Set the Telegram webhook**, after steps 4–8 pass, to
   `https://navi.example.com/webhook/telegram`, with telegram-service's
   `TELEGRAM_WEBHOOK_SECRET` as its `secret_token`.

Tip: if the installed PWA ever shows a login page instead of the app, open it
once in the browser to refresh the Access session; the manifest is already
fetched with credentials so it does not trip the redirect.

**`/api` carries no in-process authentication, by design.** The container trusts
that a request reaching `/api/*` came through this tunnel with an Access session
already established, which is what D-014 means by "auth is resolved before the
handler runs" and what makes one resolution endpoint serve three surfaces at no
per-surface cost. Two things follow. The Access policy for `/api/*` must
actually be applied in the dashboard before the tunnel is pointed at a real
host — an ingress rule without it publishes the resolution endpoint. And the
container port must not be reachable except through the tunnel, since anything
that can open a socket to it can resolve any occurrence by id.

Still unverified against the real tunnel: that `/api` is reachable through it at
all, and that an unauthenticated request is refused at the edge. Neither is code
work, and both are in the same class as session 7's open reachability item —
they need the real host, and they should be checked once by hand on the first
deploy rather than assumed.
