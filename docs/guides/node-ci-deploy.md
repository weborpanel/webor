# Deploy Node apps (CI-built bundles)

Webor runs `node <entry>` with a managed or custom Node binary (decision 0007). **GitHub builds the bundle. The VPS does not run npm.**

The bundle is the entry file (default `server.js`), build output such as `dist/` when the app has a build, production `node_modules`, and `package.json`.

For **pushing builds to a public S3 bucket** and (planned) **Deploy from URL**, see [deploy-url-s3.md](./deploy-url-s3.md) and [decision 0008](../decisions/0008-deploy-url-s3.md).

**New sites:** create a domain, then add a **serving path** (setup wizard Static+API or SSR, or Serving paths → Add path). Ship with required **`target`** ([decision 0013](../decisions/0013-serving-paths-onboarding.md), [routes plan](../plans/routes-and-deploy-targets.md)).

Legacy **`type: app`** sites still use `target: web`.

## Panel setup

1. Create a site (domain only).
2. Setup wizard → **Static + API** (`/api`) or **SSR** (`/`), or add a path under **Serving paths**.
3. Set runtime to Node (managed 20/22/24 or custom path) and entry (e.g. `server.js`). A custom node path still needs `runtime.version` so CI can install that major.
4. On the route settings, list folders to keep, such as `uploads`. Deploy keeps those folders and replaces the rest of the deploy directory.
5. Upload size defaults to **No limit** (site Settings). Set a cap there if you want one.
6. Mint a CI token. Use `ubuntu-22.04` and the same CPU arch as the VPS.

## Example GitHub Actions workflow

`weborpanel/node-action` probes the panel, runs `npm ci`, runs `npm run build` when `package.json` has `scripts.build`, runs `npm prune --omit=dev`, then calls the deploy action.

```yaml
name: build-and-deploy
on:
  push:
    branches: [main]
jobs:
  deploy:
    runs-on: ubuntu-22.04
    steps:
      - uses: actions/checkout@v4
      - uses: weborpanel/node-action@v1
        with:
          panel-url: ${{ vars.WEBOR_PANEL_URL }}
          token: ${{ secrets.WEBOR_TOKEN }}
          site: example.com
          target: api
          path: .
```

For SSR with path `/`, use `target: web`. Static files stay on `weborpanel/deploy-action` with `path: dist`. The action probes the site first (fails if missing). Do not auto-create the site from CI.

## What fails

- Runner CPU arch ≠ the VPS (`amd64` / `arm64`). The action does not cross-compile.
- The route has no Node runtime, or a custom node binary with no `version`.
- Missing `package-lock.json` (`npm ci` needs it).
- The entry file is missing after the build.
- `node_modules` built on macOS/Windows. This action rebuilds on Linux.
