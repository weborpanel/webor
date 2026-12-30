# Install Webor (native VPS)

Target: Debian 12+/13, Ubuntu 22.04+, or AlmaLinux 9 with systemd. No Docker for the core path.

AlmaLinux 9 notes: install Caddy to `/usr/bin/caddy` (or use the public bootstrap, which downloads the official binary). SELinux Enforcing is supported for panel + static sites; see [dev/almalinux9-ec2.md](dev/almalinux9-ec2.md). Package installs use `dnf` automatically.

## Quick path (public bootstrap)

Bootstrap defaults to the **stable** channel.

```bash
curl -fsSL https://webor.dev/install | sudo bash
# no PTR / lab:
curl -fsSL https://webor.dev/install | sudo bash -s -- --skip-ptr
# beta channel (flag after bash -s — env vars before curl do not reach sudo):
curl -fsSL https://webor.dev/install | sudo bash -s -- --channel beta
```

The installer prints numbered steps. On a terminal it also shows a spinner and download progress so long waits are visible.

Releases: [guides/release-github.md](guides/release-github.md).

## From a git checkout

```bash
cd /path/to/webor
make web build
sudo ./install/install.sh --yes --skip-ptr --bin-dir ./bin
```

First boot prints a one-time setup token. Open the panel URL (high port until you set a panel domain), complete setup (email + password), then log in.

## After setup

1. **Add a site** (Sites → Add) — creates the Linux user and `/srv/sites/<domain>/`.
2. **Panel access (optional):** on the apex site → **Domains** → **Panel access**, choose a label (`panel`, `cp`, …) and Enable. Point A/AAAA for `label.yourdomain` at the VPS, use **Check DNS**, then open that hostname. Caddy reverse-proxies to the panel. When DNS is green, **Restrict public access** opens the hostname in a new tab — confirm it loads, then approve to bind the panel to localhost (public IP:port stops working). Disable Panel access (or `sudo wbr panel listen -host 0.0.0.0`) restores the high-port fallback.
3. **Sites:** create a domain (always file-based). Use the post-create setup wizard for Static, Static+API, or SSR. **Files** browses `public/` — upload, multi-select copy/cut/paste/move, extract zip/tar, edit text, preview images. SQLite lives under `data/`, not in Files. **Serving paths** attaches HTTP processes (`/api`, `/`, …). Legacy `type: app` sites still use **Deploy**.
4. **DNS:** point A/AAAA at the VPS; use the site DNS checklist until it is green.
5. **HTTPS:** on a real VPS, run the panel **without** `-disable-https` and with `-expected-a <public-ip>`. When DNS is green, click **Enable HTTPS** on the site page.
6. **Database:** sqlite adds immediately. For Postgres/MariaDB, open **Databases**, click **Install** if the engine is missing, and approve with `sudo wbr approve` (or `sudo wbr approve <id>`). Then add the database on the site and approve again. You can still install the packages by hand (`apt` on Debian/Ubuntu, `dnf` on Alma/RHEL).
7. **Cache:** on **Databases**, install Valkey if needed and approve, then parent site → Cache → Attach. Keys use the prefix `wbr_<slug>:`.
8. **Serving paths:** site → **Serving paths** → Add path (or setup wizard). Deploy a binary/Node bundle that binds to `PORT`/`HOST` (Webor injects them — you never pick a port). Use `/api` beside `public/`, or `/` for SSR (warns that `public/` will not be served). `weborc apply` can create a `runtime: binary` route from `webor.yaml`. Optional extra paths (e.g. `/ws`) and WebSocket toggle are panel-only.
9. **Crons / Processes:** site → **Crons** (one-shot seed/migrate + optional schedule) or **Processes** (background queues). Artifacts land in `crons/<name>/` and `processes/<name>/` (not under `public/`). Needs systemd; `wbr doctor` checks `timers.target` for scheduled cron.
10. **Backups:** Panel → **Backups**.
    - **Without S3:** **Download backup file**, choose a password (at least 8 characters; Webor does not store it). The file is `.tar.gz.age`. To move sites, install Webor on the new VPS, install the database engines those sites use, then **Restore from file**, enter the password, pick the sites, and approve with `sudo wbr approve`.
    - **With S3:** install restic as root (`apt install restic` or `dnf install epel-release restic`), then configure the bucket. Snapshots can be scheduled. Downloads from a snapshot also ask for a password. Restore picks sites from a snapshot and needs `sudo wbr approve`.
    After a restore, Webor reloads Caddy and re-ensures app units so HTTPS and routes match the restored config.

## Lab (VirtualBox)

```bash
make lab-stop; make web build; make lab-start
```

Panel: `http://127.0.0.1:8787/` (NAT forward). Lab keeps HTTPS disabled; use Host-header HTTP on `:8080` for sites.

## Upgrade / restart

Preferred (version-aware, checksummed):

```bash
wbr update check                 # any user
sudo wbr update apply            # root; uses WBR_CHANNEL from /etc/webor/panel.env
sudo wbr update apply -channel beta -save-channel
```

`wbr update apply` installs release binaries **and** refreshes host systemd units
(from the tarball / embedded copies), restarts `webor-helper` / `webor` /
`webor-caddy` when needed, then re-renders site units and `caddy.json` (access
logs). From beta.9 onward you should not need a manual unit edit after apply.
Apply prints numbered steps on stderr; a terminal also shows download progress.

Or re-run the public bootstrap:

```bash
curl -fsSL https://webor.dev/install | sudo bash
```

```bash
sudo systemctl restart webor-helper webor
# Caddy only if needed:
sudo systemctl restart webor-caddy
# lab:
make lab-restart
```

Sites keep serving while the panel restarts; Caddy and site units are independent. Version string is in the panel sidebar / Account → Updates.

## More docs

| Guide | Topic |
| --- | --- |
| [dns-https.md](dns-https.md) | DNS checklist, Let's Encrypt, panel hostname |
| [config-reference.md](config-reference.md) | `/etc/webor/config.yaml` |
| [troubleshooting.md](troubleshooting.md) | Common failures |
| [threat-model.md](threat-model.md) | Helper trust boundaries (beta) |
| [guides/release-github.md](guides/release-github.md) | Public release URLs and publish |
