# Webor: Routes and Deploy Targets

Draft · Greenfield (no public installs) · Builds on [ADR 0013](../decisions/0013-serving-paths-onboarding.md) · Covers the panel, Caddy config generation, and the deploy action

## Summary

A Webor site is a domain plus an ordered list of **routes**. Each route has a stable **name** (the deploy **target**), a path prefix, and a handler (`static` or `app`). Today this is already almost true: new sites are always `type: static`, files are an implicit catch-all, and HTTP backends are serving paths. This plan makes the file catch-all an explicit named route, renames “backend id” to deploy **target**, and adds a few missing Caddy/token capabilities.

Presets (Static, Static + API, SSR) only fill in routes at setup time. No site type migration when growing from files-only to Static + API.

## Goals

- Grow from static → Static + API → extra paths without migration.
- Several routes per site; `/` is the fallback route.
- CI deploys to a named **target** (route name); tokens can later be limited per target.
- Keep create simple (domain only); power users edit routes on the Serving paths / Routes UI.

## Non-goals

- Container apps (Quadlet), templates, multi-server management.
- Atomic multi-target releases (documented risk; open for a later plan).
- Removing grandfathered `type: app` in this plan (map to one whole-host app route on read, or leave special-cased).

## Relationship to today

| Today | After this plan |
| --- | --- |
| Implicit `file_server` on `public/` when no `/` backend | Explicit static route `web` → `/` → `public/` |
| `backends[]` with auto id (`api`, `root`, …) | `routes[]` with `name` (= deploy target); `root` normalizes to `web` |
| CI `kind` + `backend-id` for APIs | CI `target` required; `kind` optional safety check only |
| Site-scoped deploy tokens | Same initially; optional per-target scope later |
| No SPA try_files for customer sites | New: `spa_fallback` on static routes |
| Path forwarded as-is to upstream | New: optional `strip_prefix` on app routes |
| One static root only | Later: multiple static route dirs |

## Route model

Each route has:

| Field | Description |
| --- | --- |
| `name` | Deploy target; unique per site (`web`, `api`, …) |
| `path` | Path prefix (`/`, `/api`, `/uploads`) |
| `handler` | `static` or `app` |
| `static.dir` | Folder served for static routes (under the site root; default `public`) |
| `static.spa_fallback` | If true, unknown paths return `index.html` (static routes only) |
| `app.runtime` | `node` or `binary` |
| `app.entry` | Node entry file or binary path |
| `app.strip_prefix` | If true, the app receives `/users` instead of `/api/users` |

## Presets (wizard, post-create)

| Preset | Routes |
| --- | --- |
| Static | `web`: `/` → static `public/` (optional SPA fallback toggle) |
| Static + API | `api`: `/api` → app; `web`: `/` → static (SPA fallback on by default) |
| SSR | `web`: `/` → app (skips file_server); confirm `public/` is not served |

## Routing rules

- **Most specific path wins.** Longer prefixes are matched before `/`. The `/` route is the fallback.
- **Extra static routes ahead of an app.** When multi-static ships, paths such as `/_next/static` can be served as files in front of an app route.
- **SPA fallback applies only to static handlers.** Otherwise an unknown `/api/...` path would return HTML instead of a 404.
- **Prefix handling is explicit.** Each app route has a strip-prefix toggle. Presets default strip **off** (match today’s forward-as-is).
- **Path overlaps are rejected.** Equal or parent/child prefixes fail validation (same as today’s `pathOverlaps`).
- **Websockets** work through the app reverse proxy (already supported).
- **Shared process across routes** is later; v1 keeps one process per app route.

Caddy configuration is generated from the route list, using one handle block per route, ordered by specificity.

## Site creation flow

1. Enter a domain (create is always `type: static`).
2. Wizard: Static | Static + API | SSR, plus the few fields that preset needs (runtime, entry, API path).
3. Routes / Serving paths tab for full editing afterward.

No create-time App type (ADR 0013).

## Deploy action

| Input | Behavior |
| --- | --- |
| `target` | Required. Route name (`web`, `api`). |
| `kind` | Optional. If set, fail when it disagrees with the target’s handler (static vs app). |
| `entry`, `node-version`, `dest`, `insecure` | Unchanged meaning; applied to the chosen target. |

The panel CI probe returns routes (name, handler, path) so the Action can pick `fs/extract` vs route deploy without requiring `kind`.

