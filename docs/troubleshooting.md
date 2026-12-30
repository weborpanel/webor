# Troubleshooting

Quick fixes for common Webor install and runtime issues. Paths assume a production install (`/etc/webor`, `/var/lib/webor`, `/srv/sites`).

## First checks

```bash
sudo wbr doctor
sudo systemctl status webor webor-helper webor-caddy --no-pager
sudo journalctl -u webor -u webor-helper -u webor-caddy -n 80 --no-pager
# Site app/cron/API/access logs (files): panel → site Logs, or:
#   /srv/sites/<domain>/logs/
# Backup runs: panel → Logs, or /var/log/webor/backup.log
```

Confirm the panel listen port (sidebar or `systemctl show webor -p Environment`) and that the helper socket exists under `/var/lib/webor/`.

## Install / first boot

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| Bootstrap curl fails | Network, DNS, or GitHub unreachable | Retry; or download the tarball from [guides/release-github.md](guides/release-github.md) and `sudo ./install/install.sh --yes --bin-dir .` |
| Install aborts on PTR | Lab / dynamic IP without reverse DNS | Re-run with `--skip-ptr` |
| No setup token printed | Panel already initialized, or journal scrolled away | `sudo journalctl -u webor -b --no-pager \| grep -i token`; if already set up, use login or `sudo wbr recover` |
| Setup URL refuses connection | Firewall or wrong port | Open the high panel port; check `systemctl status webor` |

## DNS and HTTPS

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| Check DNS stays red | A/AAAA not pointing at this VPS | Set records to the public IP; wait for TTL; re-check. Panel needs `-expected-a <public-ip>` |
| CAA blocks issuance | Restrictive CAA without Let's Encrypt | Add a CAA allowing `letsencrypt.org`, or remove CAA |
| Enable HTTPS greyed out / fails | Panel started with `-disable-https`, or DNS not green | Drop `-disable-https` on real VPS; fix checklist first |
| Browser shows HTTP-only after enable | Caddy reload failed, or port 443 closed | `sudo systemctl status webor-caddy`; open 80/443; `sudo journalctl -u webor-caddy -n 50` |
| Cert renewals fail | Port 80 blocked, or DNS drifted | Keep 80 open for ACME; re-run DNS check |

See [dns-https.md](dns-https.md).

## Panel access on a domain

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| `panel.example.com` 502 / connection refused | Panel unit down, or panel domain not reconciled | `sudo systemctl restart webor`; confirm Domains → Panel access is Enabled |
| Locked out after Restrict public access | DNS/Caddy broken while panel is localhost-only | On the VPS: `sudo wbr panel listen -host 0.0.0.0`, then open `http://IP:PORT` from sidebar/`panel.env` |
| High port works, hostname does not | DNS for the panel label not green | Point A/AAAA for the label; Check DNS |
| Want IP:port again after locking | Intentional localhost bind | Domains → Disable Panel access, or `sudo wbr panel listen -host 0.0.0.0` |

## Sites and deploys

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| Site 403 on static files | Permissions under `public/` | Deploy/upload again via the panel (helper sets modes); avoid root-owned files in `public/` |
| Build OOM / “killed” | `memory_max` too low for the build | Settings → raise Memory; rebuild. Other sites should keep serving |
| App / API never listens | Binary not binding `PORT`/`HOST`, or unit failed | Check site journal in the panel; for API backends ensure the process uses the injected `PORT` |
| Cron timer missing | `timers.target` unavailable | `sudo wbr doctor`; enable systemd timers |
| Cron / Node app `status=203/EXEC` or `Permission denied` on `/var/lib/webor/runtimes/node/…` | State dir not traversable (`0750`/`0770`), or SELinux `var_lib_t` on the binary | `sudo chmod 755 /var/lib/webor`; on Enforcing also `sudo chcon -R -t bin_t /var/lib/webor/runtimes/node/*/bin`. Fixed in ≥0.1.0-beta.2 (helper no longer re-locks the state dir on restart) |
| App/API `connect ENOENT/EACCES …/site-manage.sock` | Stale unit path, or panel sock not listening | ≥0.1.0-beta.50: sock is `/run/webor/panel/site-manage.sock`; rewrite site units; `ls /run/webor/panel/site-manage.sock` |
| Backend `226/NAMESPACE` on site-manage path | `ReadWritePaths` pointed at a missing sock file | Use dir `/run/webor/panel` in site `ReadWritePaths` (beta.50+); rewrite/restart the backend |
| Delete site with data stuck pending | Approval not consumed | On the VPS: `sudo wbr approve` to pick from the list, or `sudo wbr approve <id>` |

