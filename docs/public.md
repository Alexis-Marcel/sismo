# Publishing a public sismo page

sismo's page can be opened to anyone, read-only, while its MCP server stays yours. This guide
says what becomes public, what stays private, and how to put it online without opening a port.

## What public mode does

With `SISMO_PUBLIC=1` (or `-public`):

- **Open, without the token:** the page (`/`, its static files), `GET /api/*`
  (events, an event's headlines, activity, storylines, live channels, briefs) and `/robots.txt`.
- **Still behind the token:** `/mcp` (the tools and `world://rising`), every request that is not a
  `GET` (any write: 403 without the token), and the profiles (`/api/profiles`: their names and
  interests are personal, 403 without the token). sismo refuses to start in public mode without
  `MCP_TOKEN`. You still sign in your own browser once with `/?token=<token>`.
- **Rate limits, per client address, in memory:** 60 requests a minute on `/api/*`, 6 a minute on
  `/api/live/*` (each may fetch YouTube). Past them, `429 Too Many Requests` with `Retry-After`.
  At most 10,000 addresses are tracked; idle ones are forgotten first.
- **Size caps:** `?limit=` and `?per=` are lowered to 100.
- **Caching:** public API answers carry `Cache-Control: public, max-age=30`, static files
  `max-age=300`, so a CDN in front answers most requests itself.
- **No crawler surprises:** `/robots.txt` allows the page and disallows `/api/`;
  `SISMO_ROBOTS=deny` disallows everything.

## What is public, and what never is

Public answers hold news **headlines, links to the outlets, outlet names, countries, languages,
times and counts**, plus the live TV channels' public YouTube links. They never hold:

- **article text or summaries**: sismo keeps a short summary from some feeds (at most 400
  characters), used by the MCP tools only; no `/api` answer carries it;
- **watches**: what you asked sismo to watch for you lives behind MCP only; no `/api` route serves
  them;
- **profiles**, as above;
- anything about you: sismo logs no visitor data beyond Go's usual error logs.

**Legal note.** Showing a headline with a link to the source is how news aggregators work, but the
rules differ by country (in the EU, publishers' neighbouring rights cover more than very short
extracts). Public mode serves headlines and links only, never article text; check your own
country's rules before publishing, and remove a source if its publisher asks.

## Putting it online: Cloudflare Tunnel

A tunnel connects out from your machine to Cloudflare: no port opens on your router, your address
stays hidden, and Cloudflare's cache and DDoS protection sit in front.

1. Create a tunnel in the Cloudflare dashboard (Zero Trust → Networks → Tunnels), with a public
   hostname such as `sismo.example.org` pointing to `http://sismo:8080`. Copy its token into a
   file `tunnel_token` next to the compose file (`chmod 600`).
2. Start [deploy/compose.public.yaml](../deploy/compose.public.yaml) along with the usual
   `deploy/compose.yaml`:

   ```sh
   docker compose -f compose.yaml -f compose.public.yaml up -d
   ```

   It sets `SISMO_PUBLIC=1` and `SISMO_TRUST_PROXY=1`, adds `cloudflared`, and unpublishes
   sismo's port so the tunnel is the only way in from outside.
3. Keep `MCP_TOKEN`. Eriphe and your other MCP clients keep calling `/mcp` with it, through the
   tunnel or on your LAN.
4. Optionally, in Cloudflare, add a cache rule for `sismo.example.org/api/*` honouring the origin's
   `Cache-Control`, and a rate-limiting rule as a second line.

**`SISMO_TRUST_PROXY=1` only behind the proxy.** It makes sismo believe `CF-Connecting-IP` and
`X-Forwarded-For`. If sismo is also reachable directly, anyone can forge those headers to dodge the
rate limits: keep the port unpublished, or bound to `127.0.0.1`.

## Checking

```sh
curl -sI https://sismo.example.org/api/events | grep -i cache-control   # public, max-age=30
curl -s -o /dev/null -w '%{http_code}\n' https://sismo.example.org/api/profiles   # 403
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://sismo.example.org/mcp    # 401
```
