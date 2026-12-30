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

// Feature-14 (payments, invoices & auto-recharge) e2e suite, run against
// the compose stack gateway. Covers the console acceptance criteria of
// docs/design/payments-invoices-auto-recharge.md (AC7-AC8, AC14-AC15).
// The payment-intent API flow (AC1-AC3) is covered by the unit and FVT
// suites.

const api = require('../page-objects/api.js');
const { execSync } = require('child_process');
const path = require('path');

// Fixed model id used by the billing-reports seed.
const MODEL_A = '11111111-1111-1111-1111-111111111111';

// Seed charge records so invoice generation has a bill to derive from.
function seedInvoiceCharges(browser, org) {
  const repoRoot = path.resolve(__dirname, '..', '..', '..');
  const cmd = [
    'docker run --rm --network go-taas_default',
    '-e GOPROXY=https://goproxy.cn,direct',
    '-v go-taas-go-mod-cache:/go/pkg/mod',
    '-v go-taas-go-build-cache:/root/.cache/go-build',
    `-v "${repoRoot}":/app`,
    '-w /app/test/e2e/seed/billingreports',
    'golang:1.26-alpine',
    `sh -c "go run seed_billingreports.go -dsn 'postgres://taas:taas@postgres:5432/taas?sslmode=disable' -org '${org}' -model '${MODEL_A}'"`,
  ].join(' ');
  try {
    execSync(cmd, { stdio: 'pipe', timeout: 120000 });
  } catch (e) {
    browser.assert.fail(`seedInvoiceCharges failed: ${e.message}`);
  }
}

