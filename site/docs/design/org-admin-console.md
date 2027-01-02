# Organization Administrator Console — Workspace, Task Navigation, Pinned Audit and Shared API Keys

| Attribute | Content |
| --- | --- |
| Feature point | Organization administrator console: an organization-scoped landing workspace, task navigation with pending-work counts, pinned organization audit, persistent role context, path-preserving scope switching, budget attention and organization-shared API keys |
| Document scope | Organization scope landing page, navigation and pending-work badges, scope context role/capability copy, audit scoping, scope switch return path, project budget attention states and shared API key management in the user console |
| Owning modules | `web` admin console (`OrgHomePage`, `AdminShell`, `ScopeContextBar`, navigation model, `AuditLogsPage`, `OrganizationBudgetsPage`) and `web` user console (`ApiKeysPage`); existing tenancy, auth, billing and audit APIs |
| Related documents | [Admin Agent Usability](./admin-agent-usability.md) · [Console Surface Separation](./console-surface-separation.md) · [Project Administrator Console](./project-admin-console.md) · [Balance and Quota](./balance-quota.md) · [Multi-tenancy](./multi-tenancy.md) |
| Status | Implemented; deployed and verified from the console |

## 1. Background

The admin console had grown platform-first: an organization administrator who entered the organization scope landed on a resource list (members) rather than on an answer to "what needs attention right now". Pending join requests and pending invitations lived only inside their own lists, the scope context showed a raw role value, and the audit page defaulted to every organization even when the active scope was one organization. Switching scope discarded the page the administrator was on. The project budget page listed every project without pointing at the ones that were over or near their monthly budget. After the console surface separation removed `/admin/api-keys`, the organization-shared API keys had no management surface in the user console.

This change makes the organization an operable console in its own right. It adds no aggregate API, no database migration and no new server-side business rule: every panel reads an existing organization-scoped endpoint, and the server remains authoritative for who may do what.

## 2. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **The organization workspace is the organization scope home** (`/admin/org-home`). It reads the organization summary (member/project counts), the pending join-request and invitation totals, and the billing balance in parallel; each read degrades independently, and a failure is shown as an unknown value (`—`) with a partial-failure banner rather than as zero. | The first screen answers "what needs attention", and a single failing source never disguises itself as a clean zero. |
| D2 | **Pending-work counts appear in the scope context bar and as navigation badges**. They reuse the pending list endpoints at `page.limit=1` and read `pageMeta.total`; an unavailable count is omitted. | Make the queue visible before the list is opened, without a new aggregate RPC. |
| D3 | **Organization audit is pinned to the active organization.** The organization scope hides the organization selector, shows a fixed-organization label and sends the scope organization id; it does not request the organization list. The organization navigation includes the audit entry. The server allows organization members and above to read their organization's audit events. | An organization administrator reviewing their own trail should not be able to widen the view, and should not need a platform-only list endpoint. |
| D4 | **Role labels are localized from the state enum (`tEnum`), and the role's capability is persistent in the scope bar.** The scope bar names what the active role may do (platform / organization owner / organization administrator / project administrator) beside the boundary. | "Admin" in an organization, platform and project scope means three different things; the operator needs the sentence, not just the word. |
| D5 | **Switching scope preserves the current page when the target scope can render it.** The scope switch navigates to `/admin?next=<current path and query>`; the destination resolver accepts a path that starts with `/admin/` and exists in the target scope's navigation model, otherwise it falls back to that scope's home. | A scope switch is a context change, not a navigation reset; unrenderable targets must not strand the operator. |
| D6 | **Project budgets expose an attention view**: a project is over budget when its limit is greater than zero and spent is at least the limit, and near budget when spent is at least 80% but below the limit. The page shows per-row badges, a banner and a toggle that filters to those projects; pagination follows the visible rows. The threshold and `limit > 0` guard keep unlimited and freshly created projects out of the alert. | The administrator sees the exceptions first without a new query, and an unlimited budget is never reported as exceeded. |
| D7 | **Organization-shared API keys are managed from the user console `/api-keys`**, through the "My keys" and "Shared keys" tabs backed by the existing user-surface list scope (`mine` / `shared`). The shared tab creates keys with `shared: true`; the server accepts that only from an organization owner or administrator and rejects a member with 10036. The `/admin/api-keys` route is not restored and the user page calls no `/api/v1/admin/*` endpoint. | Shared keys are an organization asset visible to tenants; keeping them on the tenant surface preserves the surface boundary and keeps the server as the authority. |
| D8 | **No aggregate RPC, no new server API and no database migration.** The workspace, counts, audit scoping, budgets and shared keys all use existing endpoints and existing fields. | The console change is a composition of existing contracts; rolling back is a web image change only. |
| D9 | **Task keywords live on navigation items** and feed the command palette search. A page finds itself by the task it answers ("invite", "pending", "governance") without a second destination registry. | Search should follow the task language operators use, and the palette stays driven by the one navigation model. |

