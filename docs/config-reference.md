# Config reference

File: `/etc/webor/config.yaml` (lab: `/tmp/webor-lab/etc/config.yaml`). Prefer the panel UI for day-to-day edits; this file is the declarative twin.

```yaml
version: 1
panel:
  domain: ""          # e.g. panel.example.com — Caddy reverse-proxies to the panel listen port
  port: 0             # usually set from the panel -listen port when domain is enabled
  timezone: ""        # IANA zone for panel log display + cron/backup OnCalendar (e.g. Asia/Kolkata); empty = host OS local
sites:
  - name: example.com
    aliases: [www.example.com]   # same docroot
    type: static                 # static | app | container
    root: public
    https: false                 # set true after DNS green (panel enables TLS)
    databases:
      - id: example_com          # default = slug(name); blank on create → this
        engine: postgres         # sqlite | postgres | mariadb
      - id: notes
        engine: sqlite
    cache: valkey                # shared Valkey ACL; omit if unused
    limits:
      memory_max: 256M           # also caps builds (OOM → clear panel error)
      cpu_quota: 100%            # systemd CPUQuota; 100% = 1 core (panel: 1c, 2c, …)
      disk_quota: 10M            # default for new sites; panel presets 10M–10G
      upload_max: ""             # empty = no deploy upload cap; or 64M, 256M, 1G, 5G, 2G, …
      log_max: 200M            # max size of the active stream file before mid-day rotate
  - name: app.example.com
    parent: example.com          # subdomain: own public/, inherits DBs + cache
    type: static
  - name: api.example.com
    type: app
    exec: ./bin/server
    socket_activation: true
    idle_timeout: 15m
    # maintenance: true           # Caddy 503; site-manage SetMaintenance / panel
    # disabled: true              # soft-offline; site-manage SetEnabled(false)
    # zone: true                  # dashboard only — allow children under this hostname
    # managed_by: api.example.com # set by site-manage AddSubdomain (SDK tenants)
    # site_manage:
    #   proxy_targets: [guest.example.com]  # dashboard grant; default deny
    #   reserved_labels: [blog]             # extra AddSubdomain denials on a zone
    cron:
      - name: seed
        # schedule optional — omit for Run once only (seed/migrate)
        # times use panel.timezone (IANA) or the host OS zone — not UTC unless set to UTC
        exec: ./crons/seed/server.js
        runtime:
          kind: node
          version: "22"           # managed Node, or command: /usr/bin/node
      - name: nightly
        schedule: 0 3 * * *   # 5-field cron → systemd OnCalendar timer
        exec: ./crons/nightly/cleanup
    jobs:                         # long-running processes (queues/workers)
      - name: worker
        exec: ./processes/worker/server.js
        runtime:
          kind: node
          version: "22"
```

## Rules