module.exports = {
  '@tags': ['payments-invoices', 'feature-14'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    browser.globals.orgA = `org-e2e-pay-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.ensureOrg(browser, browser.globals.orgA);
    // Seed an admin-realm session so the protected pages render (feature:
    // unauthenticated pages redirect to login).
    api.seedSession(browser, 'admin', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC1: payment channels API is reachable': function (browser) {
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/billing/payment-channels?page.limit=5',
      org: browser.globals.orgA,
      sessionRealm: 'admin'
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC1: payment channels reachable');
      browser.assert.ok(Array.isArray(body.channels), 'AC1: channels list returned');
    });
  },

  'AC7: payments page renders': function (browser) {
    browser.execute(`localStorage.setItem('go-taas.org-id', '${browser.globals.orgA}')`);
    browser.url(browser.globals.baseUrl + '/admin/billing/payments');
    browser.waitForElementPresent('[data-testid="payments-table"]', 15000, 'AC7: payments page renders');
  },

  'AC8: invoices page renders': function (browser) {
    browser.execute(`localStorage.setItem('go-taas.org-id', '${browser.globals.orgA}')`);
    browser.url(browser.globals.baseUrl + '/admin/billing/invoices');
    browser.waitForElementPresent('[data-testid="invoices-table"], [data-testid="invoices-empty"]', 15000, 'AC8: invoices page renders');
  },

  'AC8: invoice dialog selects an organization and downloads without a blocking alert': function (browser) {
    const org = browser.globals.orgA;
    seedInvoiceCharges(browser, org);
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/billing/invoices');
    browser.waitForElementPresent('[data-testid="invoice-generate-open"]', 15000, 'AC8: generate button');
    browser.click('[data-testid="invoice-generate-open"]');
    browser.waitForElementPresent('[data-testid="invoice-organization"]', 10000, 'AC8: organization select');
    browser.assert.value('[data-testid="invoice-organization"]', org, 'AC8: active organization is selected');
    browser.execute(function () {
      const el = document.querySelector('[data-testid="invoice-generate-submit"]');
      if (el) el.scrollIntoView();
    });
    browser.click('[data-testid="invoice-generate-submit"]');
    browser.waitForElementPresent('[data-testid="invoices-toast"]', 15000, 'AC8: invoice generated');
    browser.assert.containsText('[data-testid="invoices-toast"]', 'generated', 'AC8: generation notice text');

    // The generated row carries the organization name and id, and its
    // download produces a file plus a success notice rather than alert().
    browser.waitForElementPresent('[data-testid^="invoice-row-"]', 10000, 'AC8: invoice row');
    browser.assert.containsText('[data-testid^="invoice-row-"]', `e2e org ${org}`, 'AC8: row shows organization name');
    browser.assert.containsText('[data-testid^="invoice-row-"]', org, 'AC8: row shows organization id');
    browser.click('[data-testid^="invoice-download-"]');
    browser.pause(500);
    browser.assert.containsText('[data-testid="invoices-toast"]', 'downloaded', 'AC8: download notice text');
  },

  'AC14: a real Stripe payment channel can be registered': function (browser) {
    const channelId = `stripe-e2e-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/billing/payment-channels',
      org: browser.globals.orgA,
      sessionRealm: 'admin',
      body: {
        channelId,
        type: 'stripe',
        displayName: 'Stripe e2e',
        stripe: {
          secretKey: 'sk_test_e2e_placeholder',
          webhookSecret: 'whsec_e2e_placeholder',
          successUrl: 'http://localhost:9091/admin/billing/payments?checkout=success&session_id={CHECKOUT_SESSION_ID}',
          cancelUrl: 'http://localhost:9091/admin/billing/payments?checkout=cancel'
        }
      }
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC14: Stripe channel registered');
      const channel = body.channel || {};
      browser.assert.equal(channel.type, 'stripe', 'AC14: channel type is stripe');
      browser.assert.equal(
        channel.webhookPath,
        `/api/v1/billing/payment-callbacks/${channelId}`,
        'AC14: callback path returned'
      );
      api.request(browser, {
        method: 'POST',
        path: `/api/v1/admin/billing/payment-channels/${channelId}:disable`,
        org: browser.globals.orgA,
        sessionRealm: 'admin',
        body: {}
      }, (disableRes) => {
        api.assertOk(browser, disableRes, 'AC14: Stripe channel disabled after test');
      });
    });
  },

  'AC16: WeChat and Alipay channel dialogs expose their provider fields': function (browser) {
    browser.execute(`localStorage.setItem('go-taas.org-id', '${browser.globals.orgA}')`);
    browser.url(browser.globals.baseUrl + '/admin/billing/payments');
    browser.waitForElementPresent('[data-testid="payment-channel-create-open"]', 15000, 'AC16: add channel button');
    browser.click('[data-testid="payment-channel-create-open"]');
    browser.waitForElementPresent('[data-testid="payment-channel-type"]', 15000, 'AC16: channel type select');
    browser.execute(function () {
      const el = document.querySelector('[data-testid="payment-channel-type"]');
      const setter = Object.getOwnPropertyDescriptor(window.HTMLSelectElement.prototype, 'value').set;
      setter.call(el, 'wechat');
      el.dispatchEvent(new Event('change', {bubbles: true}));
    });
    browser.waitForElementPresent('[data-testid="payment-wechat-app-id"]', 10000, 'AC16: WeChat app id');
    browser.waitForElementPresent('[data-testid="payment-wechat-mch-id"]', 10000, 'AC16: WeChat mch id');
    browser.waitForElementPresent('[data-testid="payment-wechat-private-key"]', 10000, 'AC16: WeChat private key');
    browser.waitForElementPresent('[data-testid="payment-wechat-api-v3-key"]', 10000, 'AC16: WeChat APIv3 key');
    browser.waitForElementPresent('[data-testid="payment-wechat-platform-cert"]', 10000, 'AC16: WeChat platform cert');
    browser.waitForElementPresent('[data-testid="payment-wechat-webhook-path"]', 10000, 'AC16: WeChat notification URL');
    browser.assert.containsText(
      '[data-testid="payment-wechat-webhook-path"]',
      '/api/v1/billing/payment-callbacks/',
      'AC16: WeChat callback shown'
    );
    browser.execute(function () {
      const el = document.querySelector('[data-testid="payment-channel-type"]');
      const setter = Object.getOwnPropertyDescriptor(window.HTMLSelectElement.prototype, 'value').set;
      setter.call(el, 'alipay');
      el.dispatchEvent(new Event('change', {bubbles: true}));
    });
    browser.waitForElementPresent('[data-testid="payment-alipay-app-id"]', 10000, 'AC16: Alipay app id');
    browser.waitForElementPresent('[data-testid="payment-alipay-private-key"]', 10000, 'AC16: Alipay private key');
    browser.waitForElementPresent('[data-testid="payment-alipay-public-key"]', 10000, 'AC16: Alipay public key');
    browser.waitForElementPresent('[data-testid="payment-alipay-webhook-path"]', 10000, 'AC16: Alipay notification URL');
  },

  'AC15: Stripe channel dialog exposes the provider fields': function (browser) {
    browser.execute(`localStorage.setItem('go-taas.org-id', '${browser.globals.orgA}')`);
    browser.url(browser.globals.baseUrl + '/admin/billing/payments');
    browser.waitForElementPresent('[data-testid="payment-channel-create-open"]', 15000, 'AC15: add channel button');
    browser.click('[data-testid="payment-channel-create-open"]');
    browser.waitForElementPresent('[data-testid="payment-channel-type"]', 15000, 'AC15: channel type select');
    browser.execute(function () {
      const el = document.querySelector('[data-testid="payment-channel-type"]');
      const setter = Object.getOwnPropertyDescriptor(window.HTMLSelectElement.prototype, 'value').set;
      setter.call(el, 'stripe');
      el.dispatchEvent(new Event('change', {bubbles: true}));
    });
    browser.waitForElementPresent('[data-testid="payment-stripe-secret-key"]', 10000, 'AC15: Stripe secret key field');
    browser.waitForElementPresent('[data-testid="payment-stripe-webhook-secret"]', 10000, 'AC15: Stripe webhook secret field');
    browser.waitForElementPresent('[data-testid="payment-stripe-success-url"]', 10000, 'AC15: Stripe success URL field');
    browser.waitForElementPresent('[data-testid="payment-stripe-webhook-path"]', 10000, 'AC15: Stripe webhook endpoint hint');
    browser.assert.containsText(
      '[data-testid="payment-stripe-webhook-path"]',
      '/api/v1/billing/payment-callbacks/',
      'AC15: webhook endpoint shown'
    );
  }
};
