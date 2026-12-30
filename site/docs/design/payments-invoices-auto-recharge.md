# Payments, Invoices & Auto-Recharge — Requirement Analysis and UI/UX Design

| Attribute | Content |
| --- | --- |
| Feature point | Payments, invoices & auto-recharge |
| Document scope | Requirement analysis and UI/UX design for the billing module's payment surface: payment channels, invoice generation and download, and automatic recharge thresholds, building on the balance-quota account core (feature #8) |
| Owning modules | `billing` (payment intents, invoices, auto-recharge rules), `web` (admin console payment/invoice pages) |
| Related documents | [Architecture Design](./architecture.md) — §2.6 `billing` · [Balance (Prepaid) & Quota (Postpaid)](./balance-quota.md) — the account core this feature builds on (its non-goals defer payments, invoices and auto-recharge here) · [Model × Card-Type Price Matrix & Tiered Pricing](./pricing.md) — the charge engine and bills this feature invoices |
| Status | Implemented |

---

## 1. Background

Feature #8 delivered the account core: per-organization prepaid/postpaid accounts, recharge and refund with idempotency keys, settlement-time deduction, inference gating, and an append-only transaction ledger. What the platform still cannot do is **take money in automatically**: recharge is a manual administrator action, there is no payment channel, no invoice is produced for a billing period, and a prepaid account that runs dry simply blocks inference until an operator recharges it. This feature adds the payment surface: **payment channels** (a way to fund a prepaid account), **invoices** (a per-period billing document an organization can download), and **auto-recharge** (a threshold rule that tops up a prepaid account automatically).

### 1.1 How Comparable Products Handle Payments and Invoicing

| Product | Payment channels | Invoicing | Auto-recharge |
| --- | --- | --- | --- |
| **OpenAI Platform** | Card on file; enterprise invoicing | Per-usage invoice; downloadable | Auto-recharge on enterprise plans |
| **Anthropic Console** | Card on file | Monthly invoice | Auto-recharge threshold |
| **SiliconFlow** | Alipay/WeChat top-up | Invoice on request | Manual top-up only |
| **Together AI** | Card on file (teams) | Monthly invoice | Card on file, no threshold |
| **Baidu Qianfan** | Enterprise settlement | Monthly invoice | Package purchase |
| **Aliyun Bailian** | Console recharge (Alipay/WeChat/card) | Monthly invoice | Threshold auto-recharge |

### 1.2 Distilled Patterns and Decisions

Patterns worth adopting: (1) **payment intents are idempotent** — a payment channel callback must credit exactly once, mirroring the recharge idempotency-key pattern from feature #8; (2) **invoices are derived from bills** — the feature-#5 bill is the source of truth, and an invoice is a presentable, downloadable rendering of it; (3) **auto-recharge is a threshold rule** — recharge when the balance falls below a floor, up to a target, with a daily cap to bound exposure.

