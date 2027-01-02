# Project Administrator Console — Project Workspace, Task Navigation and Project Budget

| Attribute | Content |
| --- | --- |
| Feature point | Project administrator console: a project-scoped landing workspace, task-grouped navigation, pending project join-request counts and badges, a project budget and quota page with edit, optimization entry, and admin-realm access for a pure project administrator |
| Document scope | Project scope landing page, navigation and pending-work badges, project budget read/edit, role/capability copy, command-palette keywords, and the login-realm rule that lets a project administrator enter the admin console without an organization administrator role |
| Owning modules | `web` admin console (`ProjectHomePage`, `ProjectQuotaPage`, `ProjectQuotaDialog`, `AdminShell`, `ScopeContextBar`, navigation model, `admin-scope`), `auth` login-realm derivation, `tenancy` membership resolver; existing tenancy budget, join-request and optimization APIs |
| Related documents | [Organization Administrator Console](./org-admin-console.md) · [Admin Agent Usability](./admin-agent-usability.md) · [Console Surface Separation](./console-surface-separation.md) · [Balance and Quota](./balance-quota.md) · [Cost Optimization Recommendations](./cost-optimization.md) |
| Status | Implemented; deployed and verified from the console |

## 1. Background

The project administrator was the narrowest administrator role with a console of its own, but the console was a single roster page. A project administrator landed on `/admin/project-members`, saw no answer to "what needs attention in this project", had no budget or quota page even though the server already allowed the project-admin role to read and edit the project quota, and had no entry to the project's optimization recommendations even though that page already scopes by project. Pending project join requests were only visible after opening the join-request list; the scope context showed the member count but not the pending work.

There was also a login defect: the login realm was derived only from organization roles. An account whose organization role was `member` but whose project role was `admin` received a user-realm session, so the console rejected it before the project scope could be chosen. The grant existed in `project_members` and `GetMyAdminScopes` returned the project scope, but the person could not enter the admin console to use it.

This change makes the project an operable console in its own right, using existing project-scoped endpoints. It adds no aggregate RPC and no database migration. The only server change is the admin-realm entitlement check that recognises a project-admin membership.

## 2. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **The project workspace is the project scope home** (`/admin/project-home`). It reads pending project join requests, the project roster total, the project quota and the optimization overview in parallel; each read degrades independently, and a failed source is shown as `—` with a partial-failure banner instead of zero. | The first screen answers "what needs attention in this project", and one unavailable source cannot look like a clean zero. |
| D2 | **Project navigation is grouped by task**: Workbench (project home), Access (project members, join requests), Cost (budget & quotas, optimization). The entries are capability-filtered for the project scope. | The project administrator scans the same task vocabulary as the organization administrator without inheriting organization entries. |
| D3 | **Pending project join requests appear in the project workspace, the navigation badge and the scope context bar.** The shell reads the pending count for the active project and the context bar reads both the project member total and the pending request total. A failed count is omitted. | The queue is visible before the list is opened, without a new aggregate RPC. |
| D4 | **Project budget is a dedicated page** (`/admin/project-quota`) that states the monthly spend limit, spent, remaining and the 0/80/100% budget state, lists the five runtime quotas, and edits every limit through the shared quota dialog. The page only reads and writes the project quota with the project scope id. | The project administrator needs one place to answer "how much may this project spend, and how much is left"; the same server contract is used by the organization project registry. |
| D5 | **The quota edit dialog is shared** between the organization project registry and the project budget page (`ProjectQuotaDialog`). | Two surfaces editing the same server contract must not drift in fields or validation. |
| D6 | **The optimization recommendation entry is part of the project console** and opens the existing optimization page in project scope. | The optimization page already scopes by `project_id`; the project administrator should reach it from the task where the need arises. |
| D7 | **The scope role copy states what a project administrator can do**: manage this project's members, join requests and budget, and read this project's optimization suggestions. | "Admin" means different grants in platform, organization and project scopes; the capability sentence makes the boundary explicit. |
| D8 | **A project administrator may hold an admin-realm session even when their organization role is `member`.** The login realm checks organization administrator roles first and then asks whether the account has a project-admin membership (`HasProjectAdminRole` in tenancy). The same check is used by local-account session issuance, SSO password login and the switch-to-admin surface. | The project scope is an admin scope; without the realm the project administrator cannot enter `/admin` at all. The check is scoped to the user's own membership rows and is not a grant of organization authority. |
| D9 | **No aggregate RPC, no new server API and no database migration.** The workspace, counts, budget page and navigation use existing project-scoped endpoints and fields. | The console change composes existing contracts; the server change is limited to the login-realm entitlement. |

