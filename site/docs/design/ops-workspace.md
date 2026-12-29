# Operations Workspace — Requirement Analysis and UI/UX Design

| Attribute | Content |
| --- | --- |
| Feature point | Platform-administrator operations workspace: a landing overview, task-grouped navigation, resilient list state, incident handling, configuration safety, and cross-feature operational entry points |
| Document scope | The `/admin/ops` overview, admin navigation grouping and badges, URL-backed list state, incident policy/detail workflows, configuration provenance, missing-permission states, operational cross-links, load-test baseline comparison, command palette, saved local views, batch node quote/export, and runbook/postmortem export |
| Owning modules | `web` admin console (`AdminShell`, `OpsOverviewPage`, operations pages), `audit` for policy change history, `fault`, `cluster`, `accelerator`, `loadtest`, `routing` APIs read through the existing admin gateway |
| Related documents | [Fault Diagnosis and Auto Recovery](./fault-diagnosis-auto-recovery.md) · [Load Testing](./load-testing.md) · [Multi-Cluster Management](./multi-cluster-management.md) · [Accelerator Inventory](./accelerator-inventory.md) · [Compatibility Matrix](./compatibility-matrix.md) · [Console Form Guidelines](./console-form-guidelines.md) |
| Status | Implemented (UI), pending live deployment acceptance |

## 1. Background

Operators previously landed on individual lists, had to learn an ungrouped navigation list, and lost filters on refresh or when sharing a link. Incident recovery actions lacked an explicit impact statement, and configuration changes had no visible provenance. This workspace addresses those review findings without adding a backend aggregation RPC: the overview and navigation badges fan out to existing admin list APIs, and all navigation remains server-authoritative except for definitions of "active" states.

## 2. Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **`/admin/ops` is the admin landing page** and the first Operations navigation entry. Admin realm, surface routes, scope landing, and 404 return all point to it. | One stable overview before choosing a task list. |
| D2 | **Operations navigation is grouped by task**: overview, fault handling, capacity/resources, performance, traffic. Group headers are data-driven (`groupKey`). | A long list reads as tasks rather than a flat inventory. |
| D3 | **Fault policy is a first-class navigation entry** (`/admin/faults/policy`) and `activeNavPath` uses longest-prefix matching so detail routes highlight one entry. | Recovery policy is operationally adjacent to incidents and must be discoverable. |
| D4 | **Cluster "back" returns to Ops Overview**, not a user-realm page. | Removes the wrong-realm return path. |
| D5 | **High-frequency list filters and pagination live in the URL** via `useUrlState`. Search inputs are debounced before writing. Empty values remove parameters; page offset `0` is omitted. | Shareable, refresh-safe, browser back/forward works. |
| D6 | **Overview and badges use client-side fan-out** to `/admin/faults` (three active statuses), `/admin/clusters`, `/admin/accelerators/nodes`, `/admin/load-tests`, and `/admin/vgpu-pools`. | No aggregation RPC exists; a front-end projection avoids backend churn and keeps each list's counts consistent with its own filters. Failures keep the last known badges rather than showing a false zero. |
| D7 | **Operational cross-links** carry context through URL parameters (for example `targetType`, `search`, `cardType`, `name`). Services link to incidents, load tests, capacity/compatibility, vGPU pool, routing policy, and clusters; routing decisions link to groups/models; compatibility and accelerator pages link to each other. | Cross-navigation must land on a filtered list, not a generic one. |
| D8 | **Recovery actions require a confirmation dialog with an explicit impact statement**, including restart, reschedule and override; drain remains confirmation-gated. Incident detail shows duration, impact, target link, and evidence entry points. | Avoid accidental disruptive actions and make evidence collectable in one place. |
| D9 | **Fault policy edits are explicit draft/base state**: checkbox changes only the draft, saving lists the pending differences and writes complete `autoRestart`/`autoReschedule` fields; discard restores the base. Last change time/actor comes from the audit event list and links into filtered audit logs. | Prevents accidental policy changes and explains who last changed recovery behavior. |
| D10 | **A single shared modal `Dialog`** provides `role="dialog"`, `aria-modal`, title association, Escape close, initial focus, focus trap and focus return. | All operations dialogs inherit accessible behaviour. |
| D11 | **Load-test baselines compare against another completed run** selected from the same service, with throughput, p95 latency, token rate and error rate of both runs. | Turn history into a comparison surface without a new backend resource. |
| D12 | **Command palette (Ctrl/Cmd+K)** searches every admin navigation destination and only navigates. **Saved views** persist named filter query strings per page in `localStorage`, omitting page offset. | Faster navigation and repeatable investigations; no new backend model. |
| D13 | **Batch node actions are quote/export tools only**: multi-select, copy names, export CSV, clear. The executor does not expose node cordon/drain APIs, so no destructive batch action is offered and the UI states this. | Do not invent backend operations; deliver the safe operations the read-only inventory supports. |
| D14 | **Runbook and postmortem export are generated client-side** from incident, steps and actions: Markdown runbook with recovery steps and JSON postmortem. | No export API exists for incidents; browser download is sufficient for review handoff. |
| D15 | **Missing platform permission is one shared state**: operations pages detect gateway codes `10036`/`10038` and render `PermissionDenied`, keeping the page title and a route back instead of a raw error. Autoscaling policy, like fault policy, shows its last change from the audit event list and links to filtered audit logs. | Operators see an actionable access message and configuration provenance instead of an ambiguous failure. |

## 3. Requirements

