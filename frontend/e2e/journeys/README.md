# Journey Tests (Phase 2)

Journey tests validate complete end-to-end user flows that span multiple features and pages. These tests ensure critical user experiences work correctly from start to finish.

## Test Structure

Journey tests are organized by user scenario:

```
e2e/journeys/
├── prompt-gallery.journey.spec.ts           # Gallery → custom prompt
├── upgrade-subscription.journey.spec.ts     # Full Stripe lifecycle (gated)
├── team-collaboration.journey.spec.ts       # Team collaboration workflow
├── resource-freshness.journey.spec.ts       # Freshness loop (gated on the docker stack)
├── ai-summary.journey.spec.ts               # AI Summary on search (gated on the docker stack)
├── admin-panel-v3.journey.spec.ts           # Organization record pages: members, teams, projects
├── admin-email-settings.journey.spec.ts     # Admin → Settings → Email against the stack's Mailpit
├── instance-settings.journey.spec.ts        # Admin → Settings → Search defaults reach a team; reset
├── admin-auth-settings.journey.spec.ts      # Admin → Settings → Authentication + first-run /setup
├── custom-statuses.journey.spec.ts          # Custom status: create, apply, search, filter, delete
├── resource-locking.journey.spec.ts         # Lock, enforcement and unlock across three users
├── site-info.journey.spec.ts                # Company branding: sign-in, app shell, VibeXP footer mark, admin Site info page
├── audit-log.journey.spec.ts                # Admin → Audit: a user's sign-in, filters, drawer, CSV export
├── sso-role-mapping.journey.spec.ts         # Provider sign-in through the stack's fake OIDC issuer: role mapping, re-check
├── organization-membership.journey.spec.ts  # Org admin: create a team, invite with a team, remove and restore
├── organization-settings.journey.spec.ts    # Org providers and statuses reach a team: switch-over, semantic search, AI summary
├── two-organizations.journey.spec.ts        # Two organizations on one instance: create, switcher, key isolation, invite-only sign-up
├── shared-teams.journey.spec.ts             # Shared teams (org brain): share via org UI, read-only browse, search & Cmd+K, 403 write, revoke
├── password-*.journey.spec.ts               # Password sign-in journeys (#1444), their own project, see below
└── README.md                                # This file
```

## Two organizations on one instance (`two-organizations.journey.spec.ts`)

The ship gate for epic #1729 (issue #1788): activating a second organization on
one instance.

1. **Instance admin creates a second organization and invites its owner:**
   drives Admin → Organizations ("Create organization"), verifies the admin
   sees only the organization list and usage counts (no instance-wide Users,
   Teams or Projects views, and no organization content in admin payloads).
2. **Owner registers, sets a provider, creates a team and invites members:**
   the invited owner registers through the emailed link, adds a model provider
   for the second organization, creates a team with a prompt, and invites both
   a new member (who registers and lands in the team) and a user who already
   belongs to the default organization.
3. **Dual-organization switching & API key isolation:** the dual-org user
   switches between organizations through the sidebar `OrganizationSwitcher`,
   never seeing the other organization's teams or prompts;
   `devLogin(..., { organizationId })` lands directly in the chosen
   organization; an API key bound to one organization succeeds there and is
   refused on the other.
4. **Sign-up without an invitation is refused:** with two organizations active
   and registration mode still `open`, an uninvited user signing in through the
   stack's fake OIDC issuer is refused (redirected with
   `error=registration_closed` and no session).

**Isolation.** Runs in `instance-journeys` (one at a time). `afterAll` deletes
the temporary second organization via `deleteTestOrganization` and restores the
instance auth snapshot so subsequent projects (`password-journeys`) see a
single-organization instance again.

**Running it alone** against a running stack:
`npx playwright test --project=instance-journeys --no-deps e2e/journeys/two-organizations.journey.spec.ts`.

## Shared teams — organization brain (`shared-teams.journey.spec.ts`)

The ship gate for epic #1703 (issue #1716): intra-organization read-only team
sharing from end to end.

1. **Share via organization team detail page:** an organization owner opens
   `/organization/teams/:teamId` (not instance admin), switches to the
   **Sharing** tab, chooses **All teams in this organization**, confirms the
   dialog, and verifies the persisted sharing state.
2. **Read-only browsing:** a member of another team (`Product`) in the same
   organization sees `Org` under **"Shared with you"** in `TeamSwitcher`, sees
   the `Read-only · Shared team` header indicator, opens a blueprint with the
   `Shared from Org` badge, and sees no create/edit/delete controls.
3. **Search & Command Palette:** from `Product`, the user finds the shared
   blueprint on `/search` with the `Org` team badge, verifies toggling
   **"Include shared teams"** hides and restores it, and opens it into the
   read-only view from both `/search` and `Cmd/Ctrl+K`.
4. **Write refusal:** direct API create/update/delete calls by the reader
   against the shared team return `403` while reads still return `200`.
5. **Immediate revocation:** the owner turns sharing off on
   `/organization/teams/:teamId`, and the reader's shared team access and
   shared search hits disappear immediately across API and UI.

