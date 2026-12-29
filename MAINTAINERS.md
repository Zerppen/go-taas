# Maintainers

This file is the authoritative roster of Go TaaS community roles, the area each
person owns, and the repository settings that back the rules in
[GOVERNANCE.md](./GOVERNANCE.md). The governance rules themselves live in
`GOVERNANCE.md`; this file records who currently holds each role.

- Chinese version: [MAINTAINERS.zh-cn.md](./MAINTAINERS.zh-cn.md)
- Role definitions and promotion criteria: [GOVERNANCE.md](./GOVERNANCE.md#4-promotion)
- How to request a role:
  [role request template](./.github/ISSUE_TEMPLATE/role_request.yml)

> **Status: bootstrap mode.** The project has fewer than three Maintainers, so
> the founder and the current Maintainers form an interim Steering Committee
> and promotion confirmation requires a simple majority of active Maintainers
> (see `GOVERNANCE.md` §7). The mode ends automatically when the third
> Maintainer is confirmed.

> **Maintainer recruitment.** Areas are many-to-many: a Maintainer may cover
> one or more functional areas, and one functional area may have multiple
> Maintainers. If you are interested, open a pull request that edits this file:
> add your GitHub handle, name, start date, and one or more areas from §6.1 to
> the Maintainers table in §2. The PR is reviewed under `GOVERNANCE.md` §4.

## 1. Steering Committee (interim)

| GitHub | Name | Since | Scope | Notes |
| --- | --- | --- | --- | --- |
| [@sanmuny](https://github.com/sanmuny) | Sen Wang | 2026-10-22 | Whole organization | Founder; interim chair until the first regular election |

Seats: 1 of 3–5 filled. The first regular election is announced within 30 days
of the third Maintainer being confirmed.

## 2. Maintainers

| GitHub | Name | Since | Area(s) |
| --- | --- | --- | --- |
| [@sanmuny](https://github.com/sanmuny) | Sen Wang | 2026-10-22 | All areas (bootstrap) |
| | | | Inference services and runtime |
| | | | Inference image management |
| | | | Model catalog and supply |
| | | | Data-plane gateway and model routing |
| | | | Metering and billing |
| | | | Identity, multi-tenancy, and quota |
| | | | Observability and reliability |
| | | | Web console |
| | | | DevOps and release engineering |
| | | | Developer experience and prompt tooling (optional) |

Areas are many-to-many. List one or more functional areas from §6.1 in the
Area(s) column; an area may have several Maintainers. Rows with blank GitHub,
Name, and Since cells are open area slots awaiting a Maintainer.

## 3. Reviewers

No Reviewers have been confirmed yet. Candidates should read the Reviewer
criteria in `GOVERNANCE.md` §4.2 and open a role request once they have three
merged contributions and five substantive reviews in an area.

## 4. Triagers

No Triagers have been confirmed yet. Triage is the intended first step for new
contributors: it requires no code, only a track record of classifying,
reproducing, or de-duplicating reports.

## 5. Emeritus

No Emeritus members yet. Emeritus entries are permanent and are never removed
from this file.

## 6. Areas and ownership

### 6.1 Functional maintainer areas

The functional areas below are the recruiting units for Maintainers. They are
many-to-many: one Maintainer may cover several areas, and one area may have
several Maintainers. A Maintainer's areas belong in §2.

| Module | Coverage | Suggested team |
| --- | --- | --- |
| Inference services and runtime | infer, runtime, batch, vgpu, accelerator, cluster, Controller | `@go-taas/area-inference` |
| Inference image management | image, pkg/registry, image upload, compatibility matrix, image warmup | `@go-taas/area-image` |
| Model catalog and supply | model, model download/upload, storage backends, transfer, node warmup | `@go-taas/area-model` |
| Data-plane gateway and model routing | wasm/gateway, model-router, routing, provider | `@go-taas/area-dataplane` |
| Metering and billing | metering, billing, optimization | `@go-taas/area-billing` |
| Identity, multi-tenancy, and quota | auth, tenancy, audit, account | `@go-taas/area-identity` |
| Observability and reliability | observability, tracing, resourcemetrics, fault, notification, webhook | `@go-taas/area-observability` |
| Web console | web/, user and admin console with 124 TSX pages or components | `@go-taas/area-web` |
| DevOps and release engineering | deploy/, build/, CI/CD, Makefile, release scripts | `@go-taas/area-devops` |
| Developer experience and prompt tooling (optional) | prompt, evaluation, docs, Playground/Quickstart | `@go-taas/area-devx` |

The suggested team names are targets. Until those teams are created and wired
into `CODEOWNERS`, the path-ownership teams in §6.2 and §7 remain in force.

### 6.2 Path ownership

Areas are the unit of path ownership. Each path area maps to a GitHub team and a
`.github/CODEOWNERS` entry. Until a team exists, the bootstrap owner is
responsible for review in that area.

| Path area | Paths | GitHub team | Bootstrap owner | Status |
| --- | --- | --- | --- | --- |
| Core services | `/services/` | `@go-taas/area-core` | [@sanmuny](https://github.com/sanmuny) | Team to create |
| Shared packages | `/pkg/` | `@go-taas/area-core` | [@sanmuny](https://github.com/sanmuny) | Team to create |
| Controller | `/internal/` | `@go-taas/area-core` | [@sanmuny](https://github.com/sanmuny) | Team to create |
| API contract | `/proto/` | `@go-taas/area-api` | [@sanmuny](https://github.com/sanmuny) | Team to create |
| Web console | `/web/` | `@go-taas/area-web` | [@sanmuny](https://github.com/sanmuny) | Team to create |
| Deployment & CI | `/deploy/`, `/build/`, `/.github/workflows/` | `@go-taas/maintainers`, `@go-taas/steering` | [@sanmuny](https://github.com/sanmuny) | High-risk; two-person rule |
| Tests | `/test/` | `@go-taas/area-test` | [@sanmuny](https://github.com/sanmuny) | Team to create |
| Documentation & site | `/site/docs/`, root `*.md` | `@go-taas/area-docs` | [@sanmuny](https://github.com/sanmuny) | Team to create |

When a path area gains a second stable Maintainer, it becomes a standalone area
team per `GOVERNANCE.md` §12.

## 7. Teams to create

The organization currently has no teams. Create these before relying on
`CODEOWNERS`. The step-by-step procedure (web UI and script), the ruleset
settings, and the day-2 operations are in [GITHUB-TEAMS.md](./GITHUB-TEAMS.md);
`scripts/github/setup-teams.sh plan` prints the current gap:

| Team | Members | Repository permission | Purpose |
| --- | --- | --- | --- |
| `maintainers` | All Maintainers | Maintain | Default `CODEOWNERS` owner; merges in owned areas |
| `steering` | Steering Committee | Admin | Organization settings, releases, high-risk approvals |
| `area-core` | Maintainers of `services/`, `pkg/`, `internal/` | Write | Core service review |
| `area-api` | Maintainers of `proto/` | Write | API contract review |
| `area-web` | Maintainers of `web/` | Write | Console review |
| `area-test` | Maintainers of `test/` | Write | Test and e2e review |
| `area-docs` | Maintainers of `site/docs/` | Write | Documentation review |
| `triagers` | All Triagers | Triage | Backlog management |

Reviewers are added to the area team for their area. Triagers are added to
`triagers` only.

The functional-area team names in §6.1 are targets; create them as part of the
area migration and wire them into `CODEOWNERS`. Until then, the path-ownership
teams above remain the active mapping.

## 8. Review service levels

These are targets, not contracts. They exist so contributors know what to
expect and so maintainers notice when review is stalling.

| Item | Target | Escalation |
| --- | --- | --- |
| New issue first response | 3 business days | Triager, then a Maintainer |
| New pull request first review | 5 business days | Area Maintainer, then `@go-taas/maintainers` |
| Re-review after changes | 3 business days | Area Maintainer |
| Security report acknowledgement | 2 business days | Steering Committee, privately |
| Release-blocking regression | 1 business day | Release manager, then Steering |

If a review target is missed twice in a row for the same area, the Steering
Committee asks the area owner whether the area needs another Maintainer. This is
a capacity signal, never a penalty.

## 9. Repository settings that back the rules

Apply these in GitHub settings (or with `gh api` after confirmation). They are
tracked here because `GOVERNANCE.md` relies on them. The exact commands, including
the ruleset payload and the bootstrap-mode caveat, are in
[GITHUB-TEAMS.md](./GITHUB-TEAMS.md).

- [ ] Create the teams in §7 and grant the permissions listed.
- [ ] Enable branch protection on `main`:
  - [ ] Require a pull request before merging.
  - [ ] Require at least 1 approval.
  - [ ] Require review from Code Owners.
  - [ ] Dismiss stale approvals when new commits are pushed.
  - [ ] Require approval of the most recent reviewable push.
  - [ ] Require linear history.
  - [ ] Block force pushes and deletions.
  - [ ] Do not allow bypassing the above settings (including administrators).
- [ ] Require two-factor authentication for the organization.
- [ ] Restrict who can push to `main` to the `maintainers` team.
- [ ] Restrict who can create releases and tags to `maintainers` and `steering`.
- [ ] Limit Actions to the workflows in `.github/workflows/` and require approval
      for first-time contributors.
- [ ] Enable secret scanning and Dependabot alerts.
- [ ] Confirm Discussions categories match the functional areas in §6.1.
- [ ] Keep the `good first issue` and `help wanted` labels available for
      newcomer routing.

## 10. Changing this file

`MAINTAINERS.md` is a high-risk path under `GOVERNANCE.md` §6: changes need two
approvals, one of which is not the author. A promotion also updates the roster
and the GitHub team membership in the same change set.