Greenfield: no `backend-id` alias. Move the Action `v1` tag when shipping.

Example workflow for Static + API:

```yaml
- uses: weborpanel/deploy-action@v1
  with:
    panel-url: ${{ vars.WEBOR_PANEL_URL }}
    token: ${{ secrets.WEBOR_TOKEN }}
    site: example.com
    target: api
    path: bin/server

- uses: weborpanel/deploy-action@v1
  with:
    panel-url: ${{ vars.WEBOR_PANEL_URL }}
    token: ${{ secrets.WEBOR_TOKEN }}
    site: example.com
    target: web
    path: dist
```

### Deploy order

Two steps are not atomic. Deploy the API first and the frontend second, so a new frontend never calls an endpoint that does not exist yet.

## Tokens

- Tokens remain site-scoped in the first milestone.
- Later: optional per-target allowlist so a frontend repo’s token cannot replace the API binary.
- Wrong site, wrong target, or wrong token returns 401 or 403. An unknown target fails with a clear error.

## New capabilities (phased)

These are **new** features, not renames of existing behavior:

1. **SPA fallback** — static unknown paths → `index.html`
2. **Strip prefix** — app sees `/users` instead of `/api/users`
3. **Multi static dirs** — several static routes with different dirs
4. **Shared process** — two path routes, one systemd unit
5. **Per-target tokens** — token limited to a subset of route names

Milestones 1–3 can ship the routes rename + Caddy + UI without multi-static, shared process, or per-target tokens. **SPA fallback should ship early** because the wizard already calls files “SPA.”

## Migration

Normalize (no legacy YAML migrators):

- Ensure a static `web` route at `/` when no route owns `/`
- App routes use names from path (`/` → `web`, `/api` → `api`)
- Grandfathered `type: app` stays special-cased for load/render; CI uses `target: web`

## Milestones

1. **Data model:** route fields, normalize/migrate backends + implicit files, `root` → `web`
2. **Caddy generation:** route list to Caddy config; SPA fallback; strip prefix; overlap validation
3. **Panel UI:** wizard presets unchanged in spirit; Serving paths shows routes/targets
4. **Deploy action:** required `target`, optional `kind`, richer `/ci` probe, README
5. **Per-target token scope** (optional follow-up in the same epic or next)
6. **Docs and landing:** Static / Static + API / SSR; examples use `target`

## Risks and open questions

- Non-atomic multi-route deploys / release groups that switch several targets together
- Target rename when CI already pins the name
- Environment variables and rollback: per target vs per site
- When to allow shared process and how the UI shows it
- Multi static dirs vs a single `public/` layout on disk

## Acceptance checks

- A static site becomes Static + API by adding one app route, with no redeploy of the static files required for the config change.
- An unknown path under `/api/*` returns a 404 from the app, not `index.html`.
- With SPA fallback on, a client route such as `/about` returns `index.html`.
- A deploy to an unknown target fails with a clear error.
- Deploy with `target: api` (no `backend-id`).
- A token limited to `web` receives 403 when deploying to `api` (when per-target tokens ship).
- The Caddy output for SSR plus later static extras matches the expected specificity ordering.

## Glossary

**SPA fallback**  
For a static SPA, only real files exist on disk. Visiting `/about` fails unless a file exists at that path. SPA fallback means: if the path is not a file, serve `index.html` so the client router can handle it. Without it, deep links and refresh break. The wizard already calls files “SPA,” but customer Caddy does not do this yet.

**Strip prefix**  
If the app route is `/api` and the browser requests `/api/users`, the process normally sees `/api/users`. With strip prefix on, Caddy removes `/api` and the app sees `/users`. Useful when the framework assumes it is mounted at `/`. Off = forward the path as-is (current behavior).

**Multi static dirs**  
Today one site has one file root (`public/`). Multi static dirs means several static routes, each with its own folder — for example `/` → `public/`, `/uploads/*` → `uploads/` — so Caddy serves those files directly instead of proxying them to an app.

**Shared process**  
Today each app path gets its own process (systemd unit). Shared process would let two routes (for example `/api` and `/hooks`) hit the same Node or binary process. Saves RAM and keeps one port; the UI must show the shared ownership clearly.

**Per-target tokens**  
Deploy tokens are site-wide today: one token can upload static files and every API. Per-target tokens optionally lock a token to specific route names (for example only `web`), so a frontend CI secret cannot replace the `api` binary.