- `panel.domain` must not collide with a site name or alias. Set it from the apex site’s Domains → **Panel access** UI (not as a child site).
- After Panel access is live, Domains → **Restrict public access** rewrites `-listen` in `/etc/webor/panel.env` to `127.0.0.1:<port>` and restarts `webor` (Caddy still proxies via loopback). Restore with Disable or `sudo wbr panel listen -host 0.0.0.0`.
- Children (`parent:`) cannot declare `databases` or `cache`.
- Blank database `id` on create becomes `slug(parent)`.
- Passwords are not stored in this file; they live under `state/secrets/`.
- Env values are set from Serving paths → Environment or `weborc secrets set KEY` (hidden prompt; also reads a piped value). On Environment you can paste a `.env` block or choose a `.env` file; the panel splits it into individual keys and merges with keys already on the site. One save restarts running processes. Those keys are stored in `state/secrets/<site>.env` (mode 0600) and loaded into each process, cron, and job when it starts. Revealing a value in the panel asks for your password, or your authenticator code when 2FA is on, and stays unlocked for 5 minutes in that session. Setting, deleting, revealing, and secret-file uploads show on the Activity page by key or file name; values are never logged.
- A credential file that cannot fit on one env line is uploaded on Serving paths → Environment, or with `weborc secrets put-file`. Webor keeps the canonical copy at `state/secrets/<site>.files/<name>` (mode 0600) and a site-readable copy at `/srv/sites/<site>/secret-files/<name>`. Set the process env key, for example `FIREBASE_CREDENTIALS`, to that runtime path. The panel lists name, size, and path and does not reveal the file again. Proxy hostnames have no process, so they cannot hold a secret file. Backups include both copies.
- `cron:` oneshots live under `crons/<name>/`; `jobs:` (Processes UI) under `processes/<name>/`. Both need systemd; timers need `timers.target` (`wbr doctor` checks it).
- Panel tabs **Crons** / **Processes** edit these via HTTP API (no step-up approval).
- **Limits:** panel Settings offers presets for memory, CPU, and disk, plus an upload size (No limit, or 64M / 256M / 1G / 5G, or any custom size such as `2G`). Disk default for new sites is `10M`; disk presets run through `10G`. Upload size defaults to no cap. Changing memory or CPU rewrites site units (routine helper op, no approval).
- **Persist:** `routes[].persist` (and `cron` / `jobs` `persist`) lists directories a zip deploy keeps, relative to that deploy root. The rest of that root is replaced by the zip. A failed extract leaves the current tree in place. Example: `uploads`. Edit route folders under Serving paths → Settings. Static `public/` deploys still overlay.
- **HTTPS:** `https: true` is set by the panel after a green DNS checklist, not by hand-editing on a live box unless you know you will reload Caddy.
- **Maintenance:** `maintenance: true` makes Caddy answer **503** and leaves app processes running. The built-in page shows `maintenance_message` when set. `errors/maintenance.html` replaces that page.
- **Disabled:** `disabled: true` is separate. Caddy answers **503** with a “site disabled” page (not the maintenance message) and app jobs are stopped. Set either flag from the panel or the site-manage socket, not by hand on a live box unless you reload Caddy.
- **Zones:** `zone: true` (dashboard / Domains UI only; SDK never sets it) lets a child of an apex host its own children (e.g. `api.dev.example.com` under `dev.example.com`). Zones sit one level under apex. Children still inherit databases/cache from the ultimate apex.
- **managed_by:** stamped by site-manage `AddSubdomain` to the creating site. Empty means dashboard/YAML-created. SDK may mutate only itself or sites with `managed_by` equal to the caller under its zone root.
- **Site-manage socket:** `webor` listens on `/run/webor/panel/site-manage.sock` (override `-site-manage-socket`, or `-` to disable). Auth is `SO_PEERCRED`. Create tenants under the caller’s zone root; manage ops accept optional `site` for a managed tenant. `AddSubdomain` takes optional `serve`: `static` (default, Caddy `public/`) or `proxy` (whole host → caller app port, or `upstream_site` when granted, `exec: upstream`, no local unit, no Linux user). Optional `upstream_site` is allowed only for the caller or a hostname in that site's `site_manage.proxy_targets`. New tenants get `https: false`; the socket can turn HTTPS on after DNS is green, and can enable, disable, or `RemoveSubdomain` a managed tenant. Reserved labels (`www`, `api`, `admin`, …) are rejected. `AddSubdomain` is rate-limited per caller. Turning HTTPS off, changing one route, cron, processes, secrets, and reading logs are panel-only. SDKs: [`weborpanel/webor-go`](https://github.com/weborpanel/webor-go), [`@weborpanel/sdk`](https://github.com/weborpanel/sdk). Details: [site-manage.md](site-manage.md). Not exposed: zones, unmarked siblings, delete-with-data, tokens, backups, package installs, panel listen, approvals, disable HTTPS, route edits, cron, processes, secrets, log tail.
- **Backups:** repository credentials and schedule live in helper state / secrets, not as a full dump in this YAML sketch. Configure from Panel → Backups. Optional `backup.include_logs: true` stages site `logs/` and `/var/log/webor` (default off).
- **Logs:** site streams live under `/srv/sites/<domain>/logs/`; backup runs under `/var/log/webor/backup.log`. `limits.log_max` is the active-file size threshold for rotation (see site Logs and the run log on Backups).
- **Routes** (`routes:` — static files and/or app processes) are managed from **Serving paths**; app units bind `PORT`/`HOST` injected by Webor. See [routes plan](plans/routes-and-deploy-targets.md).

## Related

- [install.md](install.md) — first boot and day-2 ops
- [dns-https.md](dns-https.md) — when to flip `https`
- [troubleshooting.md](troubleshooting.md) — when reconcile or units misbehave
- [threat-model.md](threat-model.md) — site-manage trust boundary
