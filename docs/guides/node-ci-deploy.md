# Deploy Node apps (CI-built artifacts)

Webor runs `node <entry>` with a managed or custom Node binary (decisions 0007 / 0009). **Build on GitHub Actions** (Linux) so native addons match the VPS; deploy the bundle and start the process.

For **pushing builds to a public S3 bucket** and (planned) **Deploy from URL**, see [deploy-url-s3.md](./deploy-url-s3.md) and [decision 0008](../decisions/0008-deploy-url-s3.md).

**New sites:** create a domain, then add a **serving path** (setup wizard Static+API or SSR, or Serving paths → Add path). Ship with `kind: api` + `backend-id` ([decision 0013](../decisions/0013-serving-paths-onboarding.md)).

Legacy **`type: app`** sites still use Deploy + `kind: node` / `binary`.

## Panel setup (recommended)

1. Create a site (domain only).
2. Setup wizard → **Static + API** (`/api`) or **SSR** (`/`), or add a path under **Serving paths**.
3. Set runtime to Node (managed 20/22/24 or custom path) and entry (e.g. `server.js`).
4. Mint a CI token; deploy the Linux-built bundle with the Action.

## Example GitHub Actions workflow

```yaml
name: build-and-deploy
on:
  push:
    branches: [main]
jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-node@v4
        with:
          node-version: "22"
          cache: npm
      - run: npm ci
      - run: npm run build
      - run: npm prune --omit=dev
      - uses: weborpanel/deploy-action@v1
        with:
          panel-url: ${{ vars.WEBOR_PANEL_URL }}
          token: ${{ secrets.WEBOR_TOKEN }}
          site: example.com
          kind: api
          backend-id: api
          path: ./
```

For SSR with path `/`, use the stub id (often `root`) as `backend-id`. The Action probes the site first (fails if missing). Do not auto-create the site from CI.

## What fails

- `node_modules` built on macOS/Windows with native addons → rebuild on `ubuntu-latest`.
- Node major on the VPS ≠ the major used in CI.