## 3. Requirements

### FR1 — Organization workspace as landing page
- A single-scope organization administrator entering `/admin` lands on `/admin/org-home`; the route is the organization scope home.
- The workspace shows pending join requests, pending invitations, the member count and the project count, each with a link to its list.
- The billing panel shows cycle spend against the quota when an account exists, a progress bar, an over-limit message and a near-limit warning; an organization without an account shows a first-run empty state instead of an error.
- Each of the four reads is independent: a failed source is listed in a partial-failure banner and its value is `—`.
- The workspace offers the next actions (invite, create project, budgets, usage, audit, user quotas) and never invents a number.

### FR2 — Organization navigation and pending work
- The organization navigation groups its entries by task: Workbench (organization home), Access (members, invitations, join requests, user quotas), Projects, Governance (audit), Settings (organization settings, owner only), plus the billing category (usage, optimization, budgets, billing).
- The scope context and the navigation show the pending join-request and pending invitation totals for the active organization; the counts refresh when the scope changes and are cleared before the new requests settle.
- A failed count is absent, never `0`.
- The command palette matches navigation labels, group labels, paths and task keywords, so "governance", "invite" or "pending" finds the right entry.

### FR3 — Persistent role context
- Every admin page shows the scope name, scope type, localized role, data boundary and the role's capability sentence.
- Role names come from the shared state enum and are localized in both languages.
- The organization scope keeps its boundary statement ("this organization") distinct from platform ("all organizations") and project ("this project").

### FR4 — Organization-pinned audit
- Under the organization scope, `/admin/audit-logs` fixes the organization to the active scope, shows the fixed-organization label and hides the organization selector.
- The page neither loads the organization directory nor lets a URL parameter widen the organization; existing action, resource and result filters remain.
- A platform-scope audit view keeps its organization filter.

### FR5 — Path-preserving scope switch
- When more than one scope is available, the scope bar offers the switch; it carries the current path and query to the scope selection page.
- A selected scope re-enters the carried path only when the path belongs to that scope's navigation; otherwise it lands on the scope home.
- Switching from an organization-scoped page to the platform scope keeps a shared page (for example the audit list) and its query filters; a page the platform scope does not have falls back to the platform home.

### FR6 — Budget attention
- A project over its monthly limit shows an error badge; a project at or above 80% and below the limit shows a warning badge.
- When any project needs attention, the page shows a banner and a filter toggle; the toggle filters the list and pagination to the attention set, and can be turned off.
- Unlimited budgets, and projects without a budget, are never flagged.
- The budget can still be edited from the row and the page keeps its account cards, loading, empty and error states.

### FR7 — Shared API keys in the user console
- The user console `/api-keys` offers "My keys" and "Shared keys" tabs; the shared tab lists organization-shared keys through the user-surface API with the shared scope and shows that they are administered by organization owners and administrators.
- The create action in the shared tab creates a shared key; the create dialog gives it the shared default.
- An organization owner or administrator can create a shared key and sees the one-time key dialog; an ordinary member receives the server's permission error in the create dialog.
- The shared tab has its own empty state and the page provides no link into the admin console.

### FR8 — Existing behaviour is preserved
- Existing admin routes, test IDs, list filters, pagination, actions and error handling are unchanged outside these additions.
- The user console keeps its surface rule: no user page issues a request to `/api/v1/admin/*`.
- The web console builds with paired locales.

## 4. Page and API surface

