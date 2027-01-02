# Admin Agent Usability — Task Navigation, Scope Context, Alert Workflow and Page States

| Attribute | Content |
| --- | --- |
| Feature point | Development-agent optimization of admin-console task navigation, persistent scope context, alert triage workflow, and shared page states |
| Document scope | Admin navigation IA, pinned quick-access entries and role capabilities, persistent scope context and impact counts, incident alert triage (ownership, acknowledgement, silence, escalation, false positive, deduplication), and shared page header/state components |
| Owning modules | `web` admin console (`AdminShell`, `ScopeContextBar`, navigation model, fault pages, shared components), `fault` service and gateway for alert triage |
| Related documents | [Operations Workspace](./ops-workspace.md) · [Fault Diagnosis and Auto Recovery](./fault-diagnosis-auto-recovery.md) · [Notification Center](./notification-center.md) · [Organization Administrator Console](./org-admin-console.md) · [Project Administrator Console](./project-admin-console.md) |
| Status | Implemented; deployment verified from the console |

## 1. Background

The admin console had grown into a long mixed navigation, where observation, workload, access, billing and platform settings sat under broad labels. The active scope was only shown in the bottom account block, so an operator could act without a continuous reminder of which organization, project or platform boundary applied. Alerts could be diagnosed and recovered but could not be owned, acknowledged, silenced, escalated or closed as false positives, and repeated signals could create duplicate incidents. List pages each re-implemented headers and loading/error/empty/permission states, which produced inconsistent affordances.

This change addresses those four findings without adding a new aggregate API or changing existing routes, list filters, or recovery actions. The organization console built on this navigation and scope model—including the organization workspace, pending-work counts, pinned audit and budget attention—is specified in [Organization Administrator Console](./org-admin-console.md).

## 2. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **Admin navigation is grouped by task domain** (`ops`, `inference`, `observe`, `billing`, `access`, `platform`). Existing category IDs, item paths, labels and test IDs are preserved; the single-entry `governance` category is folded into platform. | Operators scan tasks, not resource lists; existing bookmarks and automation stay valid. |
| D2 | **Quick access** shows pinned entries in the sidebar. Pins live in `localStorage` and are filtered against the entries granted by the active scope, so stale or revoked entries never render. Recent visits are intentionally not tracked. | Fast return to a working set without a backend preference store, and no behavioral history is retained. |
| D3 | **Navigation is capability-filtered from the active scope role**: organization owners keep the organization settings entry, and both organization owners and organization administrators see their organization's projects and budgets; both also keep membership and billing entries, while project/platform admins see their scoped sets. The platform scope hides the project budget page. Capability checks are declarative on items. | The role with the narrower grant never sees an entry it cannot operate; the server remains authoritative. Budgets belong to the organization's projects, so an organization administrator needs them, while the platform scope has no single organization whose projects it could budget. |
| D4 | **Scope context is persistent above every admin page**: scope name/type, localized role, the role's capability sentence, explicit data boundary (`all organizations` vs `only this organization` vs `only this project`), live impact counts, and the scope switch. The duplicate bottom account switch is removed; existing `admin-scope-switch` test id moves to the context bar. | The active boundary and impact must be visible while acting, not only after opening a menu; an organization, platform and project "admin" are three different grants, so the role's capability must be stated. |
| D5 | **Scope impact counts reuse existing list endpoints** with `page.limit=1` and tolerant, independent reads; a failed count is omitted rather than shown as zero. Platform shows organizations/projects/users; organization shows its projects/members and pending join requests/invitations; project shows its members and pending join requests; active alerts are shown for the platform scope. | No aggregate RPC, no cross-module coupling; the same numbers as the source lists, and no global count is presented as scoped when the source endpoint is not organization-scoped. |
| D6 | **Incidents are the alert record.** Acknowledgement, owner assignment, silence, escalation and false-positive closure are incident fields plus timeline steps and audit events. No parallel alert model is introduced. | One lifecycle, one timeline; the existing diagnosis and recovery flow remains authoritative. |
| D7 | **Triage actions are explicit RPCs**: acknowledge, assign, silence, escalate, false-positive. Acknowledgement is idempotent and keeps the first actor/time; silence with until=0 clears; false positive closes the incident as resolved and blocks further triage. | Clear optimistic and terminal semantics, small API surface, auditable behaviour. |
| D8 | **Signals are deduplicated against an active incident for the same target**. A repeated signal while the target already has a detected/diagnosing/recovering incident is ignored. | Prevent alert storms and duplicate incidents without dropping a new failure after the prior one closes. |
| D9 | **A shared `PageHeader`, `PageState` and `FilterBar`** provide the standard header, loading/error/empty/permission state and filter strip. Fault list, fault detail and the operations overview are migrated first; page-specific copy and test IDs remain. | One accessible contract per page region and a migration path for remaining pages. |
| D10 | **No database DDL or seed SQL**: new incident fields are GORM AutoMigrate columns with empty/zero defaults, so existing rows stay valid. | Follows the repository's migration policy and allows rolling deployment. |

## 3. Requirements

### FR1 — Task navigation and quick access
- The platform admin navigates by operation task, with observation split out from platform settings and governance merged into platform.
- Pinned entries survive reloads; pin/unpin uses an explicit control with accessible labels; quick access is scope-filtered.
- Existing routes, labels, test IDs `nav-*`, `nav-group-*`, and `nav-cat-ops` remain available.

