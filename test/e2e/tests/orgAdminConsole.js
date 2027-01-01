// Copyright 2025 The go-taas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Organization administrator console e2e suite, run against the compose
// stack gateway. Covers the organization-facing design in
// docs/design/org-admin-console.md: the organization workspace as the default
// landing page, task navigation with pending-work badges, organization-pinned
// audit, persistent role context, path-preserving scope switches, the
// attention filter on project budgets, and shared API keys managed from the
// user console.

const path = require('path');
const { execSync } = require('child_process');
const api = require('../page-objects/api.js');

// setOrgSelection stores the active organization, the language, and the admin
// scope the console reads. Passing an empty scope leaves the scope unset so a
// single-scope administrator is routed to that scope's home.
function setOrgSelection(browser, org, scopeType) {
  browser.execute(function (orgId, scope) {
    localStorage.setItem('go-taas.org-id', orgId);
    localStorage.setItem('go-taas.admin.org-id', orgId);
    localStorage.setItem('go-taas.user.org-id', orgId);
    localStorage.setItem('go-taas.lang', 'en');
    if (scope) {
      localStorage.setItem(
        'go-taas.admin.scope',
        JSON.stringify({ scopeType: scope, organizationId: orgId, projectId: '' }),
      );
    } else {
      localStorage.removeItem('go-taas.admin.scope');
    }
  }, [org, scopeType || '']);
}

// seedProjectSpend writes settled charge records directly into PostgreSQL; the
// compose stack has no inference pipeline to produce project spend. See
// test/e2e/seed/budgets/seed_budgets.go.
function seedProjectSpend(browser, org, spends) {
  const repoRoot = path.resolve(__dirname, '..', '..', '..');
  const spendArgs = spends
    .map((item) => `-spend '${item.projectId}:${item.amount}'`)
    .join(' ');
  const cmd = [
    'docker run --rm --network go-taas_default',
    '-e GOPROXY=https://goproxy.cn,direct',
    '-v go-taas-go-mod-cache:/go/pkg/mod',
    '-v go-taas-go-build-cache:/root/.cache/go-build',
    `-v "${repoRoot}":/app:ro`,
    '-w /app/test/e2e/seed/budgets',
    'golang:1.26-alpine',
    `sh -c "go run seed_budgets.go -dsn 'postgres://taas:taas@postgres:5432/taas?sslmode=disable' -org '${org}' ${spendArgs}"`,
  ].join(' ');
  try {
    execSync(cmd, { stdio: 'pipe', timeout: 120000 });
  } catch (e) {
    browser.assert.fail(`seedProjectSpend failed: ${e.message}`);
  }
}

