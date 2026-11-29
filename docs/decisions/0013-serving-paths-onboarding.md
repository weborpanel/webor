# Files + serving paths (no create-time app type)

**Status:** accepted

## Context

Create-time **static vs app** forced operators to pick a hosting kind that frameworks (SPA, SPA+API, SSR/Next) do not expose cleanly. A parallel **Deploy** tab duplicated GitHub Action shipping (`kind: node|binary` on `type: app` vs `kind: api` on static backends). Decision 0009 already defined hybrid static + path backends; this decision makes that the **only** onboarding path for new sites.

## Decision

1. **Create site = domain only.** New sites are always `type: static` with `public/`. The panel rejects `type: app` on create. Existing `type: app` sites remain supported (grandfathered).
2. **Serving model = files + optional HTTP backends** (serving paths). SPA vs SSR is **path scope**, not a site type:
   - Files only → `public/` (`kind: static` in CI)
   - SPA + API → `public/` + backend prefix `/api` (or other non-root paths)
   - SSR / whole-host process → backend prefix `/` (Caddy skips `file_server`; warn before save)
3. **Setup wizard** (post-create): Static | Static+API | SSR creates named stubs (`api` on `/api`, `web` on `/`) that CI replaces. Same add-path wizard as the Serving paths tab.
4. **Nav:** **Serving paths** replaces the API tab for static sites. The **Deploy** tab is removed from nav (legacy `/deploy` URL may remain for grandfathered `type: app` deep links / CI).
5. **CI for new sites:** `kind: static` and `kind: api` (+ `backend-id`) only. `kind: node|binary` remain for grandfathered app sites; new docs/snippets do not offer them.

## Consequences

- Panel copy speaks in Static / Static+API / SSR and serving paths, not “convert to app.”
- Claiming `/` requires an explicit confirmation that `public/` will not be served.
- Deploy-action and CI tab snippets follow backends present on the site, not create-time type.
