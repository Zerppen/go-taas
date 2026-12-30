# Payments, Invoices & Auto-Recharge — Architecture and Detailed Design

| Attribute | Content |
| --- | --- |
| Feature point | Payments, invoices & auto-recharge |
| Document scope | Architecture and detailed design for feature-14: the payment channel registry with a mock channel and Stripe, WeChat Pay and Alipay real channels, the idempotent payment-intent flow with signed callbacks, invoice generation and download from settled bills, and per-account auto-recharge threshold rules with a daily cap, building on the balance-quota account core (feature #8) |
| Owning modules | `billing` (payment channels, payment intents, invoices, auto-recharge runner), `web` (admin console payment/invoice pages) |
| Related documents | [Requirement Analysis and UI/UX Design](../design/payments-invoices-auto-recharge.md) · [Balance (Prepaid) & Quota (Postpaid)](./balance-quota.md) — the account core this feature builds on (its non-goals defer payments, invoices and auto-recharge here) · [Model × Card-Type Price Matrix & Tiered Pricing](./pricing.md) — the charge engine and bills this feature invoices |
| Status | Implemented |

---

## 1. Overview and Goals

Feature #8 delivered the account core: per-organization prepaid/postpaid accounts, recharge and refund with idempotency keys, settlement-time deduction, inference gating, and an append-only transaction ledger. What the platform still cannot do is take money in automatically. This feature adds the payment surface: **payment channels** (a way to fund a prepaid account), **invoices** (a per-period billing document an organization can download), and **auto-recharge** (a threshold rule that tops up a prepaid account automatically).

**Goals**: a payment channel registry with an opt-in mock channel and usable real-PSP adapters (Stripe Checkout, WeChat Pay v3 Native, Alipay precreate); the payment-intent flow (create → channel redirect/QR → callback verification → idempotent credit); invoice generation and download from settled bills with mark-paid/void transitions; per-account auto-recharge threshold rules with a daily cap; console pages for payments, invoices, and auto-recharge configuration; activation of the new error codes.

**Non-goals** (deferred): refunds through the payment channel (feature #8's `Refund` stays the mechanism); multi-currency and FX (WeChat and Alipay are CNY-only in this version); dunning and collections; tenant self-service payment (admin surface only in v1); invoice email delivery.

## 2. Architecture Decisions

| # | Decision | Rationale |
| --- | --- | --- |
| AD1 | **Payment channels are a pluggable registry** — a `payment_channels` table (channel id, type, display name, config, enabled) and a `PaymentIntent` flow: `CreatePaymentIntent` → channel redirect/QR → channel callback → idempotent credit. The **mock channel** (`mock`) is **opt-in** via `billing.payment.mockEnabled` (default false), seeded only when enabled, and rejected by create/pay while disabled. Real channels use adapters: **Stripe Checkout** (`type=stripe`), **WeChat Pay v3 Native** (`type=wechat`), and **Alipay precreate** (`type=alipay`). Provider credentials are write-only and encrypted at rest with `billing.payment.secretEncryptionKey` in `payment_channels.config`; non-secret identifiers (app id, merchant id, notify URL) stay readable | The flow is the valuable part; a mock channel that auto-pays on a POST must not be enabled by default. Opt-in keeps the compose demo self-contained without making production a free-money path (design D1). One adapter contract proves the real create, redirect/QR, callback and idempotent-credit path for every provider |
| AD2 | **A payment intent credits the account exactly once** — `payment_intents` table (intent id, account id, amount cents, channel, status, idempotency key, reference, created/paid/expired timestamps); the channel callback marks it paid and writes one `recharge` transaction (reusing feature #8's idempotency-key mechanism) | Mirrors feature #8's recharge idempotency; a retried callback cannot double-credit (design D2) |
| AD3 | **Invoices are derived from bills** — `invoices` table (invoice id, text bill key, organization id, period, total cents, currency, status, issued/paid timestamps); `ListInvoices`/`GetInvoice`/`DownloadInvoice` RPCs plus `GenerateInvoice`, `MarkInvoicePaid`, and `VoidInvoice`. `GenerateInvoice` computes the UTC month's bill from charge records and creates at most one invoice per `(organization, month)` under the deterministic text bill key `<organizationId>:<monthStartUnix>` stored in `bill_id varchar(128)`; status is `issued`/`paid`/`void`. Mark-paid and void are state transitions, with paid↔void illegal (10515) | The bill is the source of truth; the invoice is a presentation layer over it. The bill key makes generation idempotent, and explicit transitions keep the document auditable (design D3) |
| AD4 | **Auto-recharge is a per-account threshold rule** — `auto_recharge` fields on the account (enabled, threshold_cents, topup_cents, daily_cap_cents); a runner (registered only when `billing.autoRecharge.enabled` and `billing.payment.mockEnabled` are both true) checks prepaid accounts, and issues a payment intent for the top-up when the balance is below the threshold unless the UTC-day cap is exhausted, clamping to the remaining cap. Intent key `auto:<account>:<unix>`, reference `auto-recharge`, movement source `auto_recharge`; without an enabled mock channel it is a no-op | Bounded, predictable top-up; the daily cap prevents runaway spend, and mock-gating prevents pending intents that can never be paid (design D4) |
| AD5 | **New error codes** — `CodePaymentChannelInvalid`, `CodePaymentIntentInvalid`, `CodeInvoiceNotFound`, `CodeAutoRechargeInvalid`, `CodeInvoiceInvalid` (10515), `CodePaymentProviderError` (10517) | Validation vs not-found vs illegal state transitions vs real-PSP failures stay distinct, mirroring the feature #8 pattern (design D5) |
| AD6 | **The mock channel is opt-in and first-class** — seeded only when `billing.payment.mockEnabled` is true; its `:pay` callback is a synchronous, idempotent credit. Real PSP adapters implement the same payment-intent/credit contract but settle through a hosted PSP payment and a signed callback | The interface is the contract; the mock proves it. Opt-in seeding keeps the mock from being an unintended credit path while compose can enable it explicitly |
| AD7 | **Real PSP credentials are encrypted at rest and callbacks authenticate by signature** — `billing.payment.secretEncryptionKey` is the AES-256-GCM master key for channel credentials (the chart generates and preserves it); all provider secrets are write-only. The public `POST /api/v1/billing/payment-callbacks/{channel}` is raw HTTP, verified by the channel's `paymentProvider` adapter (Stripe `Stripe-Signature`, WeChat platform-certificate signature plus API v3 resource decryption, Alipay RSA2 form signature) over the untouched request, then checks intent/channel/amount/currency and commits status + credit in one transaction; unknown events get the provider's 2xx acknowledgement | A PSP cannot carry an admin session; the signature is the callback's authenticity boundary. Separating it from admin APIs and avoiding body transcoding preserves each provider's signature and idempotency semantics (design D6) |

## 3. Component Design

```mermaid
flowchart TD
    subgraph cp["Control Plane"]
        direction TB
        CGW["Control Gateway (grpc-gateway)<br/>HTTP management API"]
        BILL["billing module<br/>accounts · transactions · payment_channels (new)<br/>payment_intents (new) · invoices (new)<br/>auto-recharge runner (new)"]
        PG[("PostgreSQL<br/>payment_channels · payment_intents · invoices (new)<br/>accounts · transactions")]
        CGW --> BILL
        BILL --> PG
    end
    ADMIN["Admin Console<br/>Payments · Invoices · Account auto-recharge"]
    ADMIN --> CGW
```

| Component | Responsibility in this feature |
| --- | --- |
| Control Gateway (`grpc-gateway`) | HTTP/JSON facade for the payment/invoice RPCs under `/api/v1/admin/billing`; passes `X-Organization-Id` through as gRPC metadata |
| `billing` module (`services/billing`) | Payment channel registry, payment-intent flow, invoice generation/download/transitions, auto-recharge runner |
| PostgreSQL | `payment_channels`, `payment_intents`, `invoices` tables (new); `accounts`/`transactions` gain auto-recharge fields |
| Console | Payments page, Invoices page, auto-recharge controls in the account quota dialog and a summary on the account detail page |

### 3.1 File Layout and Function-Level Responsibilities

| Module | File | Contents |
| --- | --- | --- |
| `services/billing` | `payment_model.go` | GORM models `PaymentChannel`, `PaymentIntent`, `Invoice` + `TableName`; intents carry `currency`, `pay_url`, `provider_ref` |
| | `payment_repository.go` | `PaymentRepository`: `SeedMockChannel` (gated by mock config), `CreateChannel`, `ListChannels`, `FindChannel`, `SetChannelEnabled`, `CreateIntent`, `FindIntentByIdempotencyKey`, `FindIntentByID`, `FindIntentByProviderRef`, `UpdateIntentCheckout`, `MarkIntentPaidAtomic` (pending→paid in one tx), `MarkIntentPaidAtomicFromProvider` (failed/expired→paid allowed), `MarkIntentTerminalFromProvider`, `ListIntents` |
| | `payment_config.go` | Channel routing/runtime config, provider secret encryption (AES-256-GCM), channel input validation, `HTTPRoutes` public route |
| | `payment_stripe.go` | Stripe adapter: `POST /v1/checkout/sessions`, zero-decimal minor-unit conversion, `Stripe-Signature` raw-body verification, event mapping |
| | `payment_wechat.go` | WeChat Pay v3 Native adapter: `POST /v3/pay/transactions/native` with merchant RSA authorization, callback header verification against the platform certificate, AES-256-GCM resource decryption, event mapping |
| | `payment_alipay.go` | Alipay adapter: `alipay.trade.precreate`, RSA2 request signing, RSA2 callback verification, event mapping |
| | `payment_keys.go` | Shared RSA PEM parsing and sign/verify helpers used by the WeChat and Alipay adapters |
| | `payment_callback.go` | Public callback handler: reads raw body, resolves channel config, verifies signature, resolves intent, checks amount/currency/channel, idempotently transitions and credits |
| | `payment_service.go` | RPCs: `CreatePaymentChannel` (mock/Stripe/WeChat/Alipay config), `ListPaymentChannels`, `EnablePaymentChannel`, `DisablePaymentChannel`, `CreatePaymentIntent` (provider branches, idempotent replay/conflict, provider checkout creation), `PayPaymentIntent` / `completePaymentIntent` (mock only), `ListPaymentIntents`; all payment RPCs require the platform-admin role |
| | `invoice_repository.go` | `InvoiceRepository`: `GenerateFromBill` (idempotent: one invoice per bill key `<organizationId>:<monthStartUnix>`), `FindInvoiceByID`, `ListInvoices`, `MarkPaid`, `Void`, `DownloadContent` |
| | `invoice_service.go` | RPCs: `GenerateInvoice` (computes the month's bill, publishes `billing.invoice_created` every call), `ListInvoices`, `GetInvoice`, `DownloadInvoice`, `MarkInvoicePaid` (paid transition emits `billing.invoice_paid` once), `VoidInvoice` |
| | `auto_recharge_runner.go` | `AutoRechargeRunner` (server.Runner, ticker) + `RunOnce(ctx)` extracted for tests; `autoRechargeOne` checks the UTC-day cap, clamps the top-up, creates a mock-channel intent (`auto:<account>:<unix>`, reference `auto-recharge`), and auto-pays with source `auto_recharge` |
| | `account_model.go` | `Account` gains auto-recharge fields: `AutoRechargeEnabled`, `AutoRechargeThresholdCents`, `AutoRechargeTopupCents`, `AutoRechargeDailyCapCents` |
| | `account_repository.go` | `AutoRechargeCandidates` (prepaid, enabled, below threshold) and `AutoRechargedSinceCents` (UTC-day spend from `auto_recharge` recharge transactions) |
| `proto/taas/billing/v1` | `billing.proto` | Additive: payment/invoice RPCs and messages (Section 5) |
| `pkg/errors` + `pkg/config` | `codes.go`/`messages.go`; `api.go`/`configuration.go` | New error codes; `BillingAutoRechargeConfig{Enabled, Interval}` under `billing.autoRecharge` and `BillingPaymentConfig{MockEnabled}` under `billing.payment` |
| `pkg/server` | `server.go`/`service_http.go` | `ServiceWithHTTPRoutes` and `RegisterServiceHTTPRoutes`: mounts raw HTTP routes (payment callbacks) that cannot be expressed as gRPC-JSON transcode |
| `apps/taas-server` + `web/src` + `test` | `main.go`; `pages/BillingPaymentsPage.tsx`, `pages/BillingInvoicesPage.tsx`, `pages/AccountsPage.tsx`; `fvt/payments_fvt_test.go`/`e2e/tests/paymentsInvoices.js` | Service raw HTTP routes are registered when the gateway initializes; auto-recharge runner is registered only when auto-recharge and mock payments are both enabled; console pages; Section 8 |

### 3.2 Configuration Additions

| Key | Default | Description |
| --- | --- | --- |
| `billing.autoRecharge.enabled` | `true` | Whether the auto-recharge runner is registered (still requires mock payments) |
| `billing.autoRecharge.interval` | `1m` | The runner's tick interval |
| `billing.payment.mockEnabled` | `false` | Enables the mock channel: seeds it at startup and allows mock create/pay. The compose stack sets it true (`BILLING_PAYMENT_MOCK_ENABLED`) for local demos |
| `billing.payment.secretEncryptionKey` | empty (chart-generated) | AES-256-GCM master key for payment-channel credentials; empty falls back to a dev key derived from the MQ namespace, so production must supply a stable value (`CONFIG_BILLING_PAYMENT_SECRETENCRYPTIONKEY`) |

### 3.3 Console Contract (pinned for the Developer agent)

| Page / component | Purpose | Key testids |
| --- | --- | --- |
| **Payments page** (`/admin/billing/payments`) | Channel table with add-channel dialog, channel id/webhook path, enable/disable; add-channel dialog supports mock, Stripe, WeChat Pay and Alipay, exposing each provider's credentials, return URLs and notify-URL hint; intents with create-intent dialog and mock "simulate payment", Stripe "Go to checkout", or a QR link for WeChat/Alipay | `payments-table`, `payment-channel-create-open`, `payment-channel-row-{id}`, `payment-channel-actions-{id}`, `payment-channel-webhook-{id}`, `payment-channel-id`, `payment-channel-type`, `payment-channel-display-name`, `payment-stripe-secret-key`, `payment-stripe-webhook-secret`, `payment-stripe-success-url`, `payment-stripe-cancel-url`, `payment-stripe-webhook-path`, `payment-wechat-app-id`, `payment-wechat-mch-id`, `payment-wechat-merchant-serial`, `payment-wechat-private-key`, `payment-wechat-api-v3-key`, `payment-wechat-platform-serial`, `payment-wechat-platform-cert`, `payment-wechat-webhook-path`, `payment-alipay-app-id`, `payment-alipay-private-key`, `payment-alipay-public-key`, `payment-alipay-webhook-path`, `payment-intent-create-open`, `payment-intent-row-{id}`, `payment-intent-account`, `payment-intent-amount`, `payment-intent-channel`, `payment-intent-reference`, `payment-intent-idempotency-key`, `payment-intent-create-submit`, `payment-intent-pay-{id}`, `payment-intent-status-{id}` |
| **Invoices page** (`/admin/billing/invoices`) | Invoice list with organization name and ID, period, total, and status; an organization column; a generate dialog whose organization selector is populated from the organization directory and shows each organization's name and ID for the target month; download that saves an HTML or JSON file according to the response content type and shows success feedback instead of a browser alert; mark-paid and void row actions | `invoices-table`, `invoice-row-{id}`, `invoice-generate-open`, `invoice-organization`, `invoice-month`, `invoice-generate-submit`, `invoice-download-{id}`, `invoice-mark-paid-{id}`, `invoice-void-{id}` |
| **Account quota dialog / detail** | Auto-recharge fields (enabled, threshold, top-up, daily cap) in the quota dialog; read-only auto-recharge summary on the account detail | `quota-auto-recharge-enabled`, `quota-auto-recharge-threshold`, `quota-auto-recharge-topup`, `quota-auto-recharge-daily-cap`, `quota-submit`, `detail-auto-recharge-state`, `detail-auto-recharge-threshold`, `detail-auto-recharge-topup`, `detail-auto-recharge-daily-cap` |

## 4. Data Model

### 4.1 The `payment_channels` Table

| Column | PostgreSQL type | Constraints | Description |
| --- | --- | --- | --- |
| `id` | `varchar(64)` | PRIMARY KEY | Channel id (`mock`, or a platform-admin-defined Stripe channel id) |
| `type` | `varchar(32)` | NOT NULL | `mock`, `stripe`, `wechat`, or `alipay` |
| `display_name` | `varchar(128)` | NOT NULL | Human-readable name |
| `config` | `text` | | Channel config JSON (empty for mock); provider secrets (Stripe secret/webhook keys, WeChat merchant private key/API v3 key, Alipay merchant private key) are AES-256-GCM ciphertext and never returned by an RPC; non-secret identifiers and the WeChat platform certificate stay readable |
| `enabled` | `boolean` | NOT NULL default true | Whether the channel accepts new intents |
| `created_at` | `timestamptz` | NOT NULL | Creation time |

### 4.2 The `payment_intents` Table

| Column | PostgreSQL type | Constraints | Description |
| --- | --- | --- | --- |
| `id` | `uuid` | PRIMARY KEY | Server-generated UUID v4 |
| `account_id` | `uuid` | NOT NULL, index | The funded account |
| `amount_cents` | `bigint` | NOT NULL, > 0 | The payment amount |
| `channel` | `varchar(64)` | NOT NULL | The channel id |
| `status` | `varchar(16)` | NOT NULL | `pending` / `paid` / `failed` / `expired` |
| `idempotency_key` | `varchar(128)` | NOT NULL, unique | Replay guard |
| `reference` | `varchar(255)` | | Free-text note |
| `currency` | `varchar(8)` | | ISO 4217 currency at intent creation |
| `pay_url` | `text` | | PSP-hosted checkout URL (the mock channel's console `:pay` path) |
| `provider_ref` | `varchar(255)` | index | PSP Checkout Session identifier |
| `created_at` | `timestamptz` | NOT NULL | Creation time |
| `paid_at` | `timestamptz` | | When paid |

### 4.3 The `invoices` Table

| Column | PostgreSQL type | Constraints | Description |
| --- | --- | --- | --- |
| `id` | `uuid` | PRIMARY KEY | Server-generated UUID v4 |
| `bill_id` | `varchar(128)` | NOT NULL, unique | The deterministic text bill key `<organizationId>:<monthStartUnix>` (one invoice per `(org, month)`) |
| `organization_id` | `varchar(64)` | NOT NULL, index | The billed org |
| `period_start` | `bigint` | NOT NULL | Bill period start (unix) |
| `period_end` | `bigint` | NOT NULL | Bill period end (unix) |
| `total_cents` | `bigint` | NOT NULL | The bill total |
| `currency` | `varchar(8)` | NOT NULL | Platform currency |
| `status` | `varchar(16)` | NOT NULL | `issued` / `paid` / `void` |
| `issued_at` | `timestamptz` | NOT NULL | Issue time |
| `paid_at` | `timestamptz` | | When paid |

`bill_id` holds the deterministic text key rather than a UUID. Before AutoMigrate, both `Migrate` and `MigrateSchemaForFVT` run `migrateInvoiceBillIDColumn`: when the `invoices` table and its `bill_id` column already exist and PostgreSQL reports a type containing `uuid`, it executes `ALTER TABLE invoices ALTER COLUMN bill_id TYPE varchar(128) USING bill_id::text`. Fresh installs and SQLite skip the conversion, so the migration is idempotent on already-migrated databases.

### 4.4 Account auto-recharge fields

`accounts` gains: `auto_recharge_enabled` (bool), `auto_recharge_threshold_cents` (bigint), `auto_recharge_topup_cents` (bigint), `auto_recharge_daily_cap_cents` (bigint). All default 0/false; a postpaid account ignores them.

## 5. API Design

All RPCs belong to **`taas.billing.v1.BillingService`**, served under `/api/v1/admin/billing/*` (admin surface).

| RPC | HTTP | Status | Purpose |
| --- | --- | --- | --- |
| `CreatePaymentChannel` | `POST /api/v1/admin/billing/payment-channels` | **new** | Register a channel |
| `ListPaymentChannels` | `GET /api/v1/admin/billing/payment-channels` | **new** | List channels |
| `EnablePaymentChannel` | `POST .../payment-channels/{channel_id}:enable` | **new** | Enable |
| `DisablePaymentChannel` | `POST .../payment-channels/{channel_id}:disable` | **new** | Disable |
| `CreatePaymentIntent` | `POST /api/v1/admin/billing/payment-intents` | **new** | Create an intent |
| `PayPaymentIntent` | `POST .../payment-intents/{intent_id}:pay` | **new** | Mock-channel pay |
| `ListPaymentIntents` | `GET /api/v1/admin/billing/payment-intents` | **new** | List intents |
| `GenerateInvoice` | `POST /api/v1/admin/billing/invoices` | **new** | Generate for an organization and UTC billing month |
| `ListInvoices` | `GET /api/v1/admin/billing/invoices` | **new** | List invoices |
| `GetInvoice` | `GET .../invoices/{invoice_id}` | **new** | One invoice |
| `DownloadInvoice` | `GET .../invoices/{invoice_id}:download` | **new** | Download the document |
| `MarkInvoicePaid` | `POST .../invoices/{invoice_id}:mark-paid` | **new** | Transition `issued → paid`; emits `billing.invoice_paid` once |
| `VoidInvoice` | `POST .../invoices/{invoice_id}:void` | **new** | Transition `issued → void` |

All payment-channel and payment-intent management RPCs require the platform-administrator role. The real-channel callback is not an admin RPC: it is a service-level raw HTTP route, public `POST /api/v1/billing/payment-callbacks/{channel}`, POST only, authenticated by signature, and deliberately not gRPC-JSON transcoded (so the raw body stays untouched).

## 6. Sequence Flows

### 6.1 Payment intent (mock channel)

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
    Bill-->>Console: intent paid, balance credited (no invoice event)
```

### 6.2 Auto-recharge

```mermaid
sequenceDiagram
    autonumber
    participant Runner as AutoRechargeRunner
    participant Bill as billing module
    participant DB as PostgreSQL

    Runner->>Bill: RunOnce (registered only when auto-recharge + mock payments are enabled)
    Bill->>DB: SELECT accounts WHERE mode=prepaid AND auto_recharge_enabled AND balance < threshold
    Bill->>Bill: for each, compute UTC-day spend; stop if cap exhausted, else clamp top-up to remaining cap
    Bill->>DB: INSERT payment_intent (pending)
    Bill->>Bill: auto-pay via the enabled mock channel (key auto:<account>:<unix>, ref auto-recharge)
    Bill->>DB: mark paid, INSERT recharge transaction
```

### 6.3 Real channels (Stripe Checkout, WeChat Pay, Alipay)

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Platform administrator
    participant Console as Admin Console
    participant Bill as billing module
    participant Stripe as Stripe API
    participant DB as PostgreSQL

    Admin->>Console: Add Stripe channel (secret key, webhook secret, return URLs)
    Console->>Bill: CreatePaymentChannel(type=stripe)
    Bill->>DB: INSERT payment_channels (keys encrypted)
    Admin->>Console: Create payment intent
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>Stripe: POST /v1/checkout/sessions (Idempotency-Key)
    Stripe-->>Bill: Checkout Session id + url
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref, currency)
    Bill-->>Console: pending intent (pay_url)
    Admin->>Stripe: Pays on the hosted page
    Stripe->>Bill: POST /api/v1/billing/payment-callbacks/{channel} (Stripe-Signature)
    Bill->>Bill: Verify signature, intent, channel, amount, currency
    Bill->>DB: pending/failed/expired → paid + recharge (one transaction)
    Bill-->>Stripe: 2xx (duplicate deliveries idempotent)
```

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Platform administrator
    participant Console as Admin Console
    participant Bill as billing module
    participant PSP as WeChat Pay / Alipay
    participant DB as PostgreSQL

    Admin->>Console: Add QR channel (credentials, notify URL)
    Console->>Bill: CreatePaymentChannel(type=wechat|alipay)
    Bill->>DB: INSERT payment_channels (credentials encrypted)
    Admin->>Console: Create CNY payment intent
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>PSP: POST /v3/pay/transactions/native or alipay.trade.precreate
    PSP-->>Bill: code_url or qr_code
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref)
    Bill-->>Console: pending intent (QR code)
    Admin->>PSP: Scans and pays
    PSP->>Bill: POST /api/v1/billing/payment-callbacks/{channel}
    Bill->>Bill: Verify provider signature, decrypt when needed, check amount/currency
    Bill->>DB: pending/failed/expired → paid + recharge (one transaction)
    Bill-->>PSP: Provider-specific success acknowledgement
```

## 7. Error Handling

| Condition | Code | Constant |
| --- | --- | --- |
| Unknown/disabled payment channel | **10511** | `CodePaymentChannelInvalid` |
| Invalid payment intent (non-positive amount, unknown account, idempotency reuse) | **10512** | `CodePaymentIntentInvalid` |
| Unknown invoice | **10513** | `CodeInvoiceNotFound` |
| Invalid auto-recharge rule (negative threshold/topup/cap) | **10514** | `CodeAutoRechargeInvalid` |
| Illegal invoice transition (pay a void invoice, void a paid invoice) | **10515** | `CodeInvoiceInvalid` |
| Real-PSP request/response failure (network, auth, non-2xx, missing response fields) | **10517** | `CodePaymentProviderError` |

## 8. Acceptance-Criteria Traceability

| AC | Mechanism | Verification |
| --- | --- | --- |
| AC1 Create intent, not yet credited | `CreatePaymentIntent` inserts a `pending` intent; no recharge transaction | Unit + FVT |
| AC2 Mock pay credits exactly once | `PayPaymentIntent` marks paid and writes one recharge transaction | Unit + FVT |
| AC3 Retried callback is idempotent | the intent's status guard + the recharge idempotency key | Unit |
| AC4 Generate invoice from bill, idempotent | `GenerateInvoice` computes the month's bill; unique bill key `<organizationId>:<monthStartUnix>` keeps one invoice per `(org, month)` | Unit + FVT |
| AC5 Download returns a document | `DownloadInvoice` returns a JSON/HTML rendering | FVT |
| AC6 Auto-recharge bounded by daily cap | `AutoRechargeRunner.RunOnce` issues intents bounded by the cap | Unit + FVT |
| AC7 Payments page renders | console Payments page | E2E |
| AC8 Invoices page renders | console Invoices page; generate selects an organization by name and ID from the organization directory, the list shows organization name and ID, and download saves HTML or JSON by content type with success feedback | E2E |
| AC9 Auto-recharge controls render | account detail page | E2E |
| AC10 Mock channel opt-in | startup seeds `mock` only when `billing.payment.mockEnabled`; create/pay reject a mock channel while disabled (10511); compose sets `BILLING_PAYMENT_MOCK_ENABLED=true` | Unit + FVT |
| AC11 Invoice transitions | `MarkInvoicePaid` issued→paid emits `billing.invoice_paid` once (`inv-paid-<id>`); replay is a no-op; voiding a paid invoice or paying a void one returns 10515 | Unit + FVT |
| AC12 Invoice generation events | two calls return the same invoice and each emits `billing.invoice_created` with `inv-<id>`; a missing bill returns 10504 | Unit + FVT |
| AC13 Auto-recharge gating and cap | runner is registered only with both flags on; top-ups clamp to the remaining UTC-day cap and use key `auto:<account>:<unix>` | Unit + FVT |
| AC14 Stripe channel configuration | platform admin creates a `stripe` channel with validated secret key/webhook secret/success URL; keys are encrypted and never echoed; the webhook path is returned; non-admin returns 10036; missing/invalid config returns 10511 | Unit + FVT + E2E |
| AC15 Stripe intent creation | `CreatePaymentIntent` calls Checkout Sessions API and stores `pay_url`/`provider_ref` on a pending intent; replay does not create another session; PSP failure returns 10517 and leaves the pending intent retryable with the same key; no credit before callback | Unit + FVT |
| AC16 Real callbacks | raw-body `Stripe-Signature` verification, five-minute tolerance, channel/amount/currency checks; paid events credit once in one transaction; duplicates idempotent; unpaid waits for async success; failed/expired transition; disabling a channel does not block existing intents | Unit + FVT |
| AC17 Stripe console | add-channel form exposes Stripe fields, webhook endpoint and subscribed events; intent rows show "Go to checkout" for real channels; channel rows show webhook path | E2E |
| AC18 WeChat Pay and Alipay | WeChat Native and Alipay precreate create a checkout and store its QR payload; callbacks verify the provider signature (and decrypt the WeChat resource) and credit the prepaid account once; channel credentials are encrypted and never echoed; the console exposes the provider fields and callback URL | Unit + E2E |

## 9. Rollout and Upgrade Notes

1. **Deploy order**: one binary (`taas-server`). Proto regeneration, the new tables (AutoMigrate), the runner and the console ship together.
2. **Database**: three new tables (`payment_channels`, `payment_intents`, `invoices`) and four new `accounts` columns via GORM AutoMigrate (additive). One hand-written PostgreSQL DDL step is kept: the idempotent pre-AutoMigrate `bill_id` `uuid` → `varchar(128)` conversion described in §4.3; fresh installs and SQLite skip it.
3. **Seeding**: the mock channel is seeded at startup only when `billing.payment.mockEnabled` is true (production default false; compose enables it through `BILLING_PAYMENT_MOCK_ENABLED`). The auto-recharge runner is registered only when auto-recharge and mock payments are both enabled.
4. **Real channels**: the chart generates/preserves `payment-secret-encryption-key` and injects it as `CONFIG_BILLING_PAYMENT_SECRETENCRYPTIONKEY` when `secretConfig` does not provide one; production must supply a stable master key. An administrator adds a Stripe channel in the console and registers the displayed webhook endpoint in Stripe for `checkout.session.completed`, `checkout.session.async_payment_succeeded`, `checkout.session.async_payment_failed`, and `checkout.session.expired`. For WeChat, the administrator registers the channel's app id and merchant credentials, stores the platform certificate, and configures the notify URL; for Alipay, the administrator supplies the app id, merchant private key, Alipay public key, and notify URL. WeChat and Alipay intents must be CNY. The callback endpoint must be publicly reachable; production requires HTTPS.
5. **Backward compatibility**: existing accounts have auto-recharge disabled by default; mock behavior only changes when explicitly enabled; new intent fields are added additively through GORM AutoMigrate, and legacy mock intents get a computed `pay_url` fallback.

## 10. Official Documentation Basis

- Checkout Sessions creation (`POST /v1/checkout/sessions`, `mode=payment`, `success_url`/`cancel_url`, `client_reference_id`, `metadata`, idempotency key): [Stripe API](https://docs.stripe.com/api/checkout/sessions/create)
- Hosted Checkout fulfillment and event types (`checkout.session.completed`, `checkout.session.async_payment_succeeded`, `checkout.session.async_payment_failed`, `checkout.session.expired`): [Fulfill orders](https://docs.stripe.com/checkout/fulfillment)
- Raw-body signature verification, `t`/`v1` parsing, five-minute tolerance, multiple signatures and debug fields: [Webhook signatures](https://docs.stripe.com/webhooks#verify-manually)
- Idempotent retry semantics: [Idempotent requests](https://docs.stripe.com/api/idempotent_requests)
- Amount minor units and zero-decimal currencies: [Supported currencies](https://docs.stripe.com/currencies)
- WeChat Pay v3 Native order (`POST /v3/pay/transactions/native`), merchant request signing and callback verification: [WeChat Pay API v3](https://pay.weixin.qq.com/docs/merchant/apis/native-payment/direct-jsons/native-create.html) and [Signature verification](https://pay.weixin.qq.com/docs/merchant/development/interface-rules/signature-verification.html)
- Alipay precreate order (`alipay.trade.precreate`), RSA2 signing and asynchronous notification verification: [Alipay Open Platform](https://opendocs.alipay.com/open/02ekfg)