module.exports = {
  '@tags': ['org-admin-console'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    browser.globals.orgA = `org-e2e-orgadmin-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.ensureOrg(browser, browser.globals.orgA);
    api.seedSession(browser, 'admin', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC1: organization-only administrator lands on the organization workspace': function (browser) {
    // An organization administrator without the platform role has exactly one
    // admin scope, so /admin routes onward to that scope's workspace.
    api.seedSession(browser, 'admin', browser.globals.orgA, 'admin');
    setOrgSelection(browser, browser.globals.orgA, '');
    browser.url(browser.globals.baseUrl + '/admin');

    browser.waitForElementPresent('[data-testid="org-home-page"]', 20000, 'organization workspace');
    browser.assert.urlContains('/admin/org-home', 'AC1: /admin lands on the organization workspace');

    // The workspace answers "what needs attention" from existing scoped APIs.
    browser.waitForElementPresent('[data-testid="org-home-summary"]', 15000, 'summary cards');
    browser.waitForElementPresent('[data-testid="org-home-budget"]', 15000, 'budget panel');
    browser.waitForElementPresent('[data-testid="org-home-shortcuts"]', 15000, 'governance shortcuts');

    // Task navigation groups the organization's work.
    for (const group of ['workbench', 'access', 'projects', 'governance']) {
      browser.waitForElementPresent(
        `[data-testid="nav-group-nav.group.${group}"]`,
        10000,
        `AC1: navigation group ${group}`,
      );
    }
    for (const item of [
      'nav-org-home',
      'nav-members',
      'nav-invitations',
      'nav-join-requests',
      'nav-user-quotas',
      'nav-projects',
      'nav-audit-logs',
    ]) {
      browser.waitForElementPresent(`[data-testid="${item}"]`, 10000, `AC1: nav item ${item}`);
    }

    // Organization settings stay with the unique owner.
    browser.assert.not.elementPresent(
      '[data-testid="nav-org-settings"]',
      'AC1: an organization administrator does not see owner settings',
    );
  },

  'AC2: the scope bar names the role and the data boundary': function (browser) {
    api.seedSession(browser, 'admin', browser.globals.orgA, 'admin');
    setOrgSelection(browser, browser.globals.orgA, 'organization');
    browser.url(browser.globals.baseUrl + '/admin/org-home');

    browser.waitForElementPresent('[data-testid="scope-context-bar"]', 15000, 'scope context bar');
    browser.waitForElementPresent('[data-testid="org-home-page"]', 15000, 'organization workspace');
    browser.assert.containsText(
      '[data-testid="scope-context-role"]',
      'Admin',
      'AC2: the role is localized through the state enum',
    );
    browser.assert.containsText(
      '[data-testid="scope-context-capabilities"]',
      'Organization administrator',
      'AC2: the bar explains what the role may do',
    );
    browser.assert.containsText(
      '[data-testid="scope-context-boundary"]',
      'this organization',
      'AC2: the bar states the organization data boundary',
    );
  },

  'AC3: pending join requests and invitations appear in counts and badges': function (browser) {
    const org = browser.globals.orgA;

    // One pending invitation, created by the organization administrator.
    api.request(browser, {
      method: 'POST',
      path: `/api/v1/admin/tenancy/organizations/${org}/invitations`,
      org,
      sessionRealm: 'admin',
      body: { email: `orgadmin-${browser.globals.runId}-${browser.globals.testSeq}@example.com`, role: 'member' },
    }, (res) => {
      api.assertOk(browser, res, 'AC3: create pending invitation');
    });

    // One pending join request, submitted by a user who is not a member yet.
    api.seedSession(browser, 'user', org, '', null, { noMember: true });
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/tenancy/join-requests',
      org,
      sessionRealm: 'user',
      body: { targetType: 'organization', targetId: org },
    }, (res) => {
      api.assertOk(browser, res, 'AC3: create pending join request');
    });

    setOrgSelection(browser, org, 'organization');
    browser.url(browser.globals.baseUrl + '/admin/org-home');
    browser.waitForElementPresent('[data-testid="org-home-page"]', 20000, 'organization workspace');

    browser.waitForElementPresent(
      '[data-testid="scope-count-pending-invitations"]',
      15000,
      'AC3: pending invitation count',
    );
    browser.assert.containsText(
      '[data-testid="scope-count-pending-invitations"]',
      '1',
      'AC3: one pending invitation is reported',
    );
    browser.waitForElementPresent(
      '[data-testid="scope-count-pending-join-requests"]',
      15000,
      'AC3: pending join request count',
    );
    browser.assert.containsText(
      '[data-testid="scope-count-pending-join-requests"]',
      '1',
      'AC3: one pending join request is reported',
    );

    browser.waitForElementPresent(
      '[data-testid="nav-invitations-badge"]',
      15000,
      'AC3: invitation navigation badge',
    );
    browser.assert.containsText('[data-testid="nav-invitations-badge"]', '1', 'AC3: invitation badge count');
    browser.waitForElementPresent(
      '[data-testid="nav-join-requests-badge"]',
      15000,
      'AC3: join request navigation badge',
    );
    browser.assert.containsText(
      '[data-testid="nav-join-requests-badge"]',
      '1',
      'AC3: join request badge count',
    );
  },

  'AC4: organization audit pins the current organization': function (browser) {
    api.seedSession(browser, 'admin', browser.globals.orgA, 'admin');
    setOrgSelection(browser, browser.globals.orgA, '');
    browser.url(browser.globals.baseUrl + '/admin/audit-logs');

    browser.waitForElementPresent('[data-testid="audit-filters"]', 20000, 'audit filters');
    browser.waitForElementPresent(
      '[data-testid="audit-org-fixed"]',
      15000,
      'AC4: the audit view fixes the organization',
    );
    browser.assert.not.elementPresent(
      '[data-testid="audit-org-filter"]',
      'AC4: no cross-organization selector in an organization scope',
    );
  },

  'AC5: switching scope preserves the current page and query': function (browser) {
    const org = browser.globals.orgA;
    setOrgSelection(browser, org, 'organization');
    browser.url(browser.globals.baseUrl + '/admin/audit-logs?action=login');

    browser.waitForElementPresent('[data-testid="audit-filters"]', 20000, 'audit page');
    browser.waitForElementPresent('[data-testid="admin-scope-switch"]', 15000, 'scope switch');

    browser.click('[data-testid="admin-scope-switch"]');
    browser.waitForElementPresent('[data-testid="admin-scope-list"]', 15000, 'scope chooser');
    browser.click('[data-testid="admin-scope-platform"]');

    // The audit log exists in both scopes, so the switch returns to it with
    // the filter still applied instead of dropping to the platform home.
    browser.waitForElementPresent('[data-testid="audit-filters"]', 20000, 'audit page after switch');
    browser.assert.urlContains('/admin/audit-logs', 'AC5: path preserved');
    browser.assert.urlContains('action=login', 'AC5: query preserved');
    browser.waitForElementPresent('[data-testid="scope-context-role"]', 10000, 'scope role');
    browser.assert.containsText(
      '[data-testid="scope-context-role"]',
      'Platform admin',
      'AC5: the active scope changed to platform',
    );
  },

  'AC6: command palette finds organization tasks by keyword': function (browser) {
    api.seedSession(browser, 'admin', browser.globals.orgA, 'admin');
    setOrgSelection(browser, browser.globals.orgA, 'organization');
    browser.url(browser.globals.baseUrl + '/admin/org-home');

    browser.waitForElementPresent('[data-testid="admin-command-open"]', 15000, 'command button');
    browser.click('[data-testid="admin-command-open"]');
    browser.waitForElementPresent('[data-testid="command-palette"]', 10000, 'command palette');
    browser.setValue('[data-testid="command-palette-input"]', 'governance');
    browser.waitForElementPresent(
      '[data-testid="command-item-nav-audit-logs"]',
      10000,
      'AC6: audit is found through its task keyword',
    );
    browser.click('[data-testid="command-item-nav-audit-logs"]');
    browser.waitForElementPresent('[data-testid="audit-filters"]', 15000, 'audit page');
  },

  'AC7: budgets flag over-budget and near-limit projects and can filter to them': function (browser) {
    const org = browser.globals.orgA;
    const suffix = `${browser.globals.runId}-${browser.globals.testSeq}`;
    const over = `proj-over-${suffix}`;
    const near = `proj-near-${suffix}`;
    const safe = `proj-safe-${suffix}`;

    // Three projects: one over its budget, one at 85% of it, one untouched.
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/tenancy/projects',
      org,
      sessionRealm: 'admin',
      body: { organizationId: org, projectId: over, displayName: 'Over budget project' },
    }, (res) => api.assertOk(browser, res, 'AC7: create over-budget project'));
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/tenancy/projects',
      org,
      sessionRealm: 'admin',
      body: { organizationId: org, projectId: near, displayName: 'Near limit project' },
    }, (res) => api.assertOk(browser, res, 'AC7: create near-limit project'));
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/tenancy/projects',
      org,
      sessionRealm: 'admin',
      body: { organizationId: org, projectId: safe, displayName: 'Within budget project' },
    }, (res) => api.assertOk(browser, res, 'AC7: create within-budget project'));

    for (const project of [over, near, safe]) {
      api.request(browser, {
        method: 'PATCH',
        path: `/api/v1/admin/tenancy/projects/${project}/quota`,
        org,
        sessionRealm: 'admin',
        body: { monthlySpendLimitCents: 1000 },
      }, (res) => api.assertOk(browser, res, `AC7: set budget for ${project}`));
    }

    seedProjectSpend(browser, org, [
      { projectId: over, amount: 12.0 },
      { projectId: near, amount: 8.5 },
    ]);

    setOrgSelection(browser, org, 'organization');
    browser.url(browser.globals.baseUrl + '/admin/budgets');

    browser.waitForElementPresent(`[data-testid="budget-row-${over}"]`, 25000, 'over-budget row');
    browser.waitForElementPresent(`[data-testid="budget-row-${near}"]`, 25000, 'near-limit row');
    browser.waitForElementPresent(`[data-testid="budget-row-${safe}"]`, 25000, 'within-budget row');
    browser.waitForElementPresent(`[data-testid="budget-over-${over}"]`, 15000, 'over-budget badge');
    browser.waitForElementPresent(`[data-testid="budget-near-${near}"]`, 15000, 'near-limit badge');
    browser.assert.not.elementPresent(
      `[data-testid="budget-over-${safe}"]`,
      'AC7: a within-budget project carries no over badge',
    );

    browser.click('[data-testid="budgets-attention-toggle"]');
    browser.waitForElementPresent('[data-testid="budgets-attention-banner"]', 15000, 'attention banner');
    browser.waitForElementPresent(`[data-testid="budget-row-${over}"]`, 15000, 'over row remains');
    browser.waitForElementPresent(`[data-testid="budget-row-${near}"]`, 15000, 'near row remains');
    browser.assert.not.elementPresent(
      `[data-testid="budget-row-${safe}"]`,
      'AC7: the attention filter hides projects that need no action',
    );
  },

  'AC8: organization administrators create shared keys from the user console': function (browser) {
    const org = browser.globals.orgA;
    const keyName = `shared-${browser.globals.runId}-${browser.globals.testSeq}`;
    // A user-realm session whose organization membership is administrator:
    // shared keys are organization assets managed by an administrator.
    api.seedSession(browser, 'user', org, 'admin', null, { memberRole: 'admin' });
    setOrgSelection(browser, org, '');
    browser.url(browser.globals.baseUrl + '/api-keys');

    browser.waitForElementPresent('[data-testid="api-keys-tab-shared"]', 20000, 'shared key tab');
    browser.click('[data-testid="api-keys-tab-shared"]');
    browser.waitForElementPresent('[data-testid="api-keys-shared-note"]', 10000, 'shared key note');
    browser.waitForElementPresent(
      '[data-testid="create-shared-api-key"]',
      10000,
      'AC8: shared create button in shared scope',
    );

    browser.click('[data-testid="create-shared-api-key"]');
    browser.waitForElementPresent('[data-testid="create-dialog"]', 10000, 'create dialog');
    browser.setValue('[data-testid="key-name-input"]', keyName);
    browser.click('[data-testid="submit-create-key"]');
    browser.waitForElementPresent('[data-testid="created-dialog"]', 15000, 'created shared key');
    browser.waitForElementPresent('[data-testid="secret-display"]', 10000, 'shared key secret');

    // Acknowledge the secret, then confirm the shared key appears in the
    // organization-shared list (not in the caller's personal list).
    browser.click('[data-testid="saved-checkbox"]');
    browser.click('[data-testid="close-created-dialog"]');
    browser.waitForElementPresent('[data-testid="api-keys-table"]', 15000, 'shared key table');
    browser.assert.containsText('[data-testid="api-keys-table"]', keyName, 'AC8: shared key listed');
  },

  'AC9: a plain member cannot create an organization-shared key': function (browser) {
    const org = browser.globals.orgA;
    const keyName = `shared-denied-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.seedSession(browser, 'user', org);
    setOrgSelection(browser, org, '');
    browser.url(browser.globals.baseUrl + '/api-keys');

    browser.waitForElementPresent('[data-testid="api-keys-tab-shared"]', 20000, 'shared key tab');
    browser.click('[data-testid="api-keys-tab-shared"]');
    browser.waitForElementPresent('[data-testid="api-keys-shared-note"]', 10000, 'shared key note');
    browser.click('[data-testid="create-shared-api-key"]');
    browser.waitForElementPresent('[data-testid="create-dialog"]', 10000, 'create dialog');
    browser.setValue('[data-testid="key-name-input"]', keyName);
    browser.click('[data-testid="submit-create-key"]');

    browser.waitForElementPresent(
      '[data-testid="create-dialog"] [data-testid="error-banner"]',
      15000,
      'AC9: permission error in the create dialog',
    );
    browser.assert.containsText(
      '[data-testid="create-dialog"] [data-testid="error-banner"]',
      '10036',
      'AC9: the server rejects a shared key from a member',
    );
  },
};
