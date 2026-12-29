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

// Operations workspace e2e suite, run against the compose stack gateway.
// Covers docs/design/ops-workspace.md acceptance criteria reachable from the
// browser with a seeded platform-admin session: the landing overview,
// grouped navigation, URL-backed list state, audit resource filtering,
// command palette and saved views.

const api = require('../page-objects/api.js');

module.exports = {
  '@tags': ['ops-workspace'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    browser.globals.orgA = `org-e2e-ops-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.ensureOrg(browser, browser.globals.orgA);
    api.seedSession(browser, 'admin', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC1/AC2: operations overview renders and navigation is grouped': function (browser) {
    browser.url(browser.globals.baseUrl + '/admin/ops');
    browser.waitForElementPresent('[data-testid="ops-overview-page"]', 15000, 'ops overview page');
    browser.waitForElementPresent('[data-testid="ops-stats"]', 15000, 'ops stats');
    browser.waitForElementPresent('[data-testid="nav-ops"]', 10000, 'ops nav entry');
    browser.waitForElementPresent('[data-testid="nav-group-nav.group.overview"]', 10000, 'overview group label');
    browser.waitForElementPresent('[data-testid="nav-group-nav.group.faults"]', 10000, 'fault group label');
    browser.waitForElementPresent('[data-testid="nav-fault-policy"]', 10000, 'fault policy nav entry');
    browser.assert.ok(
      browser.url().value.includes('/admin/ops'),
      'AC1: /admin/ops is the operations landing page'
    );
  },

  'AC2: fault policy is reachable and only one navigation entry is active': function (browser) {
    browser.url(browser.globals.baseUrl + '/admin/faults/policy');
    browser.waitForElementPresent('[data-testid="fault-policy-meta"]', 15000, 'fault policy page');
    browser.assert.hasClass(
      '[data-testid="nav-fault-policy"]',
      'active',
      'AC2: fault policy nav item active'
    );
    browser.assert.not.hasClass(
      '[data-testid="nav-faults"]',
      'active',
      'AC2: fault list nav item is not also active'
    );
  },

  'AC4: fault list filters and paging live in the URL': function (browser) {
    browser.url(
      browser.globals.baseUrl +
        '/admin/faults?status=detected&severity=critical&page.offset=20'
    );
    browser.waitForElementPresent('[data-testid="fault-filter-status"]', 15000, 'fault status filter');
    browser.assert.value(
      '[data-testid="fault-filter-status"]',
      'detected',
      'AC4: status restored from URL'
    );
    browser.assert.value(
      '[data-testid="fault-filter-severity"]',
      'critical',
      'AC4: severity restored from URL'
    );
    browser.refresh();
    browser.waitForElementPresent('[data-testid="fault-filter-status"]', 15000, 'fault filter after refresh');
    browser.assert.value(
      '[data-testid="fault-filter-status"]',
      'detected',
      'AC4: status survives a refresh'
    );
  },

  'AC11: audit resource filter is restored from the URL': function (browser) {
    browser.url(browser.globals.baseUrl + '/admin/audit-logs?resourceType=fault_policy');
    browser.waitForElementPresent('[data-testid="audit-resource-filter"]', 15000, 'audit resource filter');
    browser.assert.value(
      '[data-testid="audit-resource-filter"]',
      'fault_policy',
      'AC11: resourceType restored from URL'
    );
  },

  'AC12: command palette opens and filters destinations': function (browser) {
    browser.url(browser.globals.baseUrl + '/admin/ops');
    browser.waitForElementPresent('[data-testid="admin-command-open"]', 15000, 'command button');
    browser.click('[data-testid="admin-command-open"]');
    browser.waitForElementPresent('[data-testid="command-palette"]', 10000, 'command palette');
    browser.setValue('[data-testid="command-palette-input"]', 'audit');
    browser.waitForElementPresent('[data-testid="command-item-nav-audit-logs"]', 10000, 'audit destination');
    browser.click('[data-testid="command-item-nav-audit-logs"]');
    browser.waitForElementPresent('[data-testid="audit-filters"]', 15000, 'audit page after command navigation');
    browser.assert.ok(browser.url().value.includes('/admin/audit-logs'), 'AC12: command navigates');
  },

  'AC13: a saved view restores a list filter': function (browser) {
    browser.url(browser.globals.baseUrl + '/admin/faults?status=diagnosing');
    browser.waitForElementPresent('[data-testid="fault-saved-views"]', 15000, 'saved views');
    browser.click('[data-testid="saved-view-save"]');
    browser.waitForElementPresent('[data-testid="saved-view-dialog"]', 10000, 'save view dialog');
    browser.setValue('[data-testid="saved-view-name-input"]', 'diagnosing-only');
    browser.click('[data-testid="saved-view-confirm"]');
    browser.waitForElementPresent('[data-testid="saved-view-delete"]', 10000, 'saved view created');
    browser.url(browser.globals.baseUrl + '/admin/faults');
    browser.waitForElementPresent('[data-testid="saved-view-select"]', 15000, 'saved view select');
    browser.waitForElementPresent(
      '[data-testid="saved-view-select"] option',
      10000,
      'saved view option'
    );
    browser.execute(function () {
      const select = document.querySelector('[data-testid="saved-view-select"]');
      const option = Array.from(select.options).find((o) => o.textContent === 'diagnosing-only');
      if (option) select.value = option.value;
      select.dispatchEvent(new Event('change', { bubbles: true }));
    });
    browser.waitForElementPresent('[data-testid="fault-filter-status"]', 15000, 'fault filter after saved view');
    browser.assert.value(
      '[data-testid="fault-filter-status"]',
      'diagnosing',
      'AC13: saved view restores the filter'
    );
  }
};
