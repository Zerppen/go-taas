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
| D1 | **Payment channels are a pluggable registry** — a `payment_channels` table (channel id, type, display name, config, enabled) and a `PaymentIntent` flow: `CreatePaymentIntent` → channel redirect/QR → channel callback → idempotent credit. v1 ships a **mock channel** that is **opt-in** through `billing.payment.mockEnabled` (default **false**; the compose stack sets it true for local demo). The mock is seeded only when enabled, and create/pay reject a mock channel while it is disabled. Real PSP adapters (Stripe/Alipay/WeChat) are follow-up rows | A mock channel credits a balance on a bare POST, so leaving it enabled by default would be a free-money path in production; opt-in keeps the flow testable in compose without shipping that risk |
| D2 | **A payment intent credits the account exactly once** — `payment_intents` table (intent id, account id, amount cents, channel, status, idempotency key, reference, created/paid/expired timestamps); the channel callback marks it paid and writes one `recharge` transaction (reusing feature #8's idempotency-key mechanism) | Mirrors feature #8's recharge idempotency; a retried callback cannot double-credit |
| D3 | **Invoices are derived from bills** — `invoices` table (invoice id, bill key, organization id, period, total cents, currency, status, issued/paid timestamps); `ListInvoices`/`GetInvoice`/`DownloadInvoice` RPCs, plus `GenerateInvoice` for `(organization, billing month)`, `MarkInvoicePaid`, and `VoidInvoice`. Generation computes the month's bill from charge records and creates at most one invoice per `(org, month)` under the deterministic bill key `org:<monthStart>`; status is `issued`, `paid`, or `void`. A replay of mark-paid or void is a no-op; a paid invoice cannot be voided and a void invoice cannot be paid (10515) | The bill is the source of truth; the invoice is a presentation layer over it. The bill key makes generation idempotent, and explicit transitions keep the document auditable |
| D4 | **Auto-recharge is a per-account threshold rule** — `auto_recharge` fields on the account (enabled, threshold_cents, topup_cents, daily_cap_cents); a runner (registered only when `billing.autoRecharge.enabled` and `billing.payment.mockEnabled` are both true) checks prepaid accounts, and when the balance is below the threshold issues a payment intent for the top-up unless the UTC-day cap is exhausted. The top-up is clamped to the day's remaining cap; the intent uses idempotency key `auto:<account>:<unix>`, reference `auto-recharge`, and movement source `auto_recharge`; without an enabled mock channel the runner is a no-op | Bounded, predictable top-up; the daily cap prevents runaway spend, and a mock-gated runner cannot leave unpaid intents behind |
| D5 | **New error codes** — `CodePaymentChannelInvalid`, `CodePaymentIntentInvalid`, `CodeInvoiceNotFound`, `CodeAutoRechargeInvalid`, `CodeInvoiceInvalid` (10515) | Validation vs not-found vs illegal state transition stay distinct, mirroring the feature #8 pattern |

## 2. Goals and Non-goals

**Goals**: payment channel registry with an opt-in mock channel; the payment-intent flow (create → pay → idempotent credit); invoice generation and download from settled bills with mark-paid/void transitions; per-account auto-recharge threshold rules with a daily cap; console pages for payments, invoices, and auto-recharge configuration; activation of the new error codes.

**Non-goals** (deferred): real PSP adapters (Stripe/Alipay/WeChat); refunds through the payment channel (feature #8's `Refund` stays the mechanism); multi-currency and FX; dunning and collections; tenant self-service payment (admin surface only in v1); invoice email delivery.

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
| J1 | **Fund a prepaid account** | Admin opens the Payments page, adds or enables a channel, selects **Create payment intent**, picks a prepaid account, amount, channel, and reference (the key is generated and read-only), then uses "Simulate payment" → the intent is marked paid and the balance credits |
| J2 | **Auto-recharge keeps the account funded** | With auto-recharge and the mock channel enabled, admin configures threshold $10, top-up $50, daily cap $100 on the account → usage drains the balance below $10 → the runner issues a payment intent for the top-up within the remaining cap → the mock channel auto-pays → the balance is credited |
| J3 | **Invoice a billing period** | Admin opens the Invoices page → enters an organization and billing month → generates the invoice from the computed bill → downloads it, marks it paid or voids it → the invoice total matches the bill |
| J4 | **Audit a payment** | Auditor opens the payment intent → sees the channel, amount, status, and the recharge transaction it produced |

## 5. Feature Requirements and Acceptance Criteria

### FR1 — Payment channels

- **FR1.1** `CreatePaymentChannel`/`ListPaymentChannels`/`EnablePaymentChannel`/`DisablePaymentChannel` manage the channel registry (channel id, type, display name). The built-in **mock channel** (`mock`) is seeded at startup only when `billing.payment.mockEnabled` is true; production leaves it false, while the compose stack sets `BILLING_PAYMENT_MOCK_ENABLED=true`. Channel create requires non-empty id, type, and display name (10511); enabling/disabling is a row action.
- **FR1.2** `CreatePaymentIntent` (`POST /api/v1/admin/billing/payment-intents`) creates an intent for a prepaid account: `amount_cents > 0`, non-empty `channel`, non-empty caller-supplied `idempotency_key`, optional `reference`. The channel must exist and be enabled, and a mock channel is accepted only when mock payments are enabled (otherwise 10511). A non-prepaid account is rejected (10512). Replaying the same key with the same account, amount, channel, and reference returns the original intent; reusing the key with different parameters returns 10512. Returns the intent with a `pay_url` for the mock channel, which is the `:pay` endpoint the console simulates.
- **FR1.3** Completing an intent (`POST /api/v1/admin/billing/payment-intents/{intent_id}:pay`) requires an enabled mock channel with mock payments enabled and a prepaid account; it marks the intent paid and credits the account exactly once in one transaction. A replay of a paid intent is idempotent and returns the paid intent; an unknown or non-paid terminal intent is rejected. A prepaid top-up is not an invoice, so completion publishes **no** `billing.invoice_paid` event.

### FR2 — Invoices

- **FR2.1** `ListInvoices`/`GetInvoice`/`DownloadInvoice` return invoices derived from settled bills (D3). `GenerateInvoice` (`POST /api/v1/admin/billing/invoices`) takes an `organization_id` and a `period_start` inside the target UTC billing month, computes that month's bill from charge records, and creates at most one invoice for `(organization, month)` (idempotent under bill key `org:<monthStart>`). An empty organization or non-positive period, or a month with no bill, returns 10504. Every call publishes `billing.invoice_created` with event id `inv-<invoice_id>` to webhook and notification consumers, including an idempotent replay (the consumer deduplicates by event id).
- **FR2.2** An invoice carries the period (stored end as month start + 30 days), total cents, currency, and status `issued | paid | void`; the download returns a presentable document (v1: a JSON/HTML rendering; PDF is a follow-up). `MarkInvoicePaid` transitions `issued → paid`, publishes `billing.invoice_paid` with event id `inv-paid-<invoice_id>` only on the actual transition (a replay is a no-op with no re-emission), and rejects a void invoice with 10515. `VoidInvoice` transitions `issued → void` (replay no-op) and rejects a paid invoice with 10515. Unknown ids return 10513.

### FR3 — Auto-recharge

- **FR3.1** `UpdateAccount` gains optional auto-recharge fields (`auto_recharge_enabled`, `auto_recharge_threshold_cents`, `auto_recharge_topup_cents`, `auto_recharge_daily_cap_cents`); an omitted optional field preserves the stored value. Negative threshold/top-up/daily-cap values return 10514, and enabling requires a prepaid account with a positive top-up (10514 otherwise).
- **FR3.2** A runner, registered only when `billing.autoRecharge.enabled` and `billing.payment.mockEnabled` are both true, finds prepaid accounts with auto-recharge enabled and balance below the threshold. For each, it computes the UTC-day spend from prior `auto_recharge` transactions, stops when the daily cap is exhausted, clamps the top-up to the remaining cap, creates a mock-channel intent (`auto:<account>:<unix>`, reference `auto-recharge`), and auto-pays it. Without an enabled mock channel or with a non-positive top-up it does nothing; it never leaves a pending automatic intent it cannot pay.

### FR4 — Console

- **FR4.1** The admin console gains a Payments page (channel list with add/enable/disable, payment intents with create and simulate-payment), an Invoices page (list, generate-by-organization-and-month, download, mark paid/void), and auto-recharge controls in the account quota dialog plus a summary on the account detail.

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
| AC8 | **Given** the Invoices page, **when** an admin generates and downloads an invoice, **then** it renders and matches the bill | E2E |
| AC9 | **Given** the account detail page, **when** an admin enables auto-recharge, **then** the rule renders and the runner acts on it | E2E |
| AC10 | **Given** mock payments are disabled (the default), **when** the operator has not pre-existing a mock channel and calls create-intent with `channel=mock` or pays a mock intent, **then** the mock channel is not seeded and the call returns 10511; the compose stack can opt in through `BILLING_PAYMENT_MOCK_ENABLED` | Unit + FVT |
| AC11 | **Given** an issued invoice, **when** it is marked paid, **then** it becomes `paid` and emits `billing.invoice_paid` once; replaying mark-paid is a no-op without re-emission, voiding a paid invoice and paying a void invoice both return 10515, and voiding an issued invoice makes it `void` | Unit + FVT |
| AC12 | **Given** an organization and a month with a bill, **when** `GenerateInvoice` is called twice, **then** both calls return the same invoice id and each publishes `billing.invoice_created` with event id `inv-<id>`; the bill total and currency match; a missing bill returns 10504 | Unit + FVT |
| AC13 | **Given** auto-recharge enabled and mock payments disabled, **when** the runner runs with a balance below the threshold, **then** no intent is created; with mock payments enabled, top-ups are clamped to the remaining UTC-day cap and use idempotency key `auto:<account>:<unix>` | Unit + FVT |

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

## 6. Console Contract

| Page / component | Purpose | Key testids |
| --- | --- | --- |
| **Payments page** (`/admin/billing/payments`) | Channel table with add-channel dialog and enable/disable actions; payment intents (status, amount, channel, created) with create-intent dialog (account, amount, channel, reference, generated idempotency key, no-enabled-channel hint) and mock "simulate payment" | `payments-table`, `payment-channel-create-open`, `payment-channel-row-{id}`, `payment-channel-actions-{id}`, `payment-intent-create-open`, `payment-intent-row-{id}`, `payment-intent-account`, `payment-intent-amount`, `payment-intent-channel`, `payment-intent-reference`, `payment-intent-idempotency-key`, `payment-intent-create-submit`, `payment-intent-pay-{id}`, `payment-intent-status-{id}` |
| **Invoices page** (`/admin/billing/invoices`) | Invoice list (period, total, status), generate-by-organization-and-month dialog, download, mark paid and void row actions | `invoices-table`, `invoice-row-{id}`, `invoice-generate-open`, `invoice-organization`, `invoice-month`, `invoice-generate-submit`, `invoice-download-{id}`, `invoice-mark-paid-{id}`, `invoice-void-{id}` |
| **Account quota dialog / detail** | Auto-recharge fields (enabled, threshold, top-up, daily cap) in the quota dialog; a read-only auto-recharge summary on the account detail | `quota-auto-recharge-enabled`, `quota-auto-recharge-threshold`, `quota-auto-recharge-topup`, `quota-auto-recharge-daily-cap`, `quota-submit`, `detail-auto-recharge-state`, `detail-auto-recharge-threshold`, `detail-auto-recharge-topup`, `detail-auto-recharge-daily-cap` |

Empty states: Payments shows "No payment intents yet"; Invoices shows "No invoices yet"; the create-intent channel select shows "No enabled payment channels are available" when none is enabled, and auto-recharge validation surfaces inline. Color language: pending intent = amber, paid = green, failed = red; invoice status is displayed as issued, paid, or void.
