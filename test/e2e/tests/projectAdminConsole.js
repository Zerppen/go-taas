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

// Project administrator console e2e suite, run against the compose stack
// gateway. Covers the project-facing design in
// docs/design/project-admin-console.md: the project workspace as the default
// landing page, task-grouped navigation, pending project join requests in the
// navigation badge and scope bar, the project budget page with its near-limit
// warning and edit dialog, keyword search, the optimization entry, and the
// boundary that keeps organization assets out of the project console.
//
// Every project administrator session in this suite has organization role
// `member`: a project administrator need not be an organization administrator,
// and the console must still open for them.

const path = require('path');
const { execSync } = require('child_process');
const api = require('../page-objects/api.js');

// setProjectSelection stores the active organization, the language, and the
// project admin scope the console reads.
function setProjectSelection(browser, org, projectId) {
  browser.execute(function (orgId, project) {
    localStorage.setItem('go-taas.org-id', orgId);
    localStorage.setItem('go-taas.admin.org-id', orgId);
    localStorage.setItem('go-taas.user.org-id', orgId);
    localStorage.setItem('go-taas.lang', 'en');
    localStorage.setItem(
      'go-taas.admin.scope',
      JSON.stringify({scopeType: 'project', organizationId: orgId, projectId: project}),
    );
  }, [org, projectId]);
}

// createProject creates a project with the platform-backed admin session
// seeded in beforeEach.
function createProject(browser, org, projectId, displayName) {
  api.request(browser, {
    method: 'POST',
    path: '/api/v1/admin/tenancy/projects',
    org,
    sessionRealm: 'admin',
    body: {organizationId: org, projectId, displayName},
  }, (res) => {
    api.assertOk(browser, res, `create project ${projectId}`);
  });
}

// seedProjectAdmin gives the admin-realm account organization role `member`
// and project role `admin`, the pure project-administrator case.
function seedProjectAdmin(browser, org, projectId) {
  api.seedSession(browser, 'admin', org, 'member', null, {
    project: projectId,
    projectRole: 'admin',
    memberRole: 'member',
  });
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
    execSync(cmd, {stdio: 'pipe', timeout: 120000});
  } catch (e) {
    browser.assert.fail(`seedProjectSpend failed: ${e.message}`);
  }
}