**Isolation.** Runs in `instance-journeys` (one at a time). Creates a temporary
organization via the instance-admin API, signs both actors in via organization
`devLogin` (#1788), and removes the temporary organization in `afterAll` via
`deleteTestOrganization`.

**Running it alone** against a running stack:
`npx playwright test --project=instance-journeys --no-deps e2e/journeys/shared-teams.journey.spec.ts`.

## Password journeys (`password-*.journey.spec.ts`)

Seven journeys for email/password authentication (epic #1426), the first that
sign in without dev login. They need the docker stack (`make e2e`) for its
Mailpit.

| File                          | What it proves                                                                                                                                                                                                               |
| ----------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `password-bootstrap`          | `/setup` → "Use email and password" for the stack's second root admin (`root-password-e2e@…`), signed in, setup finished, the password signs in from another browser                                                         |
| `password-admin-creates-user` | New user with a team: the emailed setup link (read from Mailpit) and, with no email provider, the link shown once; both set a password and land in the team                                                                  |
| `password-invitation`         | An invited new address opens the emailed link signed out, creates a password and lands in the team with the welcome toast                                                                                                    |
| `password-forgot`             | "Forgot password?" by email: reset, signed in; the other browser is signed out; old password refused, new accepted                                                                                                           |
| `password-admin-reset`        | No email provider: "Ask your administrator"; the admin resets with "disable now", the old password stops at once, the handed-over link sets a new one                                                                        |
| `password-account-settings`   | A dev-login person sets a first password, signs in with it, changes it, cannot remove the last method                                                                                                                        |
| `password-invite-only`        | `invite_only`: an invited address registers with a password (password form, no provider choices); baseline checks, in any mode: no way to create an account on the sign-in page, an unknown address gets the generic refusal |

**How they run.** They switch instance-wide settings (password sign-in, the
registration mode, the instance email provider) that `admin-auth-settings` and
`admin-email-settings` also change, so they are their own Playwright project,
`password-journeys`, which runs after every other project with one worker.
Every journey snapshots the policy and the email provider in `beforeEach` and
puts them back in `afterEach` (`snapshotInstanceAuth` / `restoreInstanceAuth`
in `e2e/helpers/passwordAuth.ts`), pass, fail or time out, then re-reads both
and asserts the restore. The policy comes back exactly; for email, the
provider is removed if there was none, and if there was one a Mailpit provider
is put back (the stored secret is write-only, so the previous configuration
itself cannot be restored). Addresses are namespaced per run
(`e2e-pw-<journey>-<who>-<run>@vibexp.test`). Mailpit is read through the app
container (`execInApp`), because its API is not published on the host.

**Reading a red run.** In CI the password journeys run in their own lane with
`--no-deps` (#1562), so they always run and report their own result. Locally,
`make e2e` runs the whole suite on one stack, and because of the project
dependencies a test that still fails in any earlier project (chromium, smoke,
journeys, features, then instance-journeys, #1567) means the password journeys
do **not run at all**: the
report lists them as "did not run", not as failed. Re-run them with `--no-deps`
(below) to get their result.

**Running them alone.** The project depends on all the others, so a plain
`npx playwright test e2e/journeys/password-forgot.journey.spec.ts` first runs
the whole suite, and a test failing elsewhere means the password journeys show
as "did not run". To run them, or one of them, on their own against a running
stack: `npx playwright test --project=password-journeys --no-deps [file]`.

**Not covered:** a provider sign-up refused by `invite_only`
(`registration_closed`). That gate guards only a new account created by a
provider sign-in, which only `sso-role-mapping` drives, in the default
registration mode; the backend tests of #1434 and #1430 cover it.

**A second stack.** To run beside a stack already on :8080:
`E2E_APP_PORT=8481 E2E_OIDC_PORT=9481 E2E_COMPOSE_PROJECT=vibexp-e2e-one make e2e`
(`E2E_OIDC_PORT` moves the fake OIDC issuer the app publishes, see
`sso-role-mapping`).
The app listens on `E2E_APP_PORT`, and its base URL, the links it emails and the local OAuth issuer follow it.

## Audit log (`audit-log.journey.spec.ts`)

The ship gate for epic #1510. A per-run user signs in with dev login. As the
instance admin, Admin → Audit filtered by that user (through the user picker)
and by the operation lists the "Signed in" row with the right actor and outcome.
The URL carries both filters, and a reload reproduces the list. The detail
drawer shows the event. The CSV export of that filter matches the visible rows
one-for-one, with the documented header order.

The second test covers which log an event is in (#1771): a team the admin
creates is in the organization's audit log, read through its API, and not on the
Audit tab, which holds instance-level events only.

The third test changes retention. From the Audit tab's "Audit settings" button
it opens Admin → Settings → Audit log, saves retention as `(original % 52) + 1`
(always in range and never the value found), and sees "Customized" and the
change-history entry (old → new). Back on the Audit tab, the "Audit settings
updated" row filtered to the admin shows the same change in its drawer.

**Isolation.** Every spec in the run writes audit events in parallel, so this
one never reads "the newest row". It filters by its own per-run actor
(`e2e-audit-<run>@vibexp.test`), whose events no other spec can create.

**Waiting.** Events are recorded asynchronously (a worker pool persists them
after the request returns), so every "the row is there" assertion reloads the
list and polls (`toPass`) until it holds.

**Restore.** The audit settings are one instance-wide record. The test reads
them first and, in a `finally`, writes the stored values back (or resets to
defaults when none were stored), then reads them again to verify. No other spec
writes that record, and `describe.serial` keeps this file's tests on one
worker, so a normal run never races on it. `--repeat-each` does run copies in
parallel, so repeat this file with `--workers=1`.

**Not covered:** authorization denials and MCP-channel events (the backend
tests of #1513 and #1515 cover them; the stack has no MCP client), sign-in
methods other than dev login, the retention purge, and `capture_ip_ua`, which
this journey never touches because it changes what every parallel spec's
events store.

## Site info branding (`site-info.journey.spec.ts`)

The ship gate for epic #1352. As the instance admin it stores company branding
(name, contact address, links, logo), then checks it where people meet it: the
sign-in page in a signed-out browser (logo, "Sign in to …", the legal line,
copyright, support link, "Powered by VibeXP"), and the app shell in the admin's
own session (sidebar brand, the user menu's Support / Terms / Privacy links,
the tab title). It then clears the terms and privacy URLs and sees the legal
line leave the sign-in page.

Three of its assertions are the reason this is an e2e at all:

- **The whole chain.** The values travel database → `/config.js`
  (`window.__VIBEXP_SITE_INFO__`) → `SiteInfoProvider` → page. `useSiteInfo`
  answers "nothing configured" outside a provider on purpose, so the unit suite
  stays green if the provider is ever unmounted from `App.tsx`; this journey is
  what turns red.
- **The logo really loads.** A logo that fails to load falls back to the VibeXP
  mark, so the journey checks `naturalWidth`, not just that an `<img>` exists.
- **The footer mark's tooltip is anchored on the mark.** jsdom cannot see where
  a bubble lands (#891). The expected position comes from the mark's own box,
  never from a constant. Wrapping the mark's `<a>` in a `display: contents`
  span turns this test red.

The legal-line check has a positive beside it: the heading still names the
company on the same page, so the missing line is about the two URLs and not
about a page that failed to brand.

**The admin page (#1389).** The last three steps drive Admin → Settings → Site
info itself: the stored values are in its form and the logo has really loaded
in its preview; renaming the company and saving rebrands the tab title and the
sidebar in place (a marker left on `window` proves there was no reload); and
"Clear site info" leaves the page "Not configured". With nothing configured the
preview shows the VibeXP mark on a fixed light and a fixed dark swatch. The
mark paints itself from theme variables, so the step puts the app in each
theme in turn and checks, from computed colours, that on both swatches the
mark's tile differs from the swatch behind it and the glyph differs from the
tile. jsdom applies no CSS and cannot see that.

**The singleton.** Site info is one row shared by every spec in the run. The
first steps set it through the admin API, which keeps what they assert
independent of the admin page; the last steps go through the page, and live in
this spec rather than a sibling because a second spec writing the one row in
parallel would race it. The journey records what it found and restores exactly
that in `afterAll` (the stored values, or a reset when nothing was stored). The
company name is derived per attempt, so a retry cannot match a previous
attempt's state. No other spec asserts on the brand text.

The logo is the instance's own bundled `/logo_rounded.png`, addressed
absolutely from the base URL, so the journey depends on no external host.

## Resource locking (`resource-locking.journey.spec.ts`)

The ship gate for epic #1285, with three users in three browser contexts: the
team **owner**, member **A** who places the lock, and member **B** who created
the artifact. A locks the artifact from its detail page with a comment; B is
offered neither Unlock nor Delete and is refused both by the server, then edits
the content while status, type, project, labels and metadata are disabled; the
list marks the row and "Locked only" finds it; deleting the containing project
answers 423 `HAS_LOCKED_RESOURCES`; the owner unlocks, the Lock history lists
both events, and Delete works again. A prompt and a blueprint get a shorter
pass: lock, refused delete, unlock by the locker, delete.

Two of its assertions are the reason this is an e2e at all:

- **One lock, three sets of rights.** Each sub-issue is tested with a mock at
  its boundary; none can show a lock placed in one session being respected in a
  second and released from a third. The owner is the journey's "admin": A is
  the locker and B has to be a plain member, so the owner is the one actor who
  can prove `resource.unlock.any` — the permission both members are asserted
  not to hold.
- **The comment tooltip is anchored on its trigger.** jsdom has no layout
  engine, so a "Locked by" trigger that lost its box (#891: a `display:
contents` wrapper, bubble at the viewport origin) is invisible to the unit
  suite. The expected position is derived from the trigger's own box, never
  from a constant. Wrapping the trigger in a `display: contents` span turns
  this test red (the gap went from under 12px to over 1500px when tried).

Every "is not offered" has a positive beside it that fails if the page or the
rule were simply missing. B created both artifacts and is offered Lock and
Delete on the unlocked control, so their absence on the locked one — and the
423 `RESOURCE_WRITE_LOCKED` on B's own `DELETE` — can only be about the lock;
B's unlock attempt is a 403. The control row is what the list filter has to
drop. And the project delete that was refused is repeated as the last step,
when nothing in the project is locked any more, and goes through.

State is confirmed twice where it matters: what the page shows, and what the
API stores (`lock` on the resource, `GET …/lock/history`).

**What it cannot cover.** The SPA has no page message for
`HAS_LOCKED_RESOURCES`, and a locked resource has no Delete button, so the
refused project delete and the refused prompt/blueprint deletes are asserted on
the API response. The frozen-field matrix per type, a lock that arrives after
the edit page loaded, the project-migration and type/status-delete guards and
the MCP lock tool are covered by the unit and integration tests of #1289–#1296.
Memories cannot be locked.

## Custom statuses (`custom-statuses.journey.spec.ts`)

The ship gate for epic #1263: an owner creates a custom artifact status on
Settings › Statuses, sets it on an artifact through the edit form, finds that
artifact through global search and the list's status filter, then deletes the
status and sees the artifact back on the system default. A plain member reads
the same Statuses page with no create, rename or delete control, and a direct
`POST /api/v1/{team_id}/statuses` from that session answers 403.

Two of its assertions are the reason this is an e2e at all:

- **An artifact in a custom status stays visible.** Search and the lists hide
  resources by a denylist of non-live statuses. If that regressed into an
  allowlist of the system values, every unit suite would still pass and the
  artifact would vanish here — from the search results and from the filtered
  list, whose URL (`?status=<slug>`) must also survive a reload, when the page
  has to wait for the status catalog before it can tell the slug from junk.
- **Deleting a status reassigns its items, and the UI says so.** The confirm
  dialog names the one artifact and its destination before the request is sent,
  the response reports `reassigned_count: 1` / `reassigned_to: active`, and the
  detail badge, the form select and the list filter all agree afterwards.

The badges are asserted on the status's **display name** while the API is
asserted to store its **slug** — the pair is what shows the catalog, rather than
the raw value, is what the pages render.

The team is new, so it holds exactly two artifacts: the one that moves through
the custom status and a control that stays `active`. The control is what lets
the filter assertion fail — a filter that narrowed nothing would still show it.
The stack configures no embedding provider, so search takes the keyword path,
which reads the same live-status rule and has no indexing latency.

It uses artifacts only. The other three resource types share the same catalog
code and are covered by the unit and integration tests of #1265–#1270.

## Authentication settings and first-run setup (`admin-auth-settings.journey.spec.ts`)

The ship gate for issue #1239 (epic #1230): the sign-in providers, the access
allowlist and the setup page, driven from the browser against the real admin
API. Three tests, run serially as the root admin (`ADMIN_EMAIL`):

- **Providers, with no restart.** Add a provider in the dialog, see it on the
  **public** `GET /api/v1/auth/providers` list and on the sign-in page of a
  visitor with no session, edit it (read-only redirect URI, client secret left
  blank and kept), add a second one whose issuer nothing listens on (stored,
  `Unhealthy`, **not** offered), test that one from its row, reorder (and
  reload), delete, then disable the last enabled provider through the
  lockout-risk confirmation. The change history shows it, by this admin.
- **An allowlist tightening signs a second user out.** A second browser context
  is dev-logged in under a domain made up for the attempt; the admin saves an
  allowlist that leaves it out, confirms the dialog naming that user, and the
  second session's `/api/v1/auth/me` stops answering 200 while the root admin's
  keeps working. Then "Reset to open access".
- **First-run setup.** Setup is re-armed the way an operator would
  (`vibexp admin auth setup rearm` in the app container, through
  `e2e/helpers/e2eApp.ts`), and a context with **no session at all** sees the
  sign-in page's setup hint, a wrong token's terminal state, then the setup
  shell for the real token: token gone from the address bar, providers and
  allowlist only, the admins API a 404 and `/auth/me` a 401 on that session. A
  provider configured there brings up the "Sign in with … as a root admin to
  finish setup" prompt.

**What it cannot cover.** Its providers point at no real issuer, so nobody signs
in _through_ them: the journey stops at the prompt, and the root-admin provider
login that ends setup is covered by the backend's tests (#1236). Signing in
through a provider is `sso-role-mapping`'s job, against the stack's fake issuer. Dev
login sessions carry no provider either, so the `own_provider` lockout reason
cannot be produced here; Vitest covers its copy. The stored GitHub provider is
never "tested" from the UI, because that check would send its made-up
credentials to github.com.

**It changes instance-wide settings beside other specs**, so it is written to be
unnoticeable:

- every provider it creates carries the `e2e-auth-` slug prefix and is deleted
  before and after each test, including one left by a failed attempt;
- the allowlist it saves admits **every email domain the suite signs in with**
  (`SUITE_DOMAINS` in the spec) and shuts out only the made-up one. **A spec
  that dev-logs in under a new domain must add it there**, or its users are
  signed out while this journey's allowlist is stored;
- the allowlist found at the start is restored afterwards.

The setup test **requires the docker e2e stack** (the setup URL exists nowhere
else) and skips with a reason without it. A stack started under another compose
project name is found through `E2E_COMPOSE_PROJECT`.

## SSO role mapping and access re-check (`sso-role-mapping.journey.spec.ts`)

The ship gate for issue #1650 (epic #1640), and the only journey that signs in
**through an identity provider**. The e2e stack runs a scriptable OpenID
Connect issuer, `backend/cmd/oidc-test-issuer` (the `fakeoidc` issuer of the
Go tests, behind a small `/_control/*` API), and the journey drives it through
`e2e/helpers/fakeIssuer.ts`: who signs in next, their `groups` claim, and
whether it refuses the sign-in or the next refresh. Six tests, run serially,
each against a provider of its own with the role mapping
`roles_claim=groups`, `admin_values=[vibexp-admins]`:

| Test                    | What it proves                                                                                                                                                                             |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| mapping from the dialog | The mapping set in the provider dialog (#1645) makes a user whose `groups` holds the value an instance admin: `/admin` opens, and Settings → Authentication lists them as provider-sourced |
| no admin value          | A user without it signs in but `/admin` sends them home, the user menu has no Admin Portal and the admin API answers 404                                                                   |
| demotion on re-check    | The issuer drops the value; the next re-check (#1647) re-applies the mapping (#1648): the same session, with no new sign-in, loses the admin area                                          |
| refused refresh         | The issuer answers the refresh with `invalid_grant`; the next re-check signs the user out, and the app sends them to the sign-in page                                                      |
| denied sign-in          | The issuer answers the authorization with `access_denied`; the callback shows the "No access" page (#1642), no session and no account                                                      |
| root admin              | `ADMIN_EMAIL` (`INSTANCE_ADMIN_EMAILS`) signs in through the provider with no roles claim at all and keeps `/admin`, across a re-check too                                                 |

**How the stack makes it work.**

- The issuer shares the app container's network namespace and the app
  publishes its port (`E2E_OIDC_PORT`, default 9003), so
  `http://localhost:9003` is the issuer URL for the browser and for the app
  alike, and every ID token's `iss` matches. The app accepts an `http://`
  localhost issuer because the stack runs in local-development mode.
- The fake issuer answers `/authorize` with its code (or error) as JSON instead
  of redirecting to the caller's `redirect_uri`, which would be an open
  redirect. `signInWithProvider` turns that answer into the 302 to the app's
  callback (a Playwright route), after checking the callback is the app's own.
- `AUTH_SESSION_RECHECK_INTERVAL` is `10s` on the stack, so a re-check is waited
  for by polling `/api/v1/auth/me` (`toPass`, up to 30s), never by sleeping.
  The issuer's `/_control/stats` counts refreshes, which is how the demotion
  and root-admin tests show a re-check really happened. Dev-login sessions
  carry no refresh token, so the short interval changes nothing for other specs.

**It changes instance-wide settings**, so it is an instance journey (one at a
time, after the parallel projects). Each test deletes every provider under its
`e2e-sso-` slug prefix and resets the issuer before and after it runs, pass or
fail, then re-reads the providers and asserts none is left. Addresses are
namespaced per attempt (`e2e-sso-<who>-<run>@vibexp.test`); the root-admin test
links a provider identity to `ADMIN_EMAIL`, which every other spec keeps
dev-logging in as.

**Running it alone** against a running stack:
`npx playwright test --project=instance-journeys --no-deps e2e/journeys/sso-role-mapping.journey.spec.ts`.
It takes about a minute, most of it the two re-check waits.

**Not covered:** PKCE, the nonce, refresh-token rotation and reuse detection on
their own (the `fakeoidc` Go tests of #1641 and #1647), revocation at sign-out
(#1649), Google and GitHub providers, and a provider sign-up refused by
`invite_only`.

## Organization membership (`organization-membership.journey.spec.ts`)

The ship gate for issue #1752 (epic #1726): how people enter, staff and leave
the instance, driven through the web app's Organization area (#1749, #1750,
#1751) and the team page (#1816), with every step confirmed through the API.
Four people, all per-run accounts: an organization **admin** (dev login, then
`becomeOrganizationAdmin`, so the `admin` role is shown to be enough), a team
**owner** and a plain **member** (dev login, plain organization members), and
an **invitee** with no account yet. Six tests, run serially, sharing the
sessions:

| Test                      | What it proves                                                                                                                                                                                           |
| ------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| create a team for someone | Organization → Teams creates team X with the owner picked in the directory; the list and `GET /organizations/{id}/teams` show them as owner                                                              |
| invite with a team        | Organization → Members invites the invitee as `member` with X assigned; the emailed link's preview names the organization, the role and X; registering with a password lands on X with the welcome toast |
| staff from the directory  | X's owner adds the member through the "Add members" picker, which has no email field; the roster and the member's `GET /teams` show them in X                                                            |
| a member creates no team  | `/teams` offers the member no "Create team" (the admin sees it), and `POST /api/v1/teams` from the member answers 403                                                                                    |
| remove                    | The confirmation names X as a team that changes owner and the 30-day hold; the owner moves to Removed with a purge date, X passes to the admin, and the owner's open session shows the holding page      |
| restore                   | The owner is active again and reaches the workspace, but is **not** back in X and X keeps the admin as owner, as `restoreOrganizationMember` documents                                                   |

Every "is not offered" check has a positive check beside it (the admin's
"Create team", the picker's search field, the holding page's heading), so a
broken page cannot pass it.

**It changes instance-wide settings**, so it is an instance journey (one at a
time, after the parallel projects): registering through the link takes
password sign-in with open registration and the stack's Mailpit as the
instance email provider. Each test snapshots both first and puts them back
after it, pass or fail (`snapshotInstanceAuth` / `restoreInstanceAuth`), then
reads them back. Names and addresses carry the run and the retry
(`orgjourney<run>r<retry>`), so a retry starts from new accounts and a new
team; removing and restoring only ever touches those accounts.

**Running it alone** against a running stack:
`npx playwright test --project=instance-journeys --no-deps e2e/journeys/organization-membership.journey.spec.ts`.
It takes about 20 seconds.

**Not covered:** role changes through the UI, ownership and workspace transfer
(#1747), the 30-day purge (#1748), resending and revoking invitations (#1750),
and the manager view of a team the admin is not in (#1751); their own tests
cover them.

**Inviting in other specs.** Specs that need someone in a team invite them
through `inviteToTeam` (`e2e/helpers/organization.ts`): an organization
invitation with the team assigned. The accept paths after it are
unchanged.

## Organization settings (`organization-settings.journey.spec.ts`)

The ship gate for epic #1727: what an organization sets reaches its teams. An
organization **admin** and the **owner** of a team, who is a plain organization
member. The team has two documents and no provider.

| Test                 | What it proves                                                                                                                                                                        |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| without providers    | Searching "car" finds the document, "automobile" finds nothing (keyword search), and the owner sees the hint to configure a model provider                                            |
| add the providers    | The admin adds a model and an embedding provider on the organization's pages; the first model provider becomes the default                                                            |
| switch-over          | The team is "Not switched" and keeps keyword search until the admin switches it; the page follows the switch to "Switched", 2 of 2                                                    |
| semantic, AI summary | "automobile" now finds the car document first, and the organization's model summarises it; the team has no provider of its own                                                        |
| overrides off        | The organization's AI summary style reaches the team; its card reads "From organization", its fields are read-only (`aria-disabled`), and no save or add-provider buttons are offered |
| one-way & locked     | Switching overrides off is one-way (409 on re-enable) and team-level setting writes are refused (403)                                                                                 |
| organization status  | A status created for the organization is selectable on the team's artifact, and its badge shows the name                                                                              |

**Telling semantic from keyword search.** The stack's `llm-test-provider`
answers `/v1/embeddings` with vectors computed from the words, and embeds
"automobile" as "car". Keyword search knows no synonyms, so that match can only
come from embeddings.

**Isolation.** All specs share the default organization, and its settings reach
every team at once, so this is an instance journey (one at a time, after the
parallel projects). It switches only its own team. `afterAll` removes the
providers and the status and restores the AI summary settings and the override
policy, pass or fail, reads everything again, and checks that the team is back on keyword search. After a
killed run, the next one first removes what is left, recognised by the name
prefix "Org journey". It then also resets the organization's AI summary
settings and lets teams override them, whatever they were before the killed run. Providers it did not create make it stop before it changes
anything, because their keys cannot be read back.

**Running it alone** against a running stack:
`npx playwright test --project=instance-journeys --no-deps e2e/journeys/organization-settings.journey.spec.ts`.

**Not covered:** the read-only pages of the other groups (search ranking, email, freshness,
GitHub App) and "Switch all"; their own tests cover them.

## Team settings to organization settings (`team-to-organization-settings.journey.spec.ts`)

The ship gate for epic #1993: migrating a team's legacy settings onto the
organization. Seeds a shared team directly in Postgres with a model provider,
search settings, a freshness rule, and a custom status in an isolated temporary
organization.

| Test                 | What it proves                                                                                                                                    |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| legacy & read-only   | Team settings pages mark legacy values read-only with no write actions, while search, AI summary, and custom status selection still work          |
| team admin refused   | A team admin without an organization role gets 403 on team-usage, copy, promote, and switch APIs and sees no migration notice                     |
| copy & promote       | An organization admin sees the overview notice, copies the model provider and search settings, copies the freshness rule, and promotes the status |
| switch & notice gone | Switching each group moves both the source team and a second shared team to the organization's values, and the overview notice disappears         |
| private workspace    | A private workspace inherits the organization's model provider, search settings, freshness rule, and status, and never gets GitHub access         |

## Organization record pages (`admin-panel-v3.journey.spec.ts`)

The ship gate for epic #1131, moved with its pages from the admin area to the
organization (#1777). It seeds three users, two shared teams and three projects
through the public API (never SQL), gives one team real configuration (a model
provider and an email provider holding a known secret, search / AI summary /
freshness settings, a custom artifact type), then drives the pages as
`ADMIN_EMAIL`, who administers both the organization and the instance:

- **members / teams / projects lists**: search, and on projects a count sort and
  the team filter, asserted in the URL **and** in the rows, surviving a reload
  and `goBack`;
- **detail pages**: the member tabs with the instance administrator's Account
  tab, every team configuration tab (secrets shown as `Configured ✓` only), and
  the project Overview charts plus its Configuration tab;
- **redirects** from the old `/admin/users|teams|projects` addresses, and a
  sidebar without them;
- **presets** on the instance audit log: save, clear, apply (the URL is
  restored), delete through the manage dialog.

The last test makes two claims about the whole session, recording every
`/api/v1/` body (the browsers' and the spec's own `page.request` calls, through
`e2e/helpers/apiRecorder.ts`) plus the HTML of every page it asserted on:

- **Redaction**: the seeded secret is in no body and on no page, and no
  organization or admin payload carries a secret-bearing key (`api_key`, `secret`, `webhook_url`,
  `webhook_secret`, `last_error`). Paired with a check that it saw a
  `has_api_key` admin payload, so a run that recorded nothing cannot pass.
- **Counts only, never titles**: no seeded resource title is in any
  `/api/v1/organizations/` or `/api/v1/admin/` body or on any visited page.

Other specs share the database, so no assertion reads a global total: each list
is narrowed to the attempt's rows by searching for a per-attempt tag first.
Presets this spec saved on an earlier failed attempt are pruned in `beforeAll`,
so the per-admin cap of 20 is never reached. The non-admin half (redirects from
the v3 pages, 404 from the preset, export and team-config APIs) lives in
`e2e/features/admin/admin-negative.spec.ts`.

## AI Summary (`ai-summary.journey.spec.ts`)

The ship gate for epic #1068: search → the collapsed AI Summary section →
expand → the cited summary and its Sources footer, the header search dialog's
compact summary, a settings change reaching the next summary, the classified
unauthorized error with a working Retry, and the provider-less member/owner
split.

**No real LLM is ever contacted.** `docker-compose.e2e.yml` runs
`backend/cmd/llm-test-provider`, a deterministic OpenAI-compatible stub, and the
spec registers it as the team's model provider — so a summary really travels
backend → provider and back, exercising the LLM service and its error
classification rather than a route mock. The stub:

- cites the first document it is sent and echoes the style and document count
  it received (`Style: detailed · Documents: 3`) — that is how the settings
  assertion reads its effect from the page;
- answers the key **`e2e-bad-key`** with 401, so the unauthorized path is driven
  by editing the provider's key, never by toggling shared stub state that a
  retried or parallel test could race;
- delays each completion by one second, so the loading skeleton is observable.

**The request count is asserted in the browser.** "One summary per search" is a
client contract — the summary is cached per search identity, and the page is
deliberately not part of it — so every `POST …/search/summary` the browser issues
is counted, and collapse → re-expand → results page 2 must leave it at exactly
one. That cache lives for one page load, so a step that needs a fresh summary for
the same query reloads the page.

Like the freshness journey it **requires the docker e2e stack**; pointed at a
bare `npm run dev` it skips with a reason unless `E2E_LLM_PROVIDER_URL` names a
stub the backend can reach.

## Resource freshness (`resource-freshness.journey.spec.ts`)

The ship gate for epic #726: a rule created in the UI → the scheduler's
evaluation run marking an aged artifact stale → the badge, the "stale only"
filter, the analytics and audit tabs → opening the artifact clearing the flag.

It needs two things the other journeys do not, both about **controlling time
rather than waiting for it**:

- **`SCHEDULER_TICK_INTERVAL: 5s`** in `docker-compose.e2e.yml`. Writing a
  freshness rule leaves the team's `schedules` row due immediately, so the tick
  is the entire delay before the evaluation runs; at the 1-minute default the
  spec would idle for a minute per run. It only changes how often due schedules
  are polled — each schedule keeps its own interval.
- **Direct SQL** (`e2e/helpers/e2eDatabase.ts`) to age the seeded artifact.
  `threshold_days` has a one-day floor and staleness compares
  `GREATEST(updated_at, <last_accessed_*>)` against it, so a resource the spec
  just created can never be a candidate — there is no API that makes a row old.
  The helper reaches the compose stack's Postgres container by its compose
  labels.

Because of the second point the journey **requires the docker e2e stack**
(`make e2e`, or `ci-e2e.yml`); pointed at a bare `npm run dev` it skips with a
reason. Ordering inside it is load-bearing: the artifact is aged _before_ the
rule exists, because the run that the rule's creation triggers is the only
evaluation the journey gets.

> **2026-06 consolidation (issue #762).** After the shadcn v2 redesign, the
> journeys that merely re-tested a single feature (`api-key-workflow`,
> `prompt-workflow`, `artifact-management`) were removed because they duplicate
> the `e2e/features/**` specs. `onboarding.journey`/`onboarding.spec` were
> removed because the mandatory onboarding wizard was deleted with v1 (#1129).
>
> Notes on the survivors:
>
> - `upgrade-subscription.journey` is a **real** Stripe checkout lifecycle and is
>   skipped unless `STRIPE_E2E=true` (needs live Stripe test keys + `stripe
listen`; see the `/test-stripe-payment-flow` skill).
> - `team-collaboration.journey` has one `test.fixme` (team-scoped resource
>   creation) tracking a real bug: newly created teams have no default project,
>   so prompts created in a fresh team are mis-scoped.

The sections below describe the original Phase-2 journey plan; some journeys
referenced here have since been consolidated as noted above.

## Journey 1: New User Onboarding (`onboarding.journey.spec.ts`)

**Purpose**: Validates the critical first-time user experience from landing on the homepage through completing onboarding steps.

**User Flow**:

1. Visit homepage (unauthenticated)
2. See sign-in options
3. Complete dev login
4. Land on dashboard with onboarding checklist (0/6)
5. Verify "Private Workspace" team is auto-created
6. Complete onboarding steps:
   - Connect AI Tools
   - Create First Prompt
   - Save First Artifact
   - Add to Memory
   - Connect MCP Server
   - Generate API Keys
7. Verify progress tracking

**Test Coverage**: 13 test cases

**Key Validations**:

- Unauthenticated homepage displays correctly
- Login flow completes successfully
- Dashboard loads with onboarding checklist
- Private Workspace team is auto-created
- Each onboarding step navigates to correct page
- Progress persists across page reloads

## Journey 2: Prompt Creation & Usage Workflow (`prompt-workflow.journey.spec.ts`)

**Purpose**: Tests the complete prompt lifecycle including advanced features like placeholders and @mentions.

**User Flow**:

1. Navigate to Prompts → My Prompts
2. Create a new prompt with:
   - Name, description, tags
   - Content with `{{placeholder}}` variables
3. Save and view the prompt
4. Test placeholder rendering:
   - Switch to "Rendered" view
   - Fill in placeholder values
   - Copy the prompt body (the Copy action copies the SOURCE, not the
     placeholder-rendered output, since #901)
5. Create another prompt that includes the first via @mention
6. Edit the original prompt
7. View both prompts in the list
8. Filter/search prompts
9. Delete a prompt

**Test Coverage**: 18 test cases

**Key Validations**:

- Empty state display for new users
- Prompt creation with basic content
- Auto-generation of slug from name
- Placeholder variable detection (`{{var}}`)
- Raw vs Rendered view switching
- Placeholder filling and rendering
- @mention functionality for prompt inclusion
- Combining @mentions and placeholders
- Prompt editing preserving content
- List view displaying multiple prompts
- Filtering by status (active/draft)
- Searching by name and content
- Deletion with confirmation

## Journey 3: API Key Workflow (`api-key-workflow.journey.spec.ts`)

**Purpose**: Validates the security-critical API key management workflow.

**User Flow**:

1. Navigate to Settings → API Keys
2. Create new API key with name
3. View full key (shown only once)
4. Copy key to clipboard
5. Close modal
6. View key in list (masked format)
7. Delete API key
8. Confirm deletion

**Test Coverage**: 19 test cases

**Key Validations**:

- Navigation from dashboard and settings menu
- Empty state for users with no keys
- Create modal opens with name input
- Validation of required name field
- API key creation with unique value
- Full key displayed immediately after creation
- Security warning about one-time display
- Copy to clipboard functionality
- Clipboard contains correct key value
- Modal closes after key is saved
- Key displayed in list with masked format
- Key metadata visible (name, created date)
- Full key NOT revealed after modal closed
- Delete confirmation dialog
- Canceling deletion keeps key
- Confirming deletion removes key
- Multiple keys in list handled correctly

## Journey 4: Prompt Gallery to Custom Prompt (`prompt-gallery.journey.spec.ts`)

**Purpose**: Tests the discovery-to-customization workflow where users browse the public prompt gallery, find useful templates, and adapt them for their own needs.

**User Flow**:

1. Navigate to Prompt Gallery from main navigation
2. Browse available categories (Writing, Coding, Business, etc.)
3. Navigate to category detail page
4. View prompt details from gallery
5. Clone/Use a gallery prompt
6. Customize the cloned prompt
7. Save as custom prompt
8. Verify prompt appears in My Prompts

**Test Coverage**: 14 test cases

**Key Validations**:

- Gallery navigation from main nav
- Empty state display if no prompts exist
- Category grid display
- Category detail page navigation
- Prompt detail viewing
- Content preview display
- "Use This Prompt" / "Clone" button availability
- Prompt cloning to personal workspace
- Editing cloned prompt
- Customizing cloned content
- Verification in My Prompts list
- Using customized prompt

## Journey 5: Subscription Upgrade (`subscription-upgrade.journey.spec.ts`)

**Purpose**: Validates the complete subscription upgrade flow from viewing plans through Stripe checkout completion and quota verification. This tests the critical payment integration.

**User Flow**:

1. Navigate to Subscription page from user menu
2. View Individual Plans vs Team Plans tabs
3. See current plan status
4. Create a team (required for team subscriptions)
5. Switch to team context
6. View all three team tiers (Starter, Professional, Enterprise)
7. Select Professional plan with seat count (e.g., 2 seats)
8. Initiate Stripe checkout
9. Complete test payment (test card: 4242 4242 4242 4242)
10. Verify subscription status upgraded
11. Verify quota limits calculated correctly
12. Access billing portal

**Test Coverage**: 12 test cases (3 skipped - require Stripe test mode)

**Key Validations**:

- Subscription page navigation
- Individual vs Team Plans tabs display
- Current plan status display
- All three team tiers visible
- Seat count selector functionality
- Pricing per seat display
- Error when subscribing without team
- Team creation for subscription
- Team context switching
- Stripe checkout initiation
- Subscription status after payment ⏭️ (skipped - manual test)
- Quota limits verification ⏭️ (skipped - manual test)
- Billing portal access ⏭️ (skipped - manual test)

**Manual Testing Required**: Tests marked with ⏭️ require Stripe test mode setup and are skipped in CI.

## Journey 6: Artifact Management Workflow (`artifact-management.journey.spec.ts`)

**Purpose**: Tests the complete artifact lifecycle from creation through editing, viewing, and deletion. Validates structured content management features.

**User Flow**:

1. Navigate to Artifacts from main navigation
2. View empty state or existing artifacts
3. Create new artifact with:
   - Title
   - Description
   - Type (general, work_reports, static_contexts)
   - Content
4. View artifact details
5. Edit artifact content
6. Search/filter artifacts by title, type, status
7. Delete artifact with confirmation

**Test Coverage**: 16 test cases

**Key Validations**:

- Artifacts navigation from main nav
- Empty state display for new users
- Create artifact button visibility
- Artifact creation form
- Title, description, content fields
- Type selector functionality
- Auto-generated slug from title
- Required field validation
- Artifact list display
- Artifact detail viewing
- Metadata display (created date, type, status)
- Edit page navigation
- Content updating
- Metadata preservation after edit
- Search by title
- Filter by type and status
- Deletion with confirmation

## Journey 7: Team Collaboration Workflow (`team-collaboration.journey.spec.ts`)

**Purpose**: Tests the complete team collaboration experience from team creation through member management, resource sharing, and team context switching. Validates multi-tenant features.

**User Flow**:

1. Navigate to Teams from Settings
2. View default Personal Workspace
3. Create new team with name and description
4. View team details
5. Add organization members to the team
6. Switch between teams using team switcher
7. Create resources in team context (prompts, artifacts)
8. Verify team resources are isolated
9. Manage team members and roles
10. Leave or delete team

**Test Coverage**: 20 test cases

**Key Validations**:

- Teams navigation from settings
- Default Personal Workspace display
- Create Team button visibility
- Team creation with name and description
- Auto-generated team slug
- Required name validation
- Team details viewing
- Team member count display
- Team owner badge display
- Add Members button
- Add members dialog (directory search, no email field)
- Team switcher in header
- Current team display in switcher
- Team context switching
- Team context persistence across navigation
- Resource creation in team context
- Resource isolation between teams
- Team members list display
- Member roles display (Owner, Admin, Member)
- Delete Team option for owner
- Deletion confirmation dialog

## Running Journey Tests

### Run All Journey Tests

```bash
npm run test:e2e -- journeys/
```

### Run Specific Journey

```bash
# Onboarding journey
npm run test:e2e -- journeys/onboarding.journey.spec.ts

# Prompt workflow journey
npm run test:e2e -- journeys/prompt-workflow.journey.spec.ts

# API key workflow journey
npm run test:e2e -- journeys/api-key-workflow.journey.spec.ts

# Prompt gallery journey (Journey 4)
npm run test:e2e -- journeys/prompt-gallery.journey.spec.ts

# Subscription upgrade journey (Journey 5)
npm run test:e2e -- journeys/subscription-upgrade.journey.spec.ts

# Artifact management journey (Journey 6)
npm run test:e2e -- journeys/artifact-management.journey.spec.ts

# Team collaboration journey (Journey 7)
npm run test:e2e -- journeys/team-collaboration.journey.spec.ts
```

### Run with UI Mode (for debugging)

```bash
npm run test:e2e -- journeys/ --ui
```

### Run Specific Test Case

```bash
npm run test:e2e -- journeys/onboarding.journey.spec.ts:22
```

## Test Patterns Used

### Fixtures

All journey tests use fixtures from `e2e/fixtures/`:

- `authenticatedPage`: Pre-authenticated user page
- `freshUserPage`: New user with clean state (for onboarding tests)
- `generateUniqueEmail()`: Generates unique test emails
- `generatePromptData()`: Generates test prompt data

### Example Usage

```typescript
import { test, expect } from '../fixtures/auth'
import { generatePromptData } from '../fixtures/test-data'

test('should create prompt', async ({ authenticatedPage }) => {
  const promptData = generatePromptData({
    name: 'My Test Prompt',
    content: 'You are a helpful assistant. {{task}}',
  })

  // Test implementation...
})
```

### Best Practices

1. **Use Descriptive Test Names**: Test names should read like user stories
2. **Test Complete Flows**: Don't just test isolated actions
3. **Verify State Changes**: Check that actions have expected effects
4. **Use Real Navigation**: Don't jump directly to URLs unnecessarily
5. **Handle Async Operations**: Wait for API responses and UI updates
6. **Clean Test Data**: Each test should be independent
7. **Take Screenshots on Failure**: Automatic via Playwright config

## Implementation Notes

### Known Issues

Some tests may be flaky or fail if:

1. **Onboarding Progress Tracking**: The backend onboarding tracking feature may not be fully implemented yet. Tests checking for progress updates (e.g., "1/6", "2/6") may fail.

2. **Dynamic UI Elements**: Some UI elements (buttons, modals) may have varying selectors. Tests use flexible locators (`:has-text()`, multiple selector options) to handle this.

3. **Timing Issues**: Tests wait on the condition they need (web-first assertions, `waitForResponse`, `expect.poll`) instead of fixed `waitForTimeout()` sleeps (#1566), but a slow async operation may need a longer explicit timeout.

### Future Improvements

- [ ] Add visual regression testing for journey flows
- [ ] Add performance metrics collection
- [ ] Test error recovery paths
- [ ] Add accessibility validation in journeys
- [ ] Test offline/network failure scenarios

## Success Metrics

Target metrics for Phase 3:

- ✅ 7 journey test files created (3 existing + 4 new from issue #772)
- ✅ 110+ total test cases implemented
  - Journey 1 (Onboarding): 13 tests
  - Journey 2 (Prompt Workflow): 18 tests
  - Journey 3 (API Key Workflow): 19 tests
  - Journey 4 (Prompt Gallery): 14 tests
  - Journey 5 (Subscription Upgrade): 12 tests
  - Journey 6 (Artifact Management): 16 tests
  - Journey 7 (Team Collaboration): 19 tests
- ⏳ Tests complete in < 5 minutes (parallel execution)
- ⏳ All journey tests pass consistently (requires backend and Stripe test mode setup)
- ✅ Tests use enhanced fixtures from Phase 1
- ⏳ No flaky tests (3 consecutive passes needed)
- ✅ Comprehensive coverage of core user journeys

## Related Documentation

- [E2E Testing README](../README.md) - Main E2E testing documentation
- [Phase 1: Fixtures & Infrastructure](../fixtures/README.md)
- [Frontend Developer Guide](https://docs.vibexp.io/developer-guide/frontend/overview/) - Published contributor documentation

## Support

For issues or questions:

1. Check test output and screenshots in `test-results/`
2. Run tests with `--debug` flag for step-by-step execution
3. Use `--ui` mode to visually debug test failures
4. Review [Playwright documentation](https://playwright.dev/)