## Databases and cache

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| Add Postgres/MariaDB asks for install | Server packages not present | **Databases** → Install, then `sudo wbr approve` |
| Database browser password | Used only by the panel browser | Rotate from the site Databases page; update app env if you pasted a password URL |
| Cache attach fails | Valkey/Redis not installed or not running | **Databases** → Install Valkey and approve; check `systemctl status valkey` / `redis` |

## Backups

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| S3 configure / run fails | Missing `restic`, bad S3 creds, or wrong endpoint | `apt install restic` or `dnf install epel-release restic`; verify bucket/region/keys |
| Download or restore fails with a password error | Wrong password, or the file is not a Webor backup | Use the password chosen when the file was downloaded. Open a copy with `age -d` only if you need the inner archive |
| Restore shows no sites | S3 is not configured, or the snapshot has no sites | Use **Restore from file**, or take a backup after the sites exist |
| Restore pending | Destructive op needs console approval | `sudo wbr approve` |
| After restore, routes wrong | Rare reconcile miss | `sudo systemctl reload webor-caddy` or restart panel; Webor normally reloads Caddy and re-ensures units after restore |

## Upgrades

Re-run the public bootstrap (or `install.sh` from a checkout). Units and sites keep serving while `webor` restarts; Caddy is independent.

```bash
curl -fsSL https://webor.dev/install | sudo bash
# or from git:
make web build && sudo ./install/install.sh --yes --skip-ptr --bin-dir ./bin
sudo systemctl restart webor-helper webor
```

Bootstrap defaults to **stable**. For beta: `curl -fsSL https://webor.dev/install | sudo bash -s -- --channel beta`. `WEBOR_CHANNEL=… curl … | sudo bash` does **not** set the channel for `sudo bash` — put `--channel` after `bash -s --`, or `sudo env WEBOR_CHANNEL=… bash`.

Prefer in-place updates:

```bash
wbr update check
sudo wbr update apply
# switch channel (persists WBR_CHANNEL):
sudo wbr update apply -channel stable -save-channel
sudo wbr update apply -channel beta -save-channel
```

Channel is read from `WBR_CHANNEL` in `/etc/webor/panel.env` (set by bootstrap `--channel` or `-save-channel`). Account → Updates can pick a channel, check, and request approval; apply stays root CLI.

After apply, helper refreshes `webor-caddy.service` (`ReadWritePaths` includes
`/srv/sites`) and re-renders Caddy with per-site `access.log`.

**Caddy failed: cannot open `/srv/sites/…/logs/access.log`** — unit missing
`/srv/sites` in `ReadWritePaths`, or Caddy stayed **failed** after a unit fix
(`try-restart` does not recover failed units). Immediate recovery:

```bash
sudo grep ReadWritePaths /etc/systemd/system/webor-caddy.service
# expect: … /srv/sites
curl -fsSL https://raw.githubusercontent.com/weborpanel/webor/main/install/webor-caddy.service \
  | sudo tee /etc/systemd/system/webor-caddy.service >/dev/null
sudo mkdir -p /srv/sites/tbts.in/logs
sudo systemctl daemon-reload
sudo systemctl restart webor-helper webor-caddy
sudo systemctl is-active webor-caddy
sudo journalctl -u webor-caddy -n 30 --no-pager
```

Then refresh binaries if needed: `curl -fsSL https://webor.dev/install | sudo bash`

If the UI looks stale, hard-refresh the browser. Version appears in the panel sidebar (`Webor <version>`).

## Recovery

| Need | Command |
| --- | --- |
| Reset admin / unlock after lockout | `sudo wbr recover` (follow prompts; TOTP re-enroll if used) |
| Pending approvals | `sudo wbr approve` (pick from the list) or `sudo wbr approve <id>` |
| Config sanity | Inspect `/etc/webor/config.yaml`; see [config-reference.md](config-reference.md) |

## Still stuck

Collect `wbr doctor` output, the three unit journals, Webor version from the sidebar or `webor -version` if available, and whether this is Debian/Ubuntu or Alma. Prefer private reports for anything that looks like privilege escalation — see [SECURITY.md](../SECURITY.md).