### FR2 — Persistent scope context and impact
- Every admin page shows the active scope name, type, localized role, the role's capability sentence, data boundary and available impact counts (the organization scope includes pending join requests and invitations; the project scope includes its members and pending join requests), plus the scope switch when more than one scope is available.
- Scope counts refresh when the scope changes and are cleared before the new requests settle; failed counts are absent, never zero.
- The account block keeps identity, role, switch-to-user and sign-out; it no longer owns the only scope switch.

### FR3 — Alert triage
- Fault detail shows owner, acknowledgement, silence and escalation state and actions; forbidden or terminal states disable actions.
- Operators can acknowledge, assign/clear owner, silence for a window or clear silence, escalate (optionally reassigning), and mark an incident false positive with a reason.
- Each triage action appends a timeline step and an audit event; a false positive cannot be triaged further.
- Repeated failure signals for a target with an active incident do not create another incident.

### FR4 — Shared page states
- Shared header/state/filter components render the same layout, roles and test ids across migrated pages.
- Completed pages keep their existing content, filters, pagination and action test IDs.

## 4. Page / API surface

| Surface | Change |
| --- | --- |
| Admin shell and scope bar | Task categories, quick access, capability filter, persistent scope context |
| `GET /api/v1/admin/faults` | Incident projection gains owner, acknowledgement, silence, false-positive and escalation fields |
| `POST /api/v1/admin/faults/{incident_id}:acknowledge` | Records the first acknowledgement |
| `POST /api/v1/admin/faults/{incident_id}:assign` | Sets or clears the owner |
| `POST /api/v1/admin/faults/{incident_id}:silence` | Sets or clears a silence window |
| `POST /api/v1/admin/faults/{incident_id}:escalate` | Raises escalation and can reassign |
| `POST /api/v1/admin/faults/{incident_id}:false-positive` | Closes the incident as a false positive |
| Fault list/detail | New alert state columns and triage panel; existing recovery, evidence and export actions unchanged |
| Shared components | `PageHeader`, `PageState`, `FilterBar` |

## 5. Data and compatibility

- `incidents` gains nullable timestamps and string/bool/int columns with empty or zero defaults through AutoMigrate; no backfill is required. Existing incidents render as unassigned, unacknowledged, unsilenced, not escalated and not false positive.
- Existing list filters, statuses, recovery actions, incident steps and audit actions remain unchanged. New step types (`acknowledged`, `assigned`, `silenced`, `unsilenced`, `escalated`, `false_positive`) are additive.
- Generated protobuf/OpenAPI artifacts are produced by the build and not committed. The web API type is extended manually for the new fields.
- Rollback: the web console tolerates unknown fields and missing actions; a previous backend image ignores the new columns, and no destructive migration is required. The new columns may remain.

## 6. Acceptance Criteria

1. Platform navigation renders the six task domains, the old routes/test ids still resolve, and observation entries are no longer mixed into platform settings.
2. Pinned navigation persists across reload and disappears when the entry is not granted by the active scope.
3. An organization owner sees organization settings; both organization owners and organization administrators see their organization's projects and `/admin/budgets`; the platform scope does not render the project budget entry; both organization roles retain their membership and billing entries.
4. Every admin page shows the active scope name, type, localized role, the role's capability sentence, data boundary and available impact counts (the organization scope includes pending join requests and invitations); switching scope updates them.
5. Fault detail exposes acknowledge, assign, silence/clear, escalate and false-positive controls; each action appears in the incident timeline and audit trail.
6. A false-positive incident is closed and rejects further triage; an acknowledgement is idempotent.
7. Two failure signals for a target with an active incident produce one incident; after the incident is resolved/false-positive, a new signal can open a new one.
8. Fault list, fault detail and operations overview use the shared header/state components and retain their existing test ids and actions.
9. `web` builds with paired locales; changed Go packages pass lint, unit tests, coverage and FVT.

## 7. Test matrix

| Area | Test |
| --- | --- |
| Alert service | `services/fault/alert_workflow_test.go`: acknowledge/assign idempotency, silence set/clear and invalid window, escalate, false-positive terminal rule, signal deduplication |
| Alert API/UI | `test/e2e/tests/faultDiagnosis.js`: endpoint chain and fault triage controls |
| Scope/navigation | `web` build, locale parity and console deployment check with platform owner/admin scopes |
| Organization console | `test/e2e/tests/orgAdminConsole.js`: organization workspace, task navigation and pending badges, pinned audit, scope-switch return path, budget attention and shared API keys |
| Shared state | Fault list, fault detail and operations overview regression tests in the existing e2e suites |

## 8. Non-goals and limits

- No on-call rotation scheduler, paging provider integration or rule-based automatic routing. Ownership and escalation are explicit operator actions recorded on the incident.
- No new notification fan-out for triage transitions; the existing notification center behaviour is unchanged.
- No bulk triage, auto-close on silence, or automatic escalation timer.
- No data migration or backfill for incidents created before the new fields existed.
- The added Nightwatch coverage runs against the compose verification stack; live deployment verification used the deployed console and admin APIs.
