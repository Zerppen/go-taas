# End-User Console Workspace — Landing Page, Command Palette, Pending Work and Grouped Navigation

| Attribute | Content |
| --- | --- |
| Feature point | End-user console usability: a task-oriented workspace as the user-realm landing page, a command palette, pending join-request counts in the workspace and navigation, a first-run setup panel, and task-grouped account navigation |
| Document scope | End-user console landing page and `/` redirect, workspace cards and independent reads, setup panel, no-organization onboarding, command palette and keyboard shortcut, navigation grouping and pending-request badge, command-palette keywords and paired locales |
| Owning modules | `web` end-user console (`UserHomePage`, `UserShell`, navigation model, `CommandPalette`, locales and styles); existing user-surface tenancy, auth, billing, metering and notification APIs |
| Related documents | [Console Surface Separation](./console-surface-separation.md) · [Unified Login & Role-Based Routing](./unified-login-role-routing.md) · [SDK / Quickstart](./sdk-quickstart.md) · [Usage Dashboards & Per-Request Cost Attribution](./usage-dashboard.md) · [Balance (Prepaid) & Quota (Postpaid) Account Modes](./balance-quota.md) |
| Status | Implemented; deployed and verified from the console |

## 1. Background

The end-user console had all the capabilities a tenant developer needs — API keys, usage, billing, request logs, playground, quickstart and notifications — but its landing page was `/usage`, a detailed usage report. A user who had just signed in saw a cost report before its balance, pending join requests, unread notifications or whether an API key existed. All three questions required opening a different page.

The account category of the end-user navigation was a flat list of ten entries (organizations, projects, requests, profile, activity, webhooks, notifications, traces, errors, data export). Scanning it for "where do I apply to join an organization" or "where do I manage my webhooks" took reading every row. The admin console already had a command palette (Cmd/Ctrl+K), but the end-user console did not, even though the end user is the persona most likely to be in the product for a single task — create a key, copy an endpoint, check spend.

Pending join requests were visible only after opening `/my-requests`, and an unread notification count appeared only on the bell. The quickstart page existed but did not tell the user whether a usable key was already in place. Above all, there was no first-run answer for a user without an organization: the console rendered organization-scoped pages and API failures instead of an onboarding step.

This change adds no server API, no schema change and no new aggregate RPC. It composes existing user-surface endpoints into a workspace, a command palette, a navigation badge and grouped navigation.

## 2. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **The end-user console home is `/home`** (`UserHomePage`). `/` redirects there, login and registration land there, and the 404 home link points there. `/usage` remains the detailed usage report. | The first screen should answer "what should I do next", not only "what did I spend". The usage report is one click away and stays the source of detailed numbers. |
| D2 | **The workspace shows four independent summary cards**: balance or monthly budget, this month's spend, pending join requests and unread notifications. Each source is read in parallel with `Promise.allSettled`; a failed source is listed in a partial-failure banner and shown as `—`, never as a misleading zero. | The four numbers come from different services and must not fail together. An unavailable balance must not read as "no balance". |
| D3 | **The first-run setup panel checks whether a usable API key exists and offers the first request.** A key is usable when it is not revoked and not expired; a revoked or expired key does not satisfy setup. The remaining action is either "Create a key" or "Make your first request". | New users stall at "I have a key, now what?" and existing users need to see whether their key still works; the same panel answers both without duplicating the API-key page. |
| D4 | **A user without an organization gets onboarding, not empty metrics.** The workspace explains that API keys, billing and usage belong to an organization and offers "Apply to join an organization" and "View my organizations". Summary cards and setup render only with an organization. | A user who is not yet in an organization cannot have keys, balance or usage; showing four dashes or error banners as the first screen is a dead end. |
| D5 | **The end-user shell has a command palette** reusing the shared `CommandPalette` and the same navigation model as the admin shell. Cmd/Ctrl+K toggles it, and a top-bar button opens it. Search matches labels, categories, paths, groups and task keywords. | The admin console already established the pattern and the keyboard habit. A single, consistent destination search serves task-oriented users better than memorizing ten account entries. |
| D6 | **The account category is grouped by task**: Organization (my organizations, my projects, my requests), Personal (profile, data export) and Signals (activity, webhooks, notifications, traces, errors). Groups are rendered as quiet labels inside the existing sidebar. | A long list becomes three scannable questions — "which organization am I in", "what is my account", "what happened" — without hiding any entry. |
| D7 | **Pending join requests appear as a count on "My Requests"** in the navigation and in the workspace. The shell reads the user's own join requests, counts `pending`, refreshes on navigation and on a slow timer, and leaves the last known count on failure. | A user waiting for access has no reason to open a request page repeatedly; the queue becomes visible where navigation already is. |
| D8 | **No server API, no schema change, no aggregate RPC.** The workspace, badge and setup read existing user-surface endpoints: `/api/v1/tenancy/my-organizations`, `/my-projects`, `/join-requests`, `/api/v1/auth/api-keys`, `/api/v1/billing/balance`, `/api/v1/metering/usage-dashboard` and `/api/v1/notifications/unread-count`. | The console composes existing contracts. The same endpoints remain authoritative for each number, and no new authorization surface is introduced. |
| D9 | **Existing routes and behavior are preserved.** `/usage`, `/quickstart`, `/api-keys`, `/billing`, `/my-requests`, the seven end-user categories, existing test IDs and the tenant navigation contract are unchanged. The new workspace uses a new route and new test IDs. | The change is additive; every previous deep link and test continues to work. |

## 3. Requirements

