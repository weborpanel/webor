# Tenants from a site app

A site process on the VPS can create hostnames under its zone and operate those hostnames. It does not use a panel session or a deploy token. The panel identifies the caller by Linux user (`SO_PEERCRED`) on `/run/webor/panel/site-manage.sock` (`WEBOR_MANAGE_SOCKET` inside the site unit).

The caller may change only itself and sites it created (`managed_by` equals the caller). It cannot create a zone. Zones stay in the dashboard.

## Create a hostname

| `serve` | What the visitor hits |
| --- | --- |
| `static` (default) | Caddy files in that hostname's `public/` |
| `proxy` | The whole hostname is reverse-proxied to the manager app's port, or to `upstream_site` when that site is the caller or listed in the caller's dashboard `site_manage.proxy_targets`. The app reads `Host`. Caddy also sets `X-Forwarded-Host`. Proxy tenants have no Linux user. |

New hostnames are created with HTTPS off. Run `DNSCheck`, then `SetHTTPS` after the checklist is green. Lab mode (`-disable-https`) stays HTTP-only.

Reserved labels such as `www`, `api`, `app`, `admin`, and `guest` are rejected. Extra labels can be set on the zone in the dashboard.

Node: [`@weborpanel/sdk`](https://webor.dev/docs/sdk/node/). Go: [`github.com/weborpanel/webor-go`](https://webor.dev/docs/sdk/go/).

```js
import { client } from '@weborpanel/sdk'

const c = client()
await c.addSubdomain('bakingo', 'proxy')
await c.addSubdomain('fern-valley', { serve: 'proxy', upstreamSite: 'guest.example.com' })
await c.removeSubdomain('fern-valley')
await c.setMaintenance(true, 'Back at 6', 'bakingo.example.com')
```

## What the app can do

On itself or a hostname it created:

- Status, DNS check
- Maintenance on or off, with a message visitors see on the 503 page
- Enable or disable the whole site
- Turn HTTPS on after DNS is green
- Remove a hostname it created (`RemoveSubdomain`)

Maintenance and disable are different. Maintenance answers 503 with your message and leaves processes running. Disable answers 503 with "Site disabled" and stops that site's jobs.

## What stays in the panel

The socket cannot turn HTTPS off, change one route, create or run cron, start processes, write secrets, or read logs.

A `proxy` hostname has no unit of its own. A secret file for that name is never loaded into the parent app. Keep customer data in the parent process. Caddy still writes that hostname's access log, so the log directory is group-owned by `caddy` even though no site Linux user exists.

The panel still lists these hostnames. For a managed proxy tenant it shows Overview, Domains & SSL, Logs, and Settings, and it marks the site as managed by the creating app. File upload, serving paths, cron, processes, databases, cache, and deploy stay hidden because that hostname has no local site tree or unit.

See also [config-reference.md](config-reference.md) and [threat-model.md](threat-model.md).