## 3. Requirements

### FR1 — Project workspace as landing page
- A browser holding a project admin scope that opens `/admin` lands on `/admin/project-home`; the route is the project scope home.
- The workspace shows pending project join requests, the project member count, the current cycle spend (including the monthly limit when one is set) and the active optimization count with the estimated saving.
- Each source is independent: a failed source is listed in a partial-failure banner and its value is `—`.
- The budget panel shows spent/limit/remaining, a progress bar, an exceeded message and a near-limit warning; an unlimited budget is shown as unlimited and never flagged as exceeded.
- The workspace offers shortcuts to the project members, join requests, budget and optimization.

### FR2 — Project navigation and pending work
- The project navigation shows three groups: Workbench (project home), Access (project members, join requests) and Cost (budget & quotas, optimization).
- The scope context and the navigation show the pending project join-request total for the active project; the context bar also shows the project member total.
- A failed count is absent, never `0`.
- The command palette matches project navigation labels, groups, paths and task keywords, so `project`, `members`, `budget`, `spend`, `limit` or `saving` finds the right project entry.
- Organization-only entries (organization projects registry, organization roster) never appear in the project scope.

### FR3 — Project budget and quotas
- The budget page shows the monthly spend limit, the spent amount, the remaining amount, the used percentage and the progress bar.
- A project at its limit shows an exceeded state; a project at or above 80% and below the limit shows a near-limit warning; an unlimited budget shows an unlimited state and no warning.
- The runtime quota panel shows max concurrent requests, max batch jobs per day, max output tokens per request, max tokens per minute and max input tokens; `0` is shown as unlimited.
- The edit action opens the quota dialog with the current values, saves through `PATCH /api/v1/admin/tenancy/projects/{project_id}/quota`, closes on success and reloads the page; a save failure keeps the dialog and shows the server message.
- The page offers the optimization entry.

### FR4 — Role context and capability copy
- Under the project scope, the scope bar shows the project name, the project scope type, the localized project role, the project capability sentence and the project data boundary naming the active project.
- The role capability copy is localized in English and Chinese.

### FR5 — Admin-realm access for a project administrator
- A local account whose organization membership role is `member` and whose project membership role is `admin` receives an admin-realm session at login.
- A local account that is only an ordinary project member still receives a user-realm session.
- The same entitlement check applies to SSO password login and to the switch-to-admin surface; the check never widens organization-scoped authorization.

### FR6 — Existing behaviour is preserved
- Existing admin routes, test IDs, organization console navigation, project registry and quota dialog behaviour are unchanged outside these additions.
- The organization console keeps the cross-project budget view and the organization project registry.
- The web console builds with paired locales.

## 4. Page and API surface

| Surface | Endpoint / change |
| --- | --- |
| Project workspace `/admin/project-home` | `GET /api/v1/admin/tenancy/join-requests?targetType=project&targetId={project}&status=pending&page.limit=1`; `GET /api/v1/admin/tenancy/projects/{project}/members?page.limit=1`; `GET /api/v1/admin/tenancy/projects/{project}/quota`; `GET /api/v1/admin/optimization?project_id={project}` (all existing, project-scoped) |
| Project budget `/admin/project-quota` | `GET /api/v1/admin/tenancy/projects/{project}/quota`; `PATCH /api/v1/admin/tenancy/projects/{project}/quota` (existing) |
| Scope context and navigation | Existing project member and join-request list endpoints at `page.limit=1`; `GET /api/v1/admin/tenancy/my-admin-scopes` (existing) |
| Login realm | `tenancy.MembershipResolver.HasProjectAdminRole(ctx, userID)`; `auth.Service.canEnterAdminRealm` used by local login, SSO password login and switch-to-admin |
| Optimization entry | Existing `/admin/optimization` route and `GET /api/v1/admin/optimization?project_id={project}` |