### FR1 — Workspace as the user landing page
- `/` redirects to `/home`, and signing in or registering lands on `/home`.
- The workspace shows balance or monthly budget, this month's spend with tokens and requests, pending join request count and unread notification count.
- The workspace reads each source independently; a failed source appears in the partial-failure banner with `—` as its value, and the remaining cards still render.
- A billing account in `hasAccount=false` state is treated as a normal onboarding state, not a failure.
- The workspace offers quick entries to the Playground, Quickstart, billing, usage report, requests and notifications.

### FR2 — First-run setup and no-organization onboarding
- With an organization, the setup panel reports whether a usable API key exists. `0` usable keys shows "Create your first API key"; a positive count shows "An API key is ready" with the count; an unavailable key source shows an unknown state.
- The first-request row offers API docs and the Playground.
- Without an organization, the workspace shows the no-organization panel and does not show summary cards or the setup panel.
- The no-organization panel leads to `/my-requests` and `/my-org`.

### FR3 — Command palette
- Cmd/Ctrl+K opens and closes the destination palette from anywhere in the end-user shell, and a top-bar button opens it.
- Search matches navigation labels, category labels, paths, group labels and task keywords; selecting a result navigates to that destination and closes the palette.
- The palette includes the new `/home` entry and the existing end-user destinations.
- Keyboard behaviour (arrow keys, Enter, Escape) matches the admin palette because it is the same component.

### FR4 — Navigation grouping and pending work
- The account category renders the three groups Organization, Personal and Signals with localized labels.
- A pending join request count appears on `/my-requests` when the count is positive, with a localized title.
- A failed count never renders as `0` and never removes the navigation entry.
- Pending join requests are counted for the signed-in user's own requests, not for an organization's queue.

### FR5 — Localization and compatibility
- New labels, notes, failure sources, onboarding copy and badge titles exist in English and Chinese with identical key sets.
- Existing end-user routes, navigation categories and test IDs remain.
- The web console builds and the locale parity check passes.

## 4. Page and API surface

| Surface | Endpoint / change |
| --- | --- |
| Workspace `/home` | `GET /api/v1/tenancy/my-organizations`; `GET /api/v1/tenancy/my-projects`; `GET /api/v1/tenancy/join-requests`; `GET /api/v1/auth/api-keys?page.limit=100`; `GET /api/v1/billing/balance`; `GET /api/v1/metering/usage-dashboard?since={monthStart}&until={monthEnd}&group_by=model`; `GET /api/v1/notifications/unread-count` (all existing user-surface endpoints) |
| Shell navigation badge | `GET /api/v1/tenancy/join-requests` (existing), counting `status=pending` for the signed-in user |
| Command palette | The shared `CommandPalette` over `USER_NAV_CATEGORIES`; no new API |
| Routing | `realmHome('user')` is `/home`; the 404 home link is `/home`; `/` redirects to `/home` |

## 5. Data and compatibility

- No schema change, migration, backfill, new route or new server API. Every number comes from an existing user-surface endpoint the corresponding page already calls.
- The server remains authoritative for membership, API-key state, balance and usage. The workspace only displays projections and treats failures as unknown.
- The pending-request count is the user's own join-request list, not an organization queue; an unavailable list leaves the last known count or hides the badge.
- Rollback is a console image rollback. The change is web-only: no server image or database change is required.
- Existing `/usage`, `/quickstart`, `/api-keys`, `/billing` and `/my-requests` keep their routes and contents.

## 6. Acceptance criteria

1. Given a signed-in user with an organization, when the console is opened at `/`, it lands on `/home` and shows the balance or budget card, the month spend card, the pending-request card, the unread-notification card and the setup panel.
2. Given a source fails, the corresponding value is `—`, the partial-failure banner names the source and the other cards remain.
3. Given a user with no organization, `/home` shows the no-organization onboarding and no summary cards; the primary action opens `/my-requests`.
4. Given a user with no usable API key, the setup panel says to create a key; after a key is created, it says a key is ready and reports the count.
5. Given a pending join request, the workspace card and the "My Requests" navigation badge both report one; an approved or rejected request is not counted.
6. Opening the command palette and searching for a destination such as "usage" finds and navigates to the destination; Cmd/Ctrl+K opens and closes the palette.
7. The account category shows the Organization, Personal and Signals groups and all ten entries within them.
8. The web console builds and the locale parity check passes; existing console-surface, usage and unified-login behaviour keeps working with the `/home` landing.

## 7. Test matrix

| Area | Test |
| --- | --- |
| End-user workspace | `test/e2e/tests/userWorkspace.js` (tag `user-workspace`): `/home` landing and grouped account navigation, command palette search and navigation, API-key setup state, pending join request in the workspace and badge, and the no-organization onboarding state |
| Existing surface tests | `test/e2e/tests/consoleSurfaces.js` AC1 and `test/e2e/tests/unifiedLogin.js` AC4/AC9/AC11 updated from `/usage` to `/home` |
| Web checks | `web` build and `npm run check:locales` |
| Regression | Existing end-user pages, navigation and API-key/usage/billing suites |

The new Nightwatch cases require the compose stack. In an environment without it, the suite is syntax-checked and the deployed console is verified through a real browser instead.

## 8. Non-goals and limits

- No aggregate dashboard RPC; the workspace reads existing endpoints and shows unknowns on failure.
- No change to the server-side membership, billing, metering or notification models.
- No removal of `/usage` or replacement of the detailed usage report; the workspace links to it.
- No per-user saved layout, widget customisation or notification preferences in the workspace.
- The pending-request badge is a count of the signed-in user's own requests; it is not an administrator queue and does not replace the admin join-request badge.