### FR1 — Landing and navigation
- `/admin/ops` renders an overview with stats (active incidents, degraded clusters, degraded accelerator nodes, running load tests, vGPU pools), active incidents, degraded clusters, quick actions, loading/error/stale/last-updated states, and 30-second polling.
- Admin navigation groups operations items and shows counts next to faults, clusters and running load tests; counts appear only when non-zero and refresh every 60 seconds for the platform scope.
- Fault policy is reachable from navigation and from the faults list; clusters return to the overview.

### FR2 — URL-backed lists
- Faults, clusters, accelerators, load tests, compatibility, routing policies/groups, routing decisions, vGPU pools and audit logs keep filters and `page.offset` in the query string.
- Search input is debounced; shared links and back/forward restore the same slice. Compatibility selection resets when the result set changes.

### FR3 — Incident workflows
- Fault detail shows duration, impact, target link, evidence (logs, metrics, accelerator, traces, deployment changes, audit) and guards restart/reschedule/override with impact-confirmation dialogs.
- Fault policy supports draft compare, pending-change confirmation, save, discard, last-modifier provenance and audit navigation.
- The default autoscaling policy exposes its last change time/actor from audit events and links to filtered audit logs.
- Operations pages that need a platform role render the shared permission-denied empty state when the gateway rejects the session.

### FR4 — Operations cross-links and load-test baselines
- Service detail links preserve service context into incidents and load tests, plus capacity compatibility, pool, routing policy and clusters.
- Routing decisions open the group and model records.
- Load-test detail can select a baseline run for the same service and shows deltas with improvement/regression labels.

### FR5 — Global assistance and exports
- Cmd/Ctrl+K opens a searchable page palette; Escape closes and focus returns.
- Save view captures the current filter query; applying it navigates to the same page with that query; delete removes it.
- Accelerator nodes support selection, copy names and CSV export; the page notes the read-only API.
- Incident detail exports a Markdown runbook and a JSON postmortem.

## 4. Page / API surface

| Page | Data / actions | API |
| --- | --- | --- |
| `/admin/ops` | overview counts and lists | `GET /api/v1/admin/status`, `GET /api/v1/admin/faults?status=…`, `GET /api/v1/admin/clusters`, `GET /api/v1/admin/accelerators/nodes?health=degraded`, `GET /api/v1/admin/load-tests?status=running`, `GET /api/v1/admin/vgpu-pools` |
| Fault policy | policy, save, audit provenance | `GET/PATCH /api/v1/admin/faults/policy`, `GET /api/v1/admin/audit/events?resourceType=fault_policy` |
| Autoscaling policy | default policy, save, audit provenance | `GET/PUT /api/v1/admin/autoscaling/policy`, `GET /api/v1/admin/audit/events?resourceType=autoscaling_policy` |
| Fault detail | incident, evidence, actions, export | `GET /api/v1/admin/faults/{id}`, `POST /api/v1/admin/faults/{id}:recover`, `POST /api/v1/admin/faults/{id}:override` |
| Load-test detail | run, baseline comparison | `GET /api/v1/admin/load-tests/{id}`, `GET /api/v1/admin/load-tests?service_id=…&status=completed` |
| Audit logs | filtered events | `GET /api/v1/admin/audit/events?...` |
| Accelerators | inventory, selection, export | `GET /api/v1/admin/accelerators/nodes`, `GET /api/v1/admin/accelerators/card-types` |

No backend aggregate, saved-view, node-mutation or incident-export endpoint is introduced.

## 5. Acceptance Criteria

1. `/admin/ops` is the admin landing page and renders overview sections with loading, error, stale and last-updated states.
2. Operations navigation groups items, includes Fault Recovery Policy, and highlights exactly one item for `/admin/faults` and `/admin/faults/policy`.
3. Cluster back and 404 return to `/admin/ops`.
4. Faults, clusters, accelerators and load tests restore filters from the URL after reload and support back/forward; pagination updates the URL.
5. Fault detail shows duration/impact and evidence links; restart, reschedule and override show confirmation dialogs with impact text.
6. Fault policy changes stay dirty until save; save shows the pending difference; discard restores the base; last caller/time and audit link come from audit events.
7. Navigation badges show non-zero active incident, degraded cluster and running load-test counts only for platform scope; failed polls do not clear the last count.
8. Accessibility: every operations modal exposes a labelled modal dialog, closes with Escape, traps focus and restores focus.
9. Service detail exposes contextual links to incidents, load tests, capacity, pool, routing and clusters.
10. Load-test detail compares against a selected completed baseline with change labels.
11. Audit logs accept `resourceType` (and other filters) from the URL and return filtered events.
12. Cmd/Ctrl+K opens a command palette that filters navigation and navigates with Enter; Escape closes.
13. Saved views save/apply/delete a page query with page offset removed.
14. Accelerator batch selection copies names and exports CSV; no destructive node action is shown.
15. Incident detail downloads a runbook Markdown and postmortem JSON containing incident, steps and actions.

## 6. Testing and Verification

- Static: `cd web && npm run check:locales && npm run build`.
- Repository acceptance: `make lint ut fvt`.
- E2E suite: `test/e2e/tests/opsWorkspace.js`, tag `ops-workspace`, script `test:ops-workspace`; runnable only against a deployed console with seeded platform-admin data.
- Live deployment acceptance is blocked when the target cluster has no `taas` deployment/release; that must be reported rather than inferred.

## 7. Non-goals

Backend aggregation RPC; server-side saved views; cluster/node drain or cordon APIs; incident runbook persistence server-side; tenant-facing exposure of operations data; real-time websocket updates.
