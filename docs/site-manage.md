# Tenants from a site app

A site process on the VPS can create hostnames under its zone and operate those hostnames. It does not use a panel session or a deploy token. The panel identifies the caller by Linux user (`SO_PEERCRED`) on `/run/webor/panel/site-manage.sock` (`WEBOR_MANAGE_SOCKET` inside the site unit).

The caller may change only itself and sites it created (`managed_by` equals the caller). It cannot create a zone. Zones stay in the dashboard.

## Create a hostname

| `serve` | What the visitor hits |
| --- | --- |
| `static` (default) | Caddy files in that hostname's `public/` |
| `proxy` | The whole hostname is reverse-proxied to the manager app's port. The app reads `Host`. Caddy also sets `X-Forwarded-Host`. |

New hostnames are created with HTTPS on, unless the panel was started with `-disable-https`.

Node: [`@weborpanel/sdk`](https://www.npmjs.com/package/@weborpanel/sdk). Go: [`github.com/weborpanel/webor-go`](https://github.com/weborpanel/webor-go).

```js
import { client } from '@weborpanel/sdk'

const c = client()
await c.addSubdomain('bakingo', 'proxy')
await c.setMaintenance(true, 'Back at 6', 'bakingo.example.com')
```

## What the app can do

On itself or a hostname it created:

- Status, DNS check
- Maintenance on or off, with a message visitors see on the 503 page
- Enable or disable the whole site
- Turn HTTPS on after DNS is green

Maintenance and disable are different. Maintenance answers 503 with your message and leaves processes running. Disable answers 503 with "Site disabled" and stops that site's jobs.

## What stays in the panel

The socket cannot turn HTTPS off, change one route, create or run cron, start processes, write secrets, or read logs.

A `proxy` hostname has no unit of its own. A secret file for that name is never loaded into the parent app. Keep customer data in the parent process.

See also [config-reference.md](config-reference.md) and [threat-model.md](threat-model.md).