module.exports = {
  '@tags': ['project-admin-console'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    browser.globals.orgA = `org-e2e-projectadmin-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.ensureOrg(browser, browser.globals.orgA);
    api.seedSession(browser, 'admin', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC1: a project-only administrator lands on the project workspace with task navigation': function (browser) {
    const org = browser.globals.orgA;
    const project = `proj-home-${browser.globals.runId}-${browser.globals.testSeq}`;
    createProject(browser, org, project, 'Project Home');
    seedProjectAdmin(browser, org, project);
    setProjectSelection(browser, org, project);
    browser.url(browser.globals.baseUrl + '/admin');

    browser.waitForElementPresent('[data-testid="project-home-page"]', 20000, 'project workspace');
    browser.assert.urlContains('/admin/project-home', 'AC1: /admin lands on the project workspace');

    // The workspace answers "what needs attention" from project-scoped APIs.
    browser.waitForElementPresent('[data-testid="project-home-summary"]', 15000, 'summary cards');
    browser.waitForElementPresent('[data-testid="project-home-budget"]', 15000, 'budget panel');
    browser.waitForElementPresent('[data-testid="project-home-shortcuts"]', 15000, 'shortcuts');
    browser.waitForElementPresent(
      '[data-testid="project-home-count-members"]',
      15000,
      'member count card',
    );

    // Project navigation groups the workbench, access and cost work.
    for (const group of ['workbench', 'access', 'cost']) {
      browser.waitForElementPresent(
        `[data-testid="nav-group-nav.group.${group}"]`,
        10000,
        `AC1: navigation group ${group}`,
      );
    }
    for (const item of [
      'nav-project-home',
      'nav-project-members',
      'nav-join-requests',
      'nav-project-quota',
      'nav-optimization',
    ]) {
      browser.waitForElementPresent(`[data-testid="${item}"]`, 10000, `AC1: nav item ${item}`);
    }

    // Organization-only entries never leak into the project console.
    browser.assert.not.elementPresent(
      '[data-testid="nav-projects"]',
      'AC1: the organization project registry is not in the project console',
    );
    browser.assert.not.elementPresent(
      '[data-testid="nav-members"]',
      'AC1: the organization roster is not in the project console',
    );

    // The scope bar names the role, its capabilities and the data boundary.
    browser.waitForElementPresent('[data-testid="scope-context-bar"]', 15000, 'scope context bar');
    browser.assert.containsText(
      '[data-testid="scope-context-role"]',
      'Admin',
      'AC1: the project role is shown',
    );
    browser.assert.containsText(
      '[data-testid="scope-context-capabilities"]',
      'Project administrator',
      'AC1: the bar explains what the project role may do',
    );
    browser.assert.containsText(
      '[data-testid="scope-context-boundary"]',
      'Only data owned by project',
      'AC1: the bar states the project data boundary',
    );
    browser.assert.containsText(
      '[data-testid="scope-context-boundary"]',
      project,
      'AC1: the boundary names the active project',
    );
  },

  'AC2: pending project join requests appear in the workspace, scope bar and badge': function (browser) {
    const org = browser.globals.orgA;
    const project = `proj-join-${browser.globals.runId}-${browser.globals.testSeq}`;
    createProject(browser, org, project, 'Join Requests Project');

    // An organization member who is not yet in the project asks to join it.
    api.seedSession(browser, 'user', org, '', null, {memberRole: 'member'});
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/tenancy/join-requests',
      org,
      sessionRealm: 'user',
      body: {targetType: 'project', targetId: project},
    }, (res) => {
      api.assertOk(browser, res, 'AC2: create pending project join request');
    });

    seedProjectAdmin(browser, org, project);
    setProjectSelection(browser, org, project);
    browser.url(browser.globals.baseUrl + '/admin/project-home');
    browser.waitForElementPresent('[data-testid="project-home-page"]', 20000, 'project workspace');

    browser.waitForElementPresent(
      '[data-testid="project-home-count-join-requests"]',
      15000,
      'AC2: pending join request card',
    );
    browser.assert.containsText(
      '[data-testid="project-home-count-join-requests"]',
      '1',
      'AC2: one pending project join request is reported',
    );

    browser.waitForElementPresent(
      '[data-testid="scope-count-pending-join-requests"]',
      15000,
      'AC2: pending join request scope count',
    );
    browser.assert.containsText(
      '[data-testid="scope-count-pending-join-requests"]',
      '1',
      'AC2: the scope bar reports the pending request',
    );

    browser.waitForElementPresent(
      '[data-testid="nav-join-requests-badge"]',
      15000,
      'AC2: join request navigation badge',
    );
    browser.assert.containsText(
      '[data-testid="nav-join-requests-badge"]',
      '1',
      'AC2: the navigation badge reports the pending request',
    );
  },

  'AC3: project budget flags a near-limit spend and edits the limit': function (browser) {
    const org = browser.globals.orgA;
    const project = `proj-budget-${browser.globals.runId}-${browser.globals.testSeq}`;
    createProject(browser, org, project, 'Budget Project');

    // A 10.00 monthly cap with 8.50 spent is 85% used: near, not over.
    api.request(browser, {
      method: 'PATCH',
      path: `/api/v1/admin/tenancy/projects/${project}/quota`,
      org,
      sessionRealm: 'admin',
      body: {monthlySpendLimitCents: 1000, maxConcurrentRequests: 4},
    }, (res) => {
      api.assertOk(browser, res, 'AC3: set project budget');
    });
    seedProjectSpend(browser, org, [{projectId: project, amount: 8.5}]);

    seedProjectAdmin(browser, org, project);
    setProjectSelection(browser, org, project);
    browser.url(browser.globals.baseUrl + '/admin/project-quota');

    browser.waitForElementPresent('[data-testid="project-quota-page"]', 20000, 'project budget page');
    browser.waitForElementPresent('[data-testid="project-quota-near"]', 20000, 'near-limit warning');
    browser.assert.containsText(
      '[data-testid="project-quota-near"]',
      '85%',
      'AC3: the warning reports the spent percentage',
    );
    browser.assert.containsText(
      '[data-testid="project-quota-limit"]',
      '10.00',
      'AC3: the monthly limit is shown',
    );
    browser.assert.containsText(
      '[data-testid="project-quota-spent"]',
      '8.50',
      'AC3: the spent amount is shown',
    );
    browser.assert.containsText(
      '[data-testid="project-quota-remaining"]',
      '1.50',
      'AC3: the remaining amount is shown',
    );
    browser.waitForElementPresent(
      '[data-testid="project-quota-limit-concurrent"]',
      10000,
      'AC3: runtime limits are shown',
    );
    browser.assert.containsText(
      '[data-testid="project-quota-limit-concurrent"]',
      '4',
      'AC3: the runtime limit value is shown',
    );

    // Raise the cap to 20.00: the warning clears and the page refreshes.
    browser.click('[data-testid="project-quota-edit"]');
    browser.waitForElementPresent('[data-testid="project-quota-dialog"]', 10000, 'edit dialog');
    browser.waitForElementPresent('[data-testid="quota-spend"]', 10000, 'spend input');
    browser.clearValue('[data-testid="quota-spend"]');
    browser.setValue('[data-testid="quota-spend"]', '2000');
    browser.click('[data-testid="quota-save"]');
    browser.waitForElementNotPresent('[data-testid="project-quota-dialog"]', 15000, 'dialog closes');
    browser.waitForElementNotPresent(
      '[data-testid="project-quota-near"]',
      15000,
      'AC3: the near-limit warning clears after raising the limit',
    );
    browser.assert.containsText(
      '[data-testid="project-quota-limit"]',
      '20.00',
      'AC3: the saved limit is shown',
    );
  },

  'AC4: command palette finds project cost tasks by keyword': function (browser) {
    const org = browser.globals.orgA;
    const project = `proj-cmd-${browser.globals.runId}-${browser.globals.testSeq}`;
    createProject(browser, org, project, 'Command Project');
    seedProjectAdmin(browser, org, project);
    setProjectSelection(browser, org, project);
    browser.url(browser.globals.baseUrl + '/admin/project-home');

    browser.waitForElementPresent('[data-testid="project-home-page"]', 20000, 'project workspace');
    browser.click('[data-testid="admin-command-open"]');
    browser.waitForElementPresent('[data-testid="command-palette"]', 10000, 'command palette');
    browser.setValue('[data-testid="command-palette-input"]', 'spend');
    browser.waitForElementPresent(
      '[data-testid="command-item-nav-project-quota"]',
      10000,
      'AC4: the budget page is found through its task keyword',
    );
    browser.click('[data-testid="command-item-nav-project-quota"]');
    browser.waitForElementPresent('[data-testid="project-quota-page"]', 15000, 'project budget page');
    browser.assert.urlContains('/admin/project-quota', 'AC4: command palette navigates to the budget');
  },

  'AC5: the optimization entry opens the project optimization surface': function (browser) {
    const org = browser.globals.orgA;
    const project = `proj-opt-${browser.globals.runId}-${browser.globals.testSeq}`;
    createProject(browser, org, project, 'Optimization Project');
    seedProjectAdmin(browser, org, project);
    setProjectSelection(browser, org, project);
    browser.url(browser.globals.baseUrl + '/admin/project-home');

    browser.waitForElementPresent('[data-testid="project-home-page"]', 20000, 'project workspace');
    browser.waitForElementPresent(
      '[data-testid="project-home-open-optimization"]',
      15000,
      'AC5: optimization entry',
    );
    browser.click('[data-testid="project-home-open-optimization"]');
    browser.waitForElementPresent(
      '[data-testid="optimization-filter-bar"]',
      20000,
      'AC5: optimization page',
    );
    browser.assert.urlContains('/admin/optimization', 'AC5: optimization navigation');
    browser.assert.not.elementPresent(
      '[data-testid="optimization-permission-denied"]',
      'AC5: a project administrator may read project optimization',
    );
  },
};