## 5. Data and compatibility

- No schema change, migration, backfill or new route. The response fields used by the console already exist.
- The server remains the authority for project budget access and for the admin-realm entitlement. The project-admin check reads `project_members.role = admin` for the caller only; it does not grant organization administration, organization audit, organization settings or platform assets.
- The scope context count now includes pending project join requests; an unavailable source remains absent.
- Rollback: the console additions are a web image rollback. The login-realm fix lives in the server image; rolling back the server image would again deny a pure project administrator the admin realm, so the two images should be deployed together or the server rolled back alongside the console.
- Deployment requires a new console image for the pages and navigation, and a new server image for the login-realm entitlement.

## 6. Acceptance criteria

1. Given a browser holding only a project admin scope, when it opens `/admin`, it lands on `/admin/project-home`; the workspace renders pending join requests, members, spend, optimization, the budget panel and shortcuts; the project navigation shows the workbench, access and cost groups and does not show organization-only entries.
2. Given the project scope, the scope bar shows the localized role (`Admin`), the project boundary naming the active project and the "Project administrator" capability sentence.
3. Given a pending project join request, the project workspace, the scope bar and the join-request navigation badge each report one pending request.
4. Given a project with a 10.00 monthly limit and 8.50 spent, the budget page shows 85%, the near-limit warning, the limit, spent and remaining amounts and the runtime quotas; raising the limit to 20.00 through the edit dialog clears the warning and shows the new limit.
5. In the command palette, a task keyword such as `spend` finds the project budget entry and navigates to it.
6. The project optimization entry opens `/admin/optimization` in project scope without the permission-denied state.
7. A local account whose organization role is `member` and project role is `admin` receives an admin-realm session and can enter the project console; an ordinary project member receives a user-realm session.
8. The web console builds with paired locales; changed Go packages pass lint, unit tests and FVT; the new Nightwatch suite passes where the compose stack is available.

## 7. Test matrix

| Area | Test |
| --- | --- |
| Project console | `test/e2e/tests/projectAdminConsole.js` (tag `project-admin-console`): project landing and task navigation, scope role/capability/boundary, pending join counts and badge, budget near-limit and edit, command-palette keyword, optimization entry |
| Project session seed | `test/e2e/seed/session/seed_session.go` gains `-project` and `-project-role` so a project administrator can be seeded with organization role `member`; `test/e2e/page-objects/api.js` forwards them |
| Login realm | `services/auth/local_account_test.go`: `TestServiceLoginDerivesAdminRealmForProjectAdmin` proves a project admin with organization role `member` receives the admin realm while an ordinary project member receives the user realm |
| Budget spend seed | `test/e2e/seed/budgets/seed_budgets.go` writes settled charge records for the project so the budget page shows near-limit states in the compose stack |
| Web checks | `web` build and locale parity |
| Regression | Existing organization console, tenancy and auth suites; Go lint/unit/FVT |

## 8. Non-goals and limits

- No project-level aggregate dashboard RPC; the workspace reads existing endpoints and shows unknowns on failure.
- No new project authorization rule beyond the admin-realm entitlement; project budget reads and writes stay governed by the server's project-admin or organization-admin rule.
- The organization console keeps the cross-project budget view; the project budget page does not replace it.
- No new notification channel and no automatic budget enforcement beyond the existing spend gate.
- The new Nightwatch cases require the compose stack; when it is not running, the suite is recorded as not executed in that environment and the console surface is verified against the deployed console instead.
