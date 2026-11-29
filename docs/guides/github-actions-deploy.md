# Deploy from GitHub Actions

Push CI-built artifacts straight to an **existing** Webor site. The Action never creates sites, DNS, or serving paths.

## One-time setup

1. Create the site in the panel (domain only). Use the setup wizard for Static, Static+API, or SSR — or add serving paths later.
2. Open the site → **CI** → **Create token**. Copy `WEBOR_TOKEN` once into the GitHub repo secret.
3. Set repository variable `WEBOR_PANEL_URL` to the panel URL:
   - Domain: `https://panel.example.com`
   - First-boot IP/port: `https://203.0.113.10:8443` (use `insecure: true` if the cert is self-signed)

## Workflow (new sites)

Prefer **`kind: static`** for `public/` and **`kind: api`** for each serving path (`backend-id` from **Serving paths**).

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
          kind: static
          path: dist
      # optional: SPA + API or SSR stub
      - uses: weborpanel/deploy-action@v1
        with:
          panel-url: ${{ vars.WEBOR_PANEL_URL }}
          token: ${{ secrets.WEBOR_TOKEN }}
          site: example.com
          kind: api
          backend-id: api   # or root for path /
          path: ./api-build
```

SSR (Next, etc.) uses the same `kind: api` against a serving path with prefix `/` (id typically `root`). Path scope is panel config; CI only needs the `backend-id`.

## Kinds

| `kind` | Site | Artifact | Notes |
|--------|------|----------|-------|
| `static` | new sites (`type: static`) | dir or zip | Extracted into `public/` |
| `api` | static + serving path | zip or binary | Requires `backend-id` |
| `node` | legacy `type: app` | dir or zip | Grandfathered; prefer a serving path |
| `binary` | legacy `type: app` | single executable | Grandfathered; prefer a serving path |

See [decision 0013](../decisions/0013-serving-paths-onboarding.md).

## Failures

- Site missing → `site not found` (create it in the panel first)
- Wrong `kind` for the site type → clear error
- Token for a different site / missing scope → 403

## Related

- [Node CI build tips](./node-ci-deploy.md)
- [Decision 0011](../decisions/0011-deploy-tokens-github-action.md)
- [Decision 0013](../decisions/0013-serving-paths-onboarding.md)
- [Deploy from URL / S3 (separate path)](../decisions/0008-deploy-url-s3.md)
