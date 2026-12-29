# Console Usage/Billing Consolidation — Design

| Attribute | Content |
| --- | --- |
| Scope | Platform-admin console cleanup, usage-statistics table pagination and filter layout, cost-optimization scoping by console level, and default billing mode for new organizations |
| Related documents | [Cost Analytics Dashboard](./cost-analytics-dashboard.md) · [Cost Optimization Recommendations](./cost-optimization-recommendations.md) · [Usage Dashboard](./usage-dashboard.md) · [Balance and Quota](./balance-quota.md) · [Multi-tenancy](./multi-tenancy.md) · [Platform Display Preferences](../architecture/platform-display-preferences.md) |
| Status | Implemented |

## 1. Requirements

1. Remove the platform-admin **Cost** page and its drill-down; the platform usage page is the remaining cost/usage analysis surface.
2. Paginate the usage breakdown table (20 rows per page, controls below the table).
3. Move the organization/project/user/model dimension selector beside the time-range control; style the cost/Token/request metric switcher with the same segmented-pill look as the time range.
4. Rename the console label **Usage** to **Usage statistics** on both consoles.
5. Remove cost optimization from the platform console. Expose it in the organization console, project console and end-user console, each analyzing only its own level:
   - organization admin: organization-level, key-level and service-level rows of that organization;
   - project admin: project-level rows and key-level rows attributed to that project;
   - end user: user-level rows and key-level rows owned by that user.
6. Creating an organization opens its billing account automatically in the platform default billing mode. The default is configurable in the platform module.

## 2. Usage and cost pages

- `/admin/cost` and `/admin/cost/:dimension/:value` and their navigation entry are removed. The admin cost RPCs remain for API compatibility, but no console page calls them. The tenant `/cost` page remains.
- `/admin/usage` keeps the fleet reporting view over `charge_records`: range pills (1 day–1 year), dimension pills (organization/project/user/model) next to the range, four KPI tiles, a trend with cost/tokens/requests, Top-5 and the breakdown table. The breakdown is paged client-side at 20 rows; the rows are informational and no longer link to a cost detail page.
- Both the dimension selector and the metric switcher use the same segmented-pill class as the range presets (`usage-range-pills` / `usage-range-pill`).
- The navigation label `nav.usage` and the page titles use the "Usage statistics" wording in both locales.

Acceptance: the platform navigation has no Cost entry; `/admin/cost` renders the not-found page; the usage table shows pagination when there are more than 20 rows and changing the filter resets to page one; the dimension control is inside the range bar; metric and range buttons share the pill style.

## 3. Cost optimization scoping

The engine now emits three model rollups (organization, project, user) for the model rules (R1/R4), attributes key-level rows (R2) to the key's project/owner, and keeps service-level rows (R3) at organization scope. Every recommendation row stores `scope`, `project_id` and `owner_user_id`.

- Admin RPCs resolve the organization from the session (header fallback for transitional sessions). `project_id` on the admin requests selects project scope; otherwise the view is the caller's organization. A platform-only session with no organization is rejected.
- Organization scope: rows with scope organization/key/service (legacy empty scope is treated as organization), including R3.
- Project scope: requires project-admin role (or organization admin/owner) and ownership of the project by the active organization; rows with scope project/key attributed to the project, excluding R3.
- User surface: rows with scope user/key attributed to the caller's user id, excluding R3. Foreign org/user ids return 13201.
- Dismissal state is keyed by surface: admin (organization), project (new `project` surface) and user.
- The platform navigation no longer contains Optimization. Organization and project navigation show it; the platform-only session opening the page receives a permission-denied state.
- The engine migration backfills `scope` for rows written before this change; the next engine pass rewrites the snapshot with the new attribution.

Acceptance: organization admins see only their organization's rows; project admins see only the project's rows and cannot read another project's row; users see only their own rows; a project dismissal does not affect the organization surface; the platform nav has no optimization entry.

## 4. Default billing mode for new organizations

- `platform_settings` gains `default_billing_mode` (`prepaid` or `postpaid`, default `prepaid`).
- New admin RPCs: `GetPlatformBillingSettings` and `UpdatePlatformBillingSettings` under `/api/v1/admin/platform-billing-settings`. Validation accepts only the two modes; other values return 12905 and write nothing. The update is audited as `platform.billing_settings_changed`.
- A new platform console page **Billing settings** (Platform category) edits the mode and shows the settlement currency, with an inline **Change settlement currency** link to `/admin/display-settings`. The settlement-currency block is separated from the Save action so the two do not read as one control.
- Organization creation and billing-account provisioning run in one transaction. The account is created in the configured mode with the block overdraw policy, the settlement currency and an opening cycle; an existing account makes provisioning a no-op. A provisioning failure rolls the organization back.

Acceptance: changing the default to postpaid and creating an organization produces a postpaid account; with the default prepaid the account is prepaid; the platform setting page survives gateway/display saves; a failed provisioning leaves no organization row.

## 5. Data and compatibility

- New columns are added by GORM AutoMigrate with defaults (`optimization_recommendations.scope/project_id/owner_user_id`, `platform_settings.default_billing_mode`). The optimization migration backfills the level for existing rows.
- Optimization proto requests only add fields; no field is removed. Existing admin cost APIs remain.
- No Helm or environment configuration change is required.

## 6. Testing

- Unit tests: runtime billing settings round-trip/validation/audit; billing account provisioning for both modes and idempotency; organization transaction rollback; optimization scope queries, project/user views and surfaces; engine level rollups.
- FVT: optimization admin/user surfaces with attributed fixtures; existing FVT suites remain green.
- E2E suites are updated for the removed admin cost page, the new filter placement/pagination and the org/project optimization scopes.
