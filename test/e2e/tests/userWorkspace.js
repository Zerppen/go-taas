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

// End-user console workspace e2e suite, run against the compose stack
// gateway. Covers the end-user workspace as the default landing page, the
// pending-join-request count in the workspace and the navigation badge, the
// command palette, the grouped account navigation, and the no-organization
// onboarding state.

const api = require('../page-objects/api.js');

// uniqueUser returns a UUID-shaped user id for one test, so a pending join
// request or API key created here cannot collide with another test or another
// suite's deterministic seeded user.
function uniqueUser(browser) {
  const tail = `${browser.globals.runId}${browser.globals.testSeq}`.padStart(12, '0').slice(-12);
  return `33333333-4444-4444-4444-${tail}`;
}

function setUserSelection(browser, org) {
  browser.execute(function (orgId) {
    localStorage.setItem('go-taas.org-id', orgId);
    localStorage.setItem('go-taas.user.org-id', orgId);
    localStorage.setItem('go-taas.lang', 'en');
  }, [org]);
}

module.exports = {
  '@tags': ['user-workspace'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    browser.globals.orgA = `org-e2e-userws-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.ensureOrg(browser, browser.globals.orgA);
    // Admin session for creating the organization's projects in the cases
    // that need one; cases that act as the end user seed the user realm too.
    api.seedSession(browser, 'admin', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC1: the user console opens on the workspace with grouped account navigation': function (browser) {
    const org = browser.globals.orgA;
    api.seedSession(browser, 'user', org, 'member');
    setUserSelection(browser, org);

    // The realm landing page is the workspace, not the usage report.
    browser.url(browser.globals.baseUrl + '/');
    browser.waitForElementPresent('[data-testid="user-home-page"]', 20000, 'AC1: workspace');
    browser.assert.urlContains('/home', 'AC1: / redirects to /home');

    browser.waitForElementPresent('[data-testid="user-home-summary"]', 15000, 'AC1: summary cards');
    browser.waitForElementPresent('[data-testid="user-home-balance"]', 15000, 'AC1: balance card');
    browser.waitForElementPresent('[data-testid="user-home-month-spend"]', 15000, 'AC1: month spend card');
    browser.waitForElementPresent('[data-testid="user-home-pending-requests"]', 15000, 'AC1: pending card');
    browser.waitForElementPresent('[data-testid="user-home-unread"]', 15000, 'AC1: unread card');
    browser.waitForElementPresent('[data-testid="user-home-setup"]', 15000, 'AC1: setup panel');
    browser.waitForElementPresent('[data-testid="user-nav-home"]', 10000, 'AC1: workspace nav entry');

    // The account category groups its ten entries so the sidebar is scannable.
    browser.click('[data-testid="user-nav-cat-account"]');
    browser.waitForElementPresent('[data-testid="user-nav-my-org"]', 10000, 'AC1: account category');
    for (const group of ['organization', 'personal', 'signals']) {
      browser.waitForElementPresent(
        `[data-testid="user-nav-group-nav.group.${group}"]`,
        10000,
        `AC1: account group ${group}`,
      );
    }
    browser.waitForElementPresent('[data-testid="user-nav-my-requests"]', 10000, 'AC1: requests entry');
  },

  'AC2: the command palette finds and opens a destination': function (browser) {
    const org = browser.globals.orgA;
    api.seedSession(browser, 'user', org, 'member');
    setUserSelection(browser, org);

    browser.url(browser.globals.baseUrl + '/home');
    browser.waitForElementPresent('[data-testid="user-home-page"]', 20000, 'AC2: workspace');
    browser.click('[data-testid="user-command-open"]');
    browser.waitForElementPresent('[data-testid="command-palette"]', 10000, 'AC2: command palette opens');
    browser.setValue('[data-testid="command-palette-input"]', 'usage');
    browser.waitForElementPresent(
      '[data-testid="command-item-user-nav-usage"]',
      10000,
      'AC2: usage destination found',
    );
    browser.click('[data-testid="command-item-user-nav-usage"]');
    browser.waitForElementPresent('[data-testid="usage-dashboard-cards"]', 20000, 'AC2: usage page rendered');
    browser.assert.urlContains('/usage', 'AC2: palette navigated to /usage');
  },

  'AC3: the workspace reports whether a usable API key exists': function (browser) {
    const org = browser.globals.orgA;
    api.seedSession(browser, 'user', org, 'member', uniqueUser(browser));
    setUserSelection(browser, org);

    browser.url(browser.globals.baseUrl + '/home');
    browser.waitForElementPresent('[data-testid="user-home-page"]', 20000, 'AC3: workspace');
    browser.assert.containsText(
      '[data-testid="user-home-setup-key"]',
      'Create your first API key',
      'AC3: a fresh account is told to create a key',
    );

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/auth/api-keys',
      org,
      sessionRealm: 'user',
      body: {name: `e2e-userws-${browser.globals.runId}`},
    }, (res) => {
      api.assertOk(browser, res, 'AC3: create user API key');
    });

    browser.url(browser.globals.baseUrl + '/home');
    browser.waitForElementPresent('[data-testid="user-home-page"]', 20000, 'AC3: workspace reloaded');
    browser.assert.containsText(
      '[data-testid="user-home-setup-key"]',
      'An API key is ready',
      'AC3: an existing key satisfies the setup step',
    );
  },

  'AC4: a pending join request is counted in the workspace and the navigation badge': function (browser) {
    const org = browser.globals.orgA;
    const project = `proj-userws-${browser.globals.runId}-${browser.globals.testSeq}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/tenancy/projects',
      org,
      sessionRealm: 'admin',
      body: {organizationId: org, projectId: project, displayName: 'User Workspace Project'},
    }, (res) => {
      api.assertOk(browser, res, 'AC4: create project');
    });

    api.seedSession(browser, 'user', org, 'member', uniqueUser(browser));
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/tenancy/join-requests',
      org,
      sessionRealm: 'user',
      body: {targetType: 'project', targetId: project},
    }, (res) => {
      api.assertOk(browser, res, 'AC4: create pending join request');
    });
    setUserSelection(browser, org);

    browser.url(browser.globals.baseUrl + '/home');
    browser.waitForElementPresent('[data-testid="user-home-page"]', 20000, 'AC4: workspace');
    browser.waitForElementPresent(
      '[data-testid="user-home-pending-requests"]',
      15000,
      'AC4: pending request card',
    );
    browser.assert.containsText(
      '[data-testid="user-home-pending-requests"]',
      '1',
      'AC4: the workspace reports the pending request',
    );

    browser.click('[data-testid="user-nav-cat-account"]');
    browser.waitForElementPresent(
      '[data-testid="user-nav-my-requests-badge"]',
      15000,
      'AC4: pending request navigation badge',
    );
    browser.assert.containsText(
      '[data-testid="user-nav-my-requests-badge"]',
      '1',
      'AC4: the badge reports the pending request',
    );
    browser.click('[data-testid="user-nav-my-requests"]');
    browser.waitForElementPresent('[data-testid="my-requests-page"]', 15000, 'AC4: requests page');
    browser.assert.urlContains('/my-requests', 'AC4: navigated to the requests page');
  },

  'AC5: a user with no organization sees onboarding instead of empty metrics': function (browser) {
    const org = browser.globals.orgA;
    api.seedSession(browser, 'user', org, 'member', uniqueUser(browser), {noMember: true});
    setUserSelection(browser, org);

    browser.url(browser.globals.baseUrl + '/home');
    browser.waitForElementPresent('[data-testid="user-home-page"]', 20000, 'AC5: workspace');
    browser.waitForElementPresent('[data-testid="user-home-no-org"]', 15000, 'AC5: no-organization panel');
    browser.assert.not.elementPresent(
      '[data-testid="user-home-summary"]',
      'AC5: no metric cards without an organization',
    );
    browser.click('[data-testid="user-home-request-org"]');
    browser.waitForElementPresent('[data-testid="my-requests-page"]', 15000, 'AC5: requests page');
    browser.assert.urlContains('/my-requests', 'AC5: onboarding leads to the application page');
  },
};
