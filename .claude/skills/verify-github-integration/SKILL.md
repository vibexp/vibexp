---
name: verify-github-integration
description: End-to-end verification of the GitHub App integration against a locally running VibeXP backend. Covers registering and connecting an App for a team or an organization, webhooks, the override policy, and blueprint import (epic #334) — import fidelity, provenance, multi-file skill companions, re-import semantics, and path lifecycle. Use when asked to verify the GitHub integration, after changing the importer or blueprint-sync code, or before a release that touches GitHub features.
---

# Verify GitHub integration (blueprints)

Run the live verification that closed epic #334 against a local backend and a
real GitHub App. Creating and
installing the App need a browser; everything else goes through the public REST
API.

Work through the phases in order. Report a per-phase pass/fail summary at the
end; on any failure, include the failing assertion and the relevant backend log
lines (`Failed to import blueprint` entries carry the underlying error).

## Phase 0 — Prerequisites (check ALL before doing anything else)

Stop and tell the user exactly what is missing rather than improvising:

1. **A GitHub App to test with.** Apps are registered per team or per
   organization and stored in the database; `config.yaml` and `.env` hold no
   GitHub App keys. You need the App's ID, slug, client ID, a client secret and
   a private key (`.pem`), kept in files outside the repository with mode 600.
   Never print them or ask for them in the chat. To create one, open
   `https://github.com/organizations/<org>/settings/apps/new` (or
   `/settings/apps/new`), which can be prefilled with the query parameters
   `name`, `url`, `callback_urls[]`, `request_oauth_on_install=true`,
   `public=false`, `webhook_active=false`, `contents=read` and `metadata=read`.
   GitHub asks the owner to confirm with 2FA first. A private App can only be
   installed on the account that owns it. Keys and client secrets are on the
   App's *Credentials* page.
   - Callback URL for a team: `<app origin>/teams/{team_id}/settings/integrations/github`
   - Callback URL for an organization: `<app origin>/organization/settings/github`
   - "Request user authorization (OAuth) during installation" must be on.
   - One App can be registered once per instance: testing a team's own App next
     to the organization's needs two Apps.
2. **The App is installed somewhere useful.** The installation must cover at
   least one repository containing AI config files (`CLAUDE.md`, `.claude/`,
   `.cursor/`, `AGENTS.md`). Ideally one repo has a **multi-file Agent Skill**
   (a `.claude/skills/<name>/` directory with `SKILL.md` plus companion files,
   nested subdirectories being a bonus) — that is what exercises the
   companion-import path. Phase 2 discovers this via the API; if no suitable
   repo exists, ask the user to pick or create one.
3. **Toolchain:** `docker`, `air`, `make`, `python3`, `openssl` on PATH, and
   `pre-commit` if you will end up committing anything.
4. **Backend up and healthy:** `make backend-run-dev` (run it in the
   background), then poll `http://localhost:8080/health`.
5. **Dev-DB schema sanity.** A dev database migrated before a migration
   renumbering can claim to be current while missing columns. Verify:

   ```sh
   docker exec backend-postgres-1 psql -U vibexp_app -d vibexp_io -tAc \
     "select count(*) from information_schema.columns where table_name='blueprints' \
      and column_name in ('path','raw_content','content_sha','source_repo', \
      'source_commit_sha','source_blob_sha','imported_at','source_content_sha');"
   ```

   Expect `8`. If not (symptom during import: `column "path" of relation
   "blueprints" does not exist`), the dev DB predates the current migration set
   — with the user's consent, stop the stack, delete the `backend_postgres_data`
   volume (keep `backend_tei_data`; it holds the ~670MB embeddings model), and
   restart so migrations run from scratch.

## Phase 1 — Session and API key

- Dev login: `POST /api/v1/auth/dev/login` with
  `{"email":"test@test.com","name":"Test User"}` (note: `dev/login`, not
  `dev-login`). On a **fresh** DB the first response may have
  `default_team_id: null` — call it twice and use the second response. Capture
  the session cookie and `default_team_id` (the team for everything below).
- Mint an API key with the cookie: `POST /api/v1/api-keys` with
  `{"name":"github-verify","integration_codes":["cli","mcp_server"]}` →
  `full_key` is the bearer token for all later calls. Do not rely on any
  pre-existing key from the environment; stale keys fail with `AUTH_INVALID`.

## Phase 2 — Register and connect the App

Base paths: `/api/v1/{team_id}/integrations/github` for a team and
`/api/v1/organizations/{organization_id}/settings/integrations/github` for an
organization (an organization owner or admin). Both have the operations below.

1. `POST {base}/app` with `app_id` (a string), `app_slug`, `client_id`,
   `client_secret` and `private_key`. The response shows `webhook_url` and
   `webhook_secret`; the secret is shown only this once.
2. `POST {base}/app/validate` → `is_valid: true`.
3. Install the App from the settings page in a browser, for **selected
   repositories only** (GitHub preselects "All repositories"). There is no
   headless way: the callback needs the one-time `code` GitHub adds to the
   redirect, besides `installation_id` and the signed `state`. A `localhost`
   callback works, because the browser follows it. With the Vite dev server,
   React StrictMode sends the callback twice and an error appears next to the
   success; a production build sends it once.
4. `GET {base}/status` → `installed: true` and the right `account_login`.

For ground truth, mint an App JWT (RS256, `iss` = App ID, at most 10 minutes) and
an installation token (`POST /app/installations/{id}/access_tokens`).

### Webhooks

GitHub must reach the instance over HTTPS. Never expose a local stack directly:
dev login lets anyone in. Run `webhook-proxy.py` from this skill's directory, which passes on
only `POST /api/v1/webhooks/github/{token}` and answers 404 to everything else,
and open a tunnel to the proxy, with the user's approval:

```sh
python3 -I webhook-proxy.py 28790 8080      # listen port, API port
cloudflared tunnel --no-autoupdate --url http://127.0.0.1:28790
```

From the public address check that `GET /` and
`POST /api/v1/auth/dev/login` are 404. Then set the App's webhook URL to the
tunnel's origin plus the path of `webhook_url`, set its secret, and turn on
*Active*: the prefilled form leaves it off, and GitHub then sends nothing.

- The `ping` GitHub sends on saving is answered 200.
- Suspend and unsuspend the App on GitHub; `GET {base}/status` follows each within
  seconds. Uninstall it only after the last phase, because that removes the
  connection the later steps use; `installed` is then false.
- `GET /app/hook/deliveries` with the App JWT lists what GitHub sent and the
  answer; `POST /app/hook/deliveries/{id}/attempts` sends one again.

### Organization App and overrides

- Use a team created for this: the `default_team_id` from Phase 1 is a private
  workspace, which never gets the organization's App (`installed: false`).
- A team without its own App has `source: "organization"` in its status and lists
  only the repositories selected for the organization's App. Importing a
  private repository that was not selected is a 404. (GitHub lets an App read any
  public repository.)
- A team with its own App uses it (`source: "team"`) while `github` is true in
  `/api/v1/organizations/{organization_id}/settings/overrides`. To
  change it, `GET` the policy, edit `github` and `PUT` the whole object back; a
  partial body is refused. With `github: false` the team uses the organization's, and changing its own is
  403 `TEAM_OVERRIDE_NOT_ALLOWED`. With `true` it uses its own again.

### Secrets

Search the backend log and all saved responses for the client secret, private
key, webhook secret and webhook token. Only the response of `POST {base}/app` may
contain the webhook secret, and the token is `[redacted]` in the log.

## Phase 3 — Import

1. `GET .../integrations/github/repositories`; choose the target repo
   (prefer one with a multi-file skill; confirm with the user if ambiguous).
2. `POST .../integrations/github/repositories/{repo_id}/import-project`.
3. `POST .../integrations/github/import-blueprints` with
   `{"repository_id": <repo_id>}` and keep the returned
   `BlueprintImportReport`.

Report sanity: `total_failed == 0`; non-markdown files appear in
`skipped_items` with a reason; every companion file of each skill appears in
`companion_items` — with attachment storage unconfigured (default local dev)
each is `skipped` with reason "Attachment storage is not configured", which is
the documented behavior, not a failure. If storage *is* configured, companions
must import as attachments keyed by `relative_path` (subdirectory paths like
`templates/x.md` preserved).

## Phase 4 — Fidelity assertions (every successful item)

Blueprint detail is `GET /api/v1/{team_id}/blueprints/{project_id}/{slug}`
(map report `blueprint_id`s to slugs via the list endpoint,
`GET /api/v1/{team_id}/blueprints?project_id=...`). Fetch GitHub ground truth
with the installation token: raw file bytes (`Accept:
application/vnd.github.raw+json` on the contents API), branch head SHA
(`GET .../branches/{default}`), and the recursive git tree for blob SHAs.

For each imported blueprint assert:

- `path` == the repo-relative file path from the report, verbatim.
- `raw_content` is **byte-identical** to the GitHub file.
- `content_sha` == SHA-256 hex of `raw_content`.
- `source.repo` is the repository URL; `source.commit_sha` == branch head;
  `source.blob_sha` == that path's blob in the git tree; `source.imported_at`
  set. (`source` is server-set — no request field can influence it.)
- The **list** response omits `raw_content`; the detail response includes it.

## Phase 5 — Re-import semantics

1. Re-import unchanged → every item `up_to_date`; nothing rewritten.
2. Edit one imported blueprint through the API (append a marker line), then
   re-import → still `up_to_date` (upstream unchanged is up-to-date even if
   locally edited — by design), and the local edit survives.
3. Simulate an upstream change by perturbing stored provenance for two
   blueprints — one edited, one untouched:

   ```sh
   docker exec backend-postgres-1 psql -U vibexp_app -d vibexp_io -c \
     "UPDATE blueprints SET source_blob_sha = repeat('0',40) WHERE slug IN ('<edited>','<untouched>');"
   ```

   Re-import → the untouched one is `updated` (raw + provenance refreshed,
   real blob SHA restored, id/slug preserved); the edited one is a `conflict`
   ("edited in VibeXP; re-import skipped...") and keeps the local edit and the
   perturbed provenance untouched.

## Phase 6 — Path lifecycle (VibeXP-authored)

Create via `POST /api/v1/{team_id}/blueprints` (body needs `project_id`;
`content` is the **body only** — frontmatter-style metadata goes in the
`metadata` field, or it ends up duplicated in the regenerated raw):

- New `type: claude-code, subtype: skills` blueprint without `path` → derived
  default `.claude/skills/<slug>/SKILL.md`; the regenerated `raw_content`
  frontmatter has `name:` synced to the directory name and preserves nested
  metadata (maps/lists) faithfully.
- Slug change on a derived-path blueprint → path recomputes.
- Explicit `path` on create → accepted and **frozen** across slug changes.
- Invalid paths rejected 400: `../evil.md`, `/abs.md`, `a\b.md`, `./rel.md`,
  `a/../../etc/passwd`. Duplicate path in the same project → 409.
- Version restore: `POST .../versions/{n}/restore` reverts content and keeps
  `raw_content` populated.

## Phase 7 — Test suites

From `backend/`: `go test ./internal/services/ -run Materializer -count=1` and
`go test ./internal/blueprintpath/ -count=1` must pass (byte-identical
materializer round-trip and the path-mapping property tests).

## Cleanup

Offer to remove what the run created: the imported project + blueprints, the
lifecycle-test blueprints, and the `github-verify` API key — or reset the dev
DB entirely (same volume procedure as Phase 0.5) if the user prefers a clean
slate. Stop the tunnel and the proxy. Delete Apps, keys
and repositories that were made only for this run.
