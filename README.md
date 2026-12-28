# Webor

[![CI](https://img.shields.io/github/actions/workflow/status/weborpanel/webor/ci.yml?branch=main&label=CI)](https://github.com/weborpanel/webor/actions/workflows/ci.yml)
[![Stable](https://img.shields.io/github/v/tag/weborpanel/webor?sort=semver&filter=!*beta*&label=stable)](https://github.com/weborpanel/webor/releases)
[![Go](https://img.shields.io/github/go-mod/go-version/weborpanel/webor)](go.mod)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-webor.dev-2b3fd6)](https://webor.dev/docs/)
[![Discussions](https://img.shields.io/badge/discussions-join-2b3fd6?logo=github)](https://github.com/weborpanel/webor/discussions)

Lightweight, non-Docker hosting panel for a VPS owner who wants to run several
sites and apps: static sites (with build commands), native Node/Go/Rust apps,
databases, and cache — with automatic SSL, per-site isolation, and cron. A site
app can open customer hostnames itself over the site-manage socket.

The panel being down must never mean the sites are down. Caddy and site units
run independently of the panel process.

**Status:** Install via `https://webor.dev/install` (defaults to the **stable**
channel; `--channel beta` for prereleases). Milestone 0–5 lab-complete;
Milestone 6 release gate done. Podman containers deferred. Not a 1.0.

## Binaries

| Binary | Role |
| ------ | ---- |
| `webor` | Panel daemon (API + embedded UI) |
| `webor-helper` | Root helper (typed IPC allowlist) |
| `wbr` | Admin CLI on the VPS (approvals, updates, recovery, diagnostics) |
| `weborc` | Laptop client (`login`, `validate`, `secrets`, `apply` for `webor.yaml`) |

## Paths (production)

| Item | Path |
| ---- | ---- |
| Config | `/etc/webor/config.yaml` |
| Runtime state | `/var/lib/webor/` |
| Site data | `/srv/sites/<domain>/` |

## Repository layout

```
cmd/           webor, webor-helper, wbr, weborc (spike-* are lab prototypes)
internal/      config, manifest, reconcile, providers, sitemanage, secretfiles, api, ipc, ui, …
web/           SvelteKit frontend (static export; embedded via make web)
install/       install.sh, public bootstrap, weborc installer, systemd unit templates
brand/         logo SVGs and color tokens
skills/        webor-setup agent skill (published at webor.dev/skills/)
docs/          operator docs, llms.txt + webor.schema.json, plan, spike decisions
test/          isolation and e2e tests (later)
```

## Development

Requires Go matching `go.mod` and Node 20+.

```bash
make test
make web && make build   # embed UI, then Go binaries
# Lab (Debian VM):
make lab-start           # helper + caddy + panel on :8787 / :8080
# Or production-shaped install:
sudo ./install/install.sh --yes --bin-dir ./bin
```

Operator docs: [docs/install.md](docs/install.md), [docs/dns-https.md](docs/dns-https.md),
[docs/config-reference.md](docs/config-reference.md), [docs/site-manage.md](docs/site-manage.md),
[docs/troubleshooting.md](docs/troubleshooting.md), [docs/threat-model.md](docs/threat-model.md).
Index: [docs/README.md](docs/README.md). Public docs: [webor.dev/docs](https://webor.dev/docs/).

Dev: [docs/plan.md](docs/plan.md), [docs/dev/virtualbox-debian13.md](docs/dev/virtualbox-debian13.md),
[docs/dev/lab-ssh-testing.md](docs/dev/lab-ssh-testing.md).

## Community

If Webor is useful to you, please star this repo. It helps other developers
find it. Questions, ideas, and show-and-tell go in
[GitHub Discussions](https://github.com/weborpanel/webor/discussions). Bugs go in
[Issues](https://github.com/weborpanel/webor/issues).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Apache License 2.0. See [LICENSE](LICENSE).

## Security

See [SECURITY.md](SECURITY.md) for private vulnerability reporting (`i+webor_sec@rp01.in`).