Pitfalls to avoid: float money (feature #8 already uses integer cents); double-crediting on payment-channel retries; invoices that diverge from bills; auto-recharge without a cap (unbounded spend).

**Decisions for go-taas**:

| # | Decision | Rationale |
| --- | --- | --- |
| D1 | **Payment channels are a pluggable registry** — a `payment_channels` table (channel id, type, display name, config, enabled) and a `PaymentIntent` flow: `CreatePaymentIntent` → channel redirect/QR → channel callback → idempotent credit. It ships a **mock channel** that is **opt-in** through `billing.payment.mockEnabled` (default **false**; the compose stack sets it true for local demo). Real channels use adapters. **Stripe Checkout** (`type=stripe`) uses the Checkout Sessions API and `Stripe-Signature`; **WeChat Pay v3 Native** (`type=wechat`) uses the Native QR order API with merchant RSA signing and platform-certificate callback verification; **Alipay** (`type=alipay`) uses `alipay.trade.precreate` with RSA2 signing and RSA2 callback verification. Provider credentials are write-only and encrypted at rest with `billing.payment.secretEncryptionKey` in `payment_channels.config`; WeChat also stores the API v3 key and platform certificate, while non-secret identifiers (app id, merchant id, notify URL) stay readable for diagnostics. WeChat and Alipay checkout currently require CNY; multi-currency/FX remains deferred | A mock channel credits a balance on a bare POST, so leaving it enabled by default would be a free-money path in production; opt-in keeps the flow testable in compose without shipping that risk. One adapter contract covers the providers: create checkout, verify the callback over the untouched request, then let the single idempotent-credit path settle the intent |
| D2 | **A payment intent credits the account exactly once** — `payment_intents` table (intent id, account id, amount cents, channel, status, idempotency key, reference, created/paid/expired timestamps); the channel callback marks it paid and writes one `recharge` transaction (reusing feature #8's idempotency-key mechanism) | Mirrors feature #8's recharge idempotency; a retried callback cannot double-credit |
| D3 | **Invoices are derived from bills** — `invoices` table (invoice id, text bill key `bill_id varchar(128)`, organization id, period, total cents, currency, status, issued/paid timestamps); `ListInvoices`/`GetInvoice`/`DownloadInvoice` RPCs, plus `GenerateInvoice` for `(organization, billing month)`, `MarkInvoicePaid`, and `VoidInvoice`. Generation computes the month's bill from charge records and creates at most one invoice per `(org, month)` under the deterministic text bill key `<organizationId>:<monthStartUnix>`; status is `issued`, `paid`, or `void`. A replay of mark-paid or void is a no-op; a paid invoice cannot be voided and a void invoice cannot be paid (10515) | The bill is the source of truth; the invoice is a presentation layer over it. The bill key makes generation idempotent, and explicit transitions keep the document auditable. Existing PostgreSQL installs upgrade a legacy `uuid` `bill_id` to `varchar(128)` before AutoMigrate (architecture §4.3) |
| D4 | **Auto-recharge is a per-account threshold rule** — `auto_recharge` fields on the account (enabled, threshold_cents, topup_cents, daily_cap_cents); a runner (registered only when `billing.autoRecharge.enabled` and `billing.payment.mockEnabled` are both true) checks prepaid accounts, and when the balance is below the threshold issues a payment intent for the top-up unless the UTC-day cap is exhausted. The top-up is clamped to the day's remaining cap; the intent uses idempotency key `auto:<account>:<unix>`, reference `auto-recharge`, and movement source `auto_recharge`; without an enabled mock channel the runner is a no-op | Bounded, predictable top-up; the daily cap prevents runaway spend, and a mock-gated runner cannot leave unpaid intents behind |
| D5 | **New error codes** — `CodePaymentChannelInvalid`, `CodePaymentIntentInvalid`, `CodeInvoiceNotFound`, `CodeAutoRechargeInvalid`, `CodeInvoiceInvalid` (10515), `CodePaymentProviderError` (10517) | Validation vs not-found vs illegal state transition vs real-PSP failure stay distinct, mirroring the feature #8 pattern |
| D6 | **Real-channel callbacks authenticate by signature, not by an admin session** — a public `POST /api/v1/billing/payment-callbacks/{channel}` receives PSP callbacks. Stripe is verified from `Stripe-Signature` over the raw body (HMAC-SHA256 of `<timestamp>.<raw body>`, a five-minute tolerance, any matching `v1`, ignoring `v0` and debug fields); WeChat verified from the `Wechatpay-Signature` headers with the channel's platform certificate and decrypted with the API v3 key (AES-256-GCM); Alipay verified by RSA2 over the form parameters. Each then validates intent, channel, amount and currency, moves `pending/failed/expired → paid`, and credits the account in one transaction; duplicate events are idempotent. The acknowledgement is provider-specific (`success` for Alipay, `{"code":"SUCCESS"}` for WeChat, JSON for Stripe) | A PSP cannot carry an admin session; signature verification prevents forged callbacks. Provider signature and idempotency semantics require the untouched request body and reject relying on event arrival order. The control plane changes only its own intents and ledger |

## 2. Goals and Non-goals

**Goals**: payment channel registry with an opt-in mock channel and usable real-PSP adapters (Stripe Checkout, WeChat Pay v3 Native, Alipay precreate); the payment-intent flow (create → channel redirect/QR → callback verification → idempotent credit); invoice generation and download from settled bills with mark-paid/void transitions; per-account auto-recharge threshold rules with a daily cap; console pages for payments, invoices, and auto-recharge configuration; activation of the new error codes.

**Non-goals** (deferred): refunds through the payment channel (feature #8's `Refund` stays the mechanism); multi-currency and FX (WeChat and Alipay are CNY-only in this version); dunning and collections; tenant self-service payment (admin surface only in v1); invoice email delivery.

## 3. Personas

| Role | Description | Interaction with payments |
| --- | --- | --- |
| **Platform administrator** | The operator who runs the cluster | Configures payment channels, reviews payment intents, generates invoices, sets auto-recharge rules |
| **Organization administrator (future)** | Tenant-side administrator | Will see their own invoices and payment history (scoped by tenancy) |
| **Agent / SDK** | The programmatic consumer | Unaffected directly; benefits from auto-recharge keeping the account funded |

> Terminology: the consumer-side caller is called an **Agent** (English) / 「智能体」(Chinese), consistent with the repo convention.

## 4. User Journeys

| # | Journey | Steps |
| --- | --- | --- |
| J1 | **Fund a prepaid account** | Admin opens the Payments page, adds or enables a channel (the mock, a `stripe` channel with a Stripe secret key, webhook signing secret, and success/cancel URLs, a `wechat` channel with app id/merchant id/merchant serial/private key/API v3 key/platform serial/platform certificate, or an `alipay` channel with app id/merchant private key/Alipay public key), selects **Create payment intent**, picks a prepaid account, amount, channel, and reference (the key is generated and read-only). A mock intent uses "Simulate payment"; a Stripe intent opens "Go to checkout" on Stripe's hosted page; a WeChat or Alipay intent opens the provider's QR checkout link. A signed callback credits the account and marks the intent paid |
| J2 | **Auto-recharge keeps the account funded** | With auto-recharge and the mock channel enabled, admin configures threshold $10, top-up $50, daily cap $100 on the account → usage drains the balance below $10 → the runner issues a payment intent for the top-up within the remaining cap → the mock channel auto-pays → the balance is credited |
| J3 | **Invoice a billing period** | Admin opens the Invoices page → selects an organization by name and ID from the organization directory selector and picks the billing month → generates the invoice from the computed bill → the list shows organization name and ID alongside the invoice → downloads it (saved as HTML or JSON according to the response content type, with a success notice) → marks it paid or voids it → the invoice total matches the bill |
| J4 | **Audit a payment** | Auditor opens the payment intent → sees the channel, amount, status, and the recharge transaction it produced |

## 5. Feature Requirements and Acceptance Criteria

### FR1 — Payment channels

- **FR1.1** `CreatePaymentChannel`/`ListPaymentChannels`/`EnablePaymentChannel`/`DisablePaymentChannel` manage the channel registry (channel id, type, display name) and require the platform-administrator role. Four types are supported: `mock`, `stripe`, `wechat` (WeChat Pay v3 Native), and `alipay` (Alipay precreate). The built-in **mock channel** (`mock`) is seeded at startup only when `billing.payment.mockEnabled` is true; production leaves it false, while the compose stack sets `BILLING_PAYMENT_MOCK_ENABLED=true`. A `stripe` channel requires non-empty secret key and webhook signing secret plus a valid HTTP(S) success URL; the cancel URL is optional. A `wechat` channel requires app id, merchant id, merchant certificate serial, a valid RSA merchant private key, a 32-byte API v3 key, platform certificate serial, the platform certificate, and a valid HTTP(S) notify URL. An `alipay` channel requires app id, a valid RSA merchant private key, the Alipay public key, and a valid HTTP(S) notify URL. Every provider secret is write-only, encrypted at rest with `billing.payment.secretEncryptionKey`, stored in `payment_channels.config`, and never echoed by any RPC. A successful create returns `webhook_path` (`/api/v1/billing/payment-callbacks/{channel_id}`). Channel create requires non-empty id, type, and display name; an unknown type or missing/invalid configuration returns 10511.
- **FR1.2** `CreatePaymentIntent` (`POST /api/v1/admin/billing/payment-intents`) creates an intent for a prepaid account: `amount_cents > 0`, non-empty `channel`, non-empty caller-supplied `idempotency_key`, optional `reference`, and requires the platform-administrator role. The channel must exist and be enabled, and a mock channel is accepted only when mock payments are enabled (otherwise 10511); a non-prepaid account is rejected (10512). Replaying the same key with the same account, amount, channel, and reference returns the original intent; reusing the key with different parameters returns 10512. A mock intent returns `pay_url` (the console `:pay` endpoint). A Stripe intent calls the Checkout Sessions API in `mode=payment`, using the platform currency's minor unit, the intent id as `client_reference_id` and metadata, the channel's success/cancel URLs, and the intent idempotency key as Stripe's `Idempotency-Key`; the returned `url` is stored as `pay_url` and the Checkout Session id as `provider_ref`, and the intent is returned pending. A WeChat intent calls the v3 Native order API with an out-trade number derived from the intent, and stores the `code_url` as `pay_url`; an Alipay intent calls `alipay.trade.precreate` and stores `qr_code` as `pay_url`. WeChat and Alipay intents require CNY and return 10511 for another currency. The account is not credited at creation. A provider failure returns 10517 and leaves the pending intent with an empty `pay_url`; retrying the same idempotency key reuses the same intent id and the same provider checkout parameters, so the provider's idempotency layer can converge on a session created before an ambiguous network failure.
- **FR1.3** Completing an intent (`POST /api/v1/admin/billing/payment-intents/{intent_id}:pay`) is authorized only for the mock channel and requires an enabled mock channel with mock payments enabled and a prepaid account; it marks the intent paid and credits the account exactly once in one transaction. A replay of a paid intent is idempotent and returns the paid intent; an unknown intent, a non-pending terminal intent, or a real-channel intent is rejected. A prepaid top-up is not an invoice, so completion publishes **no** `billing.invoice_paid` event.
- **FR1.4** The real-channel callback entry point is a public `POST /api/v1/billing/payment-callbacks/{channel_id}` (no admin-session authentication; POST only). The Stripe adapter verifies `Stripe-Signature` over the **raw request body**: HMAC-SHA256 of `<t>.<raw body>` with the channel's webhook signing secret, constant-time comparison against any `v1` value, and rejection when the timestamp differs by more than five minutes; `v0` and the `secret`/`destination`/`payload` debug fields are not authentication. It handles `checkout.session.completed` (crediting only when `payment_status=paid`; `unpaid` waits for `checkout.session.async_payment_succeeded`), `checkout.session.async_payment_failed` (pending → failed), `checkout.session.expired` (pending → expired), and acknowledges unknown events with 2xx. The WeChat adapter authenticates the `Wechatpay-Signature` headers against the channel's platform certificate and timestamp, decrypts the `AEAD_AES_256_GCM` resource with the API v3 key (nonce, associated data and ciphertext), handles `TRANSACTION.SUCCESS` with `trade_state=SUCCESS`, and acknowledges success with `{"code":"SUCCESS","message":"成功"}`. The Alipay adapter verifies `sign` with the Alipay public key using RSA2, accepts `trade_status=TRADE_SUCCESS`/`TRADE_FINISHED`, and acknowledges with the plain body `success`. All adapters locate the intent by `provider_ref` first, falling back to the intent id carried by the provider payload; channel, amount and currency must match exactly. A paid event marks the intent paid and writes the `recharge` transaction in one transaction, duplicate delivery is idempotent, a legitimate success event may move a previously failed intent to paid, and disabling a channel does not stop settlement of intents already created. Invalid signatures or payloads return 400; transient internal failures return 500.

### FR2 — Invoices

- **FR2.1** `ListInvoices`/`GetInvoice`/`DownloadInvoice` return invoices derived from settled bills (D3). `GenerateInvoice` (`POST /api/v1/admin/billing/invoices`) takes an `organization_id` and a `period_start` inside the target UTC billing month, computes that month's bill from charge records, and creates at most one invoice for `(organization, month)` (idempotent under bill key `<organizationId>:<monthStartUnix>`). An empty organization or non-positive period, or a month with no bill, returns 10504. Every call publishes `billing.invoice_created` with event id `inv-<invoice_id>` to webhook and notification consumers, including an idempotent replay (the consumer deduplicates by event id).
- **FR2.2** An invoice carries the period (stored end as month start + 30 days), total cents, currency, and status `issued | paid | void`; the download returns a presentable document (v1: a JSON/HTML rendering; PDF is a follow-up). `MarkInvoicePaid` transitions `issued → paid`, publishes `billing.invoice_paid` with event id `inv-paid-<invoice_id>` only on the actual transition (a replay is a no-op with no re-emission), and rejects a void invoice with 10515. `VoidInvoice` transitions `issued → void` (replay no-op) and rejects a paid invoice with 10515. Unknown ids return 10513.

### FR3 — Auto-recharge

- **FR3.1** `UpdateAccount` gains optional auto-recharge fields (`auto_recharge_enabled`, `auto_recharge_threshold_cents`, `auto_recharge_topup_cents`, `auto_recharge_daily_cap_cents`); an omitted optional field preserves the stored value. Negative threshold/top-up/daily-cap values return 10514, and enabling requires a prepaid account with a positive top-up (10514 otherwise).
- **FR3.2** A runner, registered only when `billing.autoRecharge.enabled` and `billing.payment.mockEnabled` are both true, finds prepaid accounts with auto-recharge enabled and balance below the threshold. For each, it computes the UTC-day spend from prior `auto_recharge` transactions, stops when the daily cap is exhausted, clamps the top-up to the remaining cap, creates a mock-channel intent (`auto:<account>:<unix>`, reference `auto-recharge`), and auto-pays it. Without an enabled mock channel or with a non-positive top-up it does nothing; it never leaves a pending automatic intent it cannot pay.

### FR4 — Console

- **FR4.1** The admin console gains a Payments page (channel list with add/enable/disable, channel id and webhook path; an add-channel dialog supporting mock, Stripe, WeChat Pay and Alipay; Stripe fields are secret key, webhook signing secret, success/cancel URLs, the site's webhook endpoint and the events to subscribe to; WeChat fields are app id, merchant id, merchant certificate serial, merchant private key, API v3 key, platform certificate serial and platform certificate; Alipay fields are app id, merchant private key and Alipay public key; payment intents with create and mock "simulate payment", a "Go to checkout" or QR link for real channels, and a retry action for a pending real intent whose checkout link was not created), an Invoices page (list with organization name and ID plus an Organization column; generate dialog whose organization is selected from the organization directory with each option showing name and ID; download saves an HTML or JSON file according to the response content type and shows success feedback instead of a browser alert; mark paid/void), and auto-recharge controls in the account quota dialog plus a summary on the account detail.

### Acceptance criteria

| # | Criterion (Given / When / Then) | Verification |
| --- | --- | --- |
| AC1 | **Given** a prepaid account, **when** `CreatePaymentIntent` is called, **then** an intent is created with a `pay_url` and the account is not yet credited | Unit + FVT |
| AC2 | **Given** a pending intent, **when** the mock channel pays it, **then** the intent is marked paid and the account is credited exactly once | Unit + FVT |
| AC3 | **Given** a paid intent, **when** the callback is retried, **then** it is idempotent (no double credit) | Unit |
| AC4 | **Given** a settled bill, **when** `GenerateInvoice` is called, **then** an invoice is created matching the bill total; a second call is idempotent | Unit + FVT |
| AC5 | **Given** an invoice, **when** `DownloadInvoice` is called, **then** a presentable document is returned | FVT |
| AC6 | **Given** a prepaid account with auto-recharge enabled, **when** the balance falls below the threshold, **then** the runner issues a payment intent bounded by the daily cap | Unit + FVT |
| AC7 | **Given** the Payments page, **when** an admin creates and pays an intent, **then** the intent status and the resulting recharge transaction render | E2E |
| AC8 | **Given** the Invoices page, **when** an admin selects an organization by name and ID from the organization directory, generates, and downloads an invoice, **then** the list shows the organization's name and ID, the download saves an HTML or JSON file by content type with success feedback, and the invoice matches the bill | E2E |
| AC9 | **Given** the account detail page, **when** an admin enables auto-recharge, **then** the rule renders and the runner acts on it | E2E |
| AC10 | **Given** mock payments are disabled (the default), **when** the operator has not pre-existing a mock channel and calls create-intent with `channel=mock` or pays a mock intent, **then** the mock channel is not seeded and the call returns 10511; the compose stack can opt in through `BILLING_PAYMENT_MOCK_ENABLED` | Unit + FVT |
| AC11 | **Given** an issued invoice, **when** it is marked paid, **then** it becomes `paid` and emits `billing.invoice_paid` once; replaying mark-paid is a no-op without re-emission, voiding a paid invoice and paying a void invoice both return 10515, and voiding an issued invoice makes it `void` | Unit + FVT |
| AC12 | **Given** an organization and a month with a bill, **when** `GenerateInvoice` is called twice, **then** both calls return the same invoice id and each publishes `billing.invoice_created` with event id `inv-<id>`; the bill total and currency match; a missing bill returns 10504 | Unit + FVT |
| AC13 | **Given** auto-recharge enabled and mock payments disabled, **when** the runner runs with a balance below the threshold, **then** no intent is created; with mock payments enabled, top-ups are clamped to the remaining UTC-day cap and use idempotency key `auto:<account>:<unix>` | Unit + FVT |
| AC14 | **Given** a platform administrator, **when** a `stripe` channel is created with a valid Stripe secret key, webhook signing secret and success URL, **then** creation succeeds and returns `/api/v1/billing/payment-callbacks/{channel_id}`; neither the response nor the channel list contains a plaintext secret; secrets are ciphertext in the database; missing/invalid configuration returns 10511; a non-platform administrator returns 10036 | Unit + FVT + E2E |
| AC15 | **Given** an enabled Stripe channel and a configured prepaid account, **when** an intent is created with an idempotency key, **then** the Checkout Sessions API is called and a pending intent is returned with `pay_url` as Stripe's hosted checkout URL and `provider_ref` as the Checkout Session id, and the account is not credited; replaying the key returns the same intent without another session; a Stripe failure returns 10517 and leaves the pending intent retryable with the same key; the account balance is unchanged before the success callback | Unit + FVT |
| AC16 | **Given** a Stripe-channel intent, **when** a correctly signed `checkout.session.completed` with `payment_status=paid` or `checkout.session.async_payment_succeeded` arrives, **then** the intent becomes `paid` and the account is credited exactly once; duplicate delivery is idempotent; bad signatures, stale timestamps, and amount/currency/channel mismatches return 400 without a credit; `completed` with `unpaid` leaves the intent pending for a later success; `async_payment_failed` and `expired` transition pending intents; disabling the channel still allows settlement of existing intents | Unit + FVT |
| AC17 | **Given** the Payments page, **when** an administrator selects the Stripe channel type, **then** the form shows the secret key, webhook signing secret, success/cancel URLs, webhook endpoint and subscribed-event hint; after creating the channel its row shows the webhook path | E2E |
| AC18 | **Given** valid WeChat or Alipay credentials, **when** the admin creates the channel and a CNY intent, **then** the QR payload is stored and a correctly signed callback credits the prepaid account once | Unit + E2E |

### Payment Flow

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Platform administrator
    participant Console as Admin Console
    participant Bill as billing module
    participant DB as PostgreSQL

    Admin->>Console: Open Payments, Create payment intent
    Console->>Bill: CreatePaymentIntent(account, amount, channel=mock)
    Bill->>DB: INSERT payment_intent (pending)
    Bill-->>Console: intent with pay_url
    Console->>Bill: POST payment-intents/{id}:pay (simulate, mock channel)
    Bill->>DB: mark intent paid, INSERT recharge transaction (idempotent)
    Bill-->>Console: intent paid, balance credited
```

### Real-channel (Stripe Checkout, WeChat Pay, Alipay) flow

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Platform administrator
    participant Console as Admin Console
    participant Bill as billing module
    participant Stripe as Stripe API
    participant DB as PostgreSQL

    Admin->>Console: Add Stripe channel (keys + webhook secret + return URLs)
    Console->>Bill: CreatePaymentChannel(type=stripe)
    Bill->>DB: INSERT payment_channels (PSP secrets encrypted)
    Admin->>Console: Create payment intent
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>Stripe: POST /v1/checkout/sessions (Idempotency-Key)
    Stripe-->>Bill: id + url
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref)
    Bill-->>Console: pending intent ("Go to checkout")
    Admin->>Stripe: Pays on the hosted page
    Stripe->>Bill: POST /api/v1/billing/payment-callbacks/{channel} (Stripe-Signature)
    Bill->>Bill: Verify signature, channel, amount, currency
    Bill->>DB: pending/failed/expired → paid + recharge transaction (one transaction)
    Bill-->>Stripe: 200 (duplicate events idempotent)
    Stripe->>Console: Redirect to success_url
```

WeChat Pay v3 Native (`type=wechat`) and Alipay (`type=alipay`) reuse the same
intent and settlement path with a QR checkout:

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Platform administrator
    participant Console as Admin Console
    participant Bill as billing module
    participant PSP as WeChat Pay / Alipay
    participant DB as PostgreSQL

    Admin->>Console: Add QR channel (credentials + notify URL)
    Console->>Bill: CreatePaymentChannel(type=wechat|alipay)
    Bill->>DB: INSERT payment_channels (secrets encrypted)
    Admin->>Console: Create CNY payment intent
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>PSP: Native order / alipay.trade.precreate
    PSP-->>Bill: code_url / qr_code
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref)
    Bill-->>Console: pending intent (QR code)
    Admin->>PSP: Scans and pays
    PSP->>Bill: POST /api/v1/billing/payment-callbacks/{channel}
    Bill->>Bill: Verify provider signature, decrypt when needed, check amount/currency
    Bill->>DB: pending/failed/expired → paid + recharge transaction (one transaction)
    Bill-->>PSP: Provider-specific success acknowledgement
```

## 6. Console Contract

| Page / component | Purpose | Key testids |
| --- | --- | --- |
| **Payments page** (`/admin/billing/payments`) | Channel table with an add-channel dialog, channel id/webhook path, and enable/disable actions; payment intents (status, amount, channel, created) with a create-intent dialog (account, amount, channel, reference, generated idempotency key, no-enabled-channel hint) and mock "simulate payment" or a Stripe "Go to checkout" link | `payments-table`, `payment-channel-create-open`, `payment-channel-row-{id}`, `payment-channel-actions-{id}`, `payment-channel-webhook-{id}`, `payment-channel-id`, `payment-channel-type`, `payment-channel-display-name`, `payment-stripe-secret-key`, `payment-stripe-webhook-secret`, `payment-stripe-success-url`, `payment-stripe-cancel-url`, `payment-stripe-webhook-path`, `payment-intent-create-open`, `payment-intent-row-{id}`, `payment-intent-account`, `payment-intent-amount`, `payment-intent-channel`, `payment-intent-reference`, `payment-intent-idempotency-key`, `payment-intent-create-submit`, `payment-intent-pay-{id}`, `payment-intent-status-{id}` |
| **Invoices page** (`/admin/billing/invoices`) | Invoice list (organization name and ID, period, total, status), generate dialog with an organization selector populated from the organization directory and showing name and ID, download that saves HTML or JSON by content type with success feedback, mark paid and void row actions | `invoices-table`, `invoice-row-{id}`, `invoice-generate-open`, `invoice-organization`, `invoice-month`, `invoice-generate-submit`, `invoice-download-{id}`, `invoice-mark-paid-{id}`, `invoice-void-{id}` |
| **Account quota dialog / detail** | Auto-recharge fields (enabled, threshold, top-up, daily cap) in the quota dialog; a read-only auto-recharge summary on the account detail | `quota-auto-recharge-enabled`, `quota-auto-recharge-threshold`, `quota-auto-recharge-topup`, `quota-auto-recharge-daily-cap`, `quota-submit`, `detail-auto-recharge-state`, `detail-auto-recharge-threshold`, `detail-auto-recharge-topup`, `detail-auto-recharge-daily-cap` |

Empty states: Payments shows "No payment intents yet"; Invoices shows "No invoices yet"; the create-intent channel select shows "No enabled payment channels are available" when none is enabled, and auto-recharge validation surfaces inline. Color language: pending intent = amber, paid = green, failed = red; invoice status is displayed as issued, paid, or void.

## 7. Real-channel Configuration and Operations

- Channel configuration: on the Payments page a platform administrator selects `stripe` and supplies the Secret Key (`sk_...` or `rk_...`), Webhook signing secret (`whsec_...`), success URL, and optional cancel URL. The success URL may include `{CHECKOUT_SESSION_ID}`. The Stripe webhook endpoint is `<console public origin>/api/v1/billing/payment-callbacks/<channel_id>` and must subscribe to `checkout.session.completed`, `checkout.session.async_payment_succeeded`, `checkout.session.async_payment_failed`, and `checkout.session.expired`.
- Encryption at rest: `billing.payment.secretEncryptionKey` is the AES-256-GCM master key for payment-channel credentials; the chart generates and stores it by default. Production must provide a stable key through `secrets.existingSecret` or `taasServer.secretConfig.billing.payment.secretEncryptionKey`; rotating it prevents existing channel secrets from decrypting.
- The callback endpoint must be publicly reachable; Stripe endpoints must use HTTPS in production. It requires no administrator session; its security boundary is signature verification plus the amount, currency, channel and intent consistency checks.
- Official references: [Checkout Sessions API](https://docs.stripe.com/api/checkout/sessions/create), [Checkout fulfillment](https://docs.stripe.com/checkout/fulfillment), [webhook signature verification](https://docs.stripe.com/webhooks#verify-manually), [idempotent requests](https://docs.stripe.com/api/idempotent_requests), [currencies and minor units](https://docs.stripe.com/currencies), and [API keys](https://docs.stripe.com/keys).