| Surface | Endpoint / change |
| --- | --- |
| Organization workspace `/admin/org-home` | `GET /api/v1/admin/tenancy/organizations/{organization_id}`; `GET /api/v1/admin/tenancy/join-requests?targetType=organization&targetId={org}&status=pending&page.limit=1`; `GET /api/v1/admin/tenancy/organizations/{org}/invitations?status=pending&page.limit=1`; `GET /api/v1/admin/billing/balance` (all existing, organization-scoped) |
| Scope context and navigation | Existing organization list endpoints at `page.limit=1` for project/member totals and the two pending queues; pending badge count in the shell |
| Scope role and capability | `GET /api/v1/admin/tenancy/my-admin-scopes` (existing) and the state enum labels |
| Organization audit `/admin/audit-logs` | `GET /api/v1/admin/audit/events` with the scope organization id; no organization lookup under the organization scope |
| Scope switch | `/admin` scope selection page; `?next=` return path validated against the target scope's navigation |
| Project budgets `/admin/budgets` | `GET /api/v1/admin/tenancy/projects`, `GET /api/v1/admin/tenancy/projects/{project_id}/quota`, `PATCH /api/v1/admin/tenancy/projects/{project_id}/quota`, `GET /api/v1/admin/billing/balance` (existing) |
| User API keys `/api-keys` | `GET /api/v1/auth/api-keys?scope=mine|shared`, `POST /api/v1/auth/api-keys` with `shared=true` (existing user-surface endpoints) |

## 5. Data and compatibility

- No schema change, migration, backfill or new server route. The response fields used by the console already exist.
- The server remains the authority for the shared-key rule: a session whose organization membership is not an administrator gets 10036 on a shared create, and the console displays the server message instead of pre-empting it with a client-only gate.
- The user-console shared list is the existing key list filtered by ownership; keys created before this change without an owner are shared keys and appear in the shared tab.
- Rollback is a web image rollback: the new route and components can be removed without data consequences, and the server is unchanged.
- Deployment requires a new console image only; no controller, migration job or API change is involved.

## 6. Acceptance criteria

1. Given a browser holding only the organization administrator scope, when it opens `/admin`, it lands on `/admin/org-home`; the workspace renders the pending join requests, pending invitations, members, projects, budget panel and shortcuts; the organization navigation shows the workbench, access, projects, governance and billing entries and does not show organization settings for a non-owner.
2. Given the organization scope, the scope bar shows the localized role (`Admin`), the organization boundary and the "Organization administrator" capability sentence; the pending counts appear when their requests succeed and are absent when they fail.
3. Given pending join requests and pending invitations for the active organization, the scope bar and the navigation show both counts.
4. Given the organization scope, `/admin/audit-logs` shows the fixed-organization label, hides the organization selector and does not query the organization list.
5. Given platform and organization scopes, switching scope from an organization page with `?action=login` to the platform scope keeps the path and query; the role label becomes the platform role; a path the target scope cannot render falls back to the target scope home.
6. In the command palette, a task keyword such as `governance` finds the audit entry.
7. In the project budget page, a project over its limit has the over-budget badge and a project at or above 80% below the limit has the near-limit badge; the filter toggle hides projects that need no attention and the banner reports the count.
8. Given an organization owner/administrator user-realm session, the shared tab creates a shared key and shows it once; given an ordinary member, the create dialog displays the server's 10036 message; the page calls no admin-surface endpoint.
9. The web console builds with paired locales; the Go packages touched by the e2e seed helper pass lint, unit tests and FVT; the new Nightwatch suite passes where the compose stack is available.

## 7. Test matrix

| Area | Test |
| --- | --- |
| Organization console | `test/e2e/tests/orgAdminConsole.js` (tag `org-admin-console`): organization landing and navigation, role/capability context, pending counts and badges, pinned audit, path-preserving scope switch, command-palette keyword, budget attention, shared key create and member rejection |
| Pending counts seed | `test/e2e/seed/session/seed_session.go` gains `-member-role` so a user-realm session can carry the organization administrator membership the shared-key branch needs; `test/e2e/page-objects/api.js` forwards it |
| Budget spend seed | `test/e2e/seed/budgets/seed_budgets.go` writes settled `charge_records` for the current hour and project so the budget page shows over/near states in the compose stack |
| Web checks | `web` build and locale parity |
| Regression | Existing admin and user e2e suites, Go lint/unit/FVT |

## 8. Non-goals and limits

- No organization-level aggregate dashboard RPC; the workspace reads existing endpoints and shows unknowns on failure.
- No new organization authorization rule; audit reach is the server's existing organization-member scope, and shared-key creation stays owner/admin-only server-side.
- No restoration of `/admin/api-keys`; shared keys remain a user-console management surface.
- No new notification channel, no automatic budget enforcement beyond the existing spend gate, and no alerting on the 80% threshold.
- The new Nightwatch cases require the compose stack; when it is not running, the suite is recorded as not executed in that environment and the console surface is verified against the deployed console instead.
