# Per-site Node runtime (managed or custom path)

**Status:** accepted

## Context

App sites often need Node. System `apt nodejs` is one version for the whole VPS and is awkward for CI-built Linux artifacts. Operators want either a pinned Node major or their own binary path.

## Decision

1. **GitHub builds the bundle; the VPS only runs it.** Webor does not run `npm ci` or `npm start`. systemd `ExecStart` is `<node> <entry>` (default `server.js`) so signals hit node directly. `package.json` `"scripts.start"` is for local use.
2. **Node bundle** is a directory, not one binary: the entry file, compiled output such as `dist/` when there was a build, production `node_modules`, and `package.json`. `weborpanel/node-action` asks the panel for the route's Node major, CPU arch, entry, and persist folders, then on `ubuntu-22.04` runs `npm ci`, `npm run build` when `scripts.build` exists, and `npm prune --omit=dev`. It hands that directory to `weborpanel/deploy-action`. Static sites still upload a built `dist/` with the deploy action only.
3. **Match Node ABI and arch, not the distro name.** GitHub-hosted runners are Ubuntu. The action fails when the runner arch is not the server arch (`amd64` or `arm64`). Managed Node is the official glibc tarball. Alpine/musl is out of scope. A route with no Node runtime fails the action instead of guessing a version.
4. **`runtime` on app sites and app routes:**
   - `kind: node` + `version: "22"` (major or full semver) → Webor downloads the official Node linux tarball into `/var/lib/webor/runtimes/node/<ver>/` (shared cache).
   - `kind: node` + `command: /abs/path/to/node` → bring-your-own; no download. CI still needs `version` so the action can select the same major.
   - No `runtime` → current behavior: `exec` is the full ExecStart (Go binary, etc.).
5. **ExecStart:** with Node runtime, `exec` is the script/entry (e.g. `server.js` or `./dist/index.js`). Unit becomes `ExecStart=<node> <abs-entry>` plus `PATH=<node-bin>:…`.
6. **Curated majors in UI:** 20 / 22 / 24 LTS-oriented; exact patch resolved at ensure time and recorded under the runtimes dir.
7. **Upload size** is `limits.upload_max` on the site. Empty means no cap (the default). Site Settings can set 64M, 256M, 1G, 5G, or a custom size.
8. **Zip deploy replaces the deploy root.** Serving-path, cron, and process zip deploys extract into a staging directory, then swap that tree into place. Files that are not in the zip are removed. A failed extract leaves the running tree unchanged. **Persist folders** (`routes[].persist`, example `uploads`) are kept across that replace and are never overwritten. The deploy action leaves them out of the zip. The server skips those entries on extract, moves existing persist directories into the new tree, and creates a persist directory if it is missing. Static `public/` deploys still overlay.

## Consequences

- Helper: `EnsureNodeRuntime`, site unit re-render uses resolved node path.
- `GET /api/sites/{name}/ci` returns `arch` plus each route's `runtime`, `exec`, and `persist`.
- Panel Deploy: runtime picker. CI snippet uses `node-action` for Node routes and `deploy-action` for static files.
- Native addons are built on the runner that matches the server arch and the route's Node major.
