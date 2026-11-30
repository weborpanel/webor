# Deploy from GitHub Actions

Push CI-built artifacts straight to an **existing** Webor site. The Action never creates sites, DNS, or serving paths.

## One-time setup

1. Create the site in the panel (domain only). Use the setup wizard for Static, Static+API, or SSR — or add serving paths later.
2. Open the site → **CI** → **Create token**. Copy `WEBOR_TOKEN` once into the GitHub repo secret.
3. Set repository variable `WEBOR_PANEL_URL` to the panel URL:
   - Domain: `https://panel.example.com`
   - First-boot IP/port: `https://203.0.113.10:8443` (use `insecure: true` if the cert is self-signed)

## Workflow (new sites)

Deploy by **route target**. `web` is the static catch-all (`public/`); app routes use names like `api` (from **Serving paths**).

```yaml
name: deploy
on:
  push:
    branches: [main]
jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      # build your artifact…
      - uses: weborpanel/deploy-action@v1
        with:
          panel-url: ${{ vars.WEBOR_PANEL_URL }}
          token: ${{ secrets.WEBOR_TOKEN }}
          site: example.com
          target: api
          path: ./api-build
      - uses: weborpanel/deploy-action@v1
        with:
          panel-url: ${{ vars.WEBOR_PANEL_URL }}
          token: ${{ secrets.WEBOR_TOKEN }}
          site: example.com
          target: web
          path: dist
```

SSR (Next, etc.) uses `target: web` when the whole-host app route owns `/`. Deploy API targets before `web` when both change.

Optional `kind` (`static` / `app` / `api` / `node` / `binary`) is a safety check only.

## Targets

| `target` | Typical handler | Artifact | Notes |
|----------|-----------------|----------|-------|
| `web` | static (or app for SSR/`type: app`) | dir, zip, or binary | Static → `public/`; SSR/app → process |
| `api` (or other name) | app | zip or binary | Serving path under `apis/<name>/` |

See [decision 0013](../decisions/0013-serving-paths-onboarding.md) and [routes plan](../plans/routes-and-deploy-targets.md).

## Failures

- Site missing → `site not found` (create it in the panel first)
- Unknown `target` → clear error
- Optional `kind` mismatch with the route handler → clear error
- Token for a different site / missing scope → 403

## Related

- [Node CI build tips](./node-ci-deploy.md)
- [Decision 0011](../decisions/0011-deploy-tokens-github-action.md)
- [Decision 0013](../decisions/0013-serving-paths-onboarding.md)
- [Deploy from URL / S3 (separate path)](../decisions/0008-deploy-url-s3.md)
