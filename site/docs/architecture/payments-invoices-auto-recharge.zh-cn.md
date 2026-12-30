# 支付、发票与自动充值 — 架构与详细设计

| 属性 | 内容 |
| --- | --- |
| 功能点 | 支付、发票与自动充值 |
| 文档范围 | 功能 #14 的架构与详细设计：带模拟渠道与 Stripe、微信支付、支付宝真实渠道的支付渠道注册表、幂等的支付意图流程与签名回调、从已结算账单生成并下载发票、以及带每日上限的按账户自动充值阈值规则，构建在余额/配额账户核心（功能 #8）之上 |
| 所属模块 | `billing`（支付渠道、支付意图、发票、自动充值 runner）、`web`（管理控制台支付/发票页面） |
| 相关文档 | [需求分析与 UI/UX 设计](../design/payments-invoices-auto-recharge.md) · [余额（预付）与配额（后付）](./balance-quota.md) — 本功能构建的账户核心（其非目标将支付、发票与自动充值延后至此）· [模型 × 卡型价格矩阵与阶梯定价](./pricing.md) — 本功能开票所依据的计费引擎与账单 |
| 状态 | 已实现 |

---

## 1. 概述与目标

功能 #8 交付了账户核心：按组织的预付/后付账户、带幂等键的充值与退款、结算时扣款、推理门控，以及只追加的交易台账。平台仍然无法做到的是自动收款。本功能增加支付面：**支付渠道**（为预付账户注资的方式）、**发票**（组织可下载的按周期计费单据）、以及**自动充值**（当余额低于阈值时自动为预付账户充值）。

**目标**：带可显式开启模拟渠道的支付渠道注册表，以及可用的真实 PSP 适配器（Stripe Checkout、微信支付 v3 Native、支付宝预下单）；支付意图流程（创建 → 渠道跳转/二维码 → 回调验签 → 幂等入账）；从已结算账单生成并下载发票及标记已支付/作废迁移；按账户的自动充值阈值规则与每日上限；支付、发票与自动充值配置的控制台页面；激活新增错误码。

**非目标**（延后）：通过支付渠道退款（功能 #8 的 `Refund` 仍是机制）；多币种与 FX（本版微信与支付宝仅支持 CNY）；催收；租户自助支付（v1 仅管理面）；发票邮件投递。

## 2. 架构决策

| # | 决策 | 理由 |
| --- | --- | --- |
| AD1 | **支付渠道是可插拔注册表** —— `payment_channels` 表（渠道 id、类型、显示名、配置、启用状态）与 `PaymentIntent` 流程：`CreatePaymentIntent` → 渠道跳转/二维码 → 渠道回调 → 幂等入账。内置的**模拟渠道**（`mock`）通过 `billing.payment.mockEnabled` **显式开启**（默认 false），仅开启时播种，禁用期间创建/支付会被拒绝。真实渠道通过适配器实现：**Stripe Checkout**（`type=stripe`）、**微信支付 v3 Native**（`type=wechat`）与**支付宝预下单**（`type=alipay`）。渠道凭据只写，并以 `billing.payment.secretEncryptionKey` 加密后存于 `payment_channels.config`；非敏感标识（app id、商户号、notify URL）保持可读 | 流程本身才是价值所在；但在一次 POST 上自动入账的模拟渠道不能默认启用；显式开启让 compose 演示自包含且不把生产变成免费加钱路径（设计 D1）。同一适配器契约验证各渠道的创建、跳转/二维码、回调与幂等入账路径 |
| AD2 | **支付意图恰好入账一次** —— `payment_intents` 表（意图 id、账户 id、金额分、渠道、状态、幂等键、引用、创建/支付/过期时间戳）；渠道回调将其标记为已支付并写入一条 `recharge` 交易（复用功能 #8 的幂等键机制） | 镜像功能 #8 的充值幂等；重试的回调不会重复入账（设计 D2） |
| AD3 | **发票由账单派生** —— `invoices` 表（发票 id、文本账单键、组织 id、周期、总金额分、币种、状态、开具/支付时间戳）；`ListInvoices`/`GetInvoice`/`DownloadInvoice` RPC，以及 `GenerateInvoice`、`MarkInvoicePaid`、`VoidInvoice`。`GenerateInvoice` 从计费记录计算 UTC 月账单，并按确定性文本账单键 `<organizationId>:<monthStartUnix>` 每个 `(organization, month)` 至多创建一张发票，该键存储在 `bill_id varchar(128)`；状态为 `issued`/`paid`/`void`。标记已支付与作废是状态迁移，已支付与已作废互斥（10515） | 账单是事实来源，发票是其上的呈现层；账单键让生成幂等，显式状态迁移保持文档可审计（设计 D3） |
| AD4 | **自动充值是一条按账户的阈值规则** —— 账户上的 `auto_recharge` 字段（启用、阈值分、充值分、每日上限分）；runner 仅在 `billing.autoRecharge.enabled` 与 `billing.payment.mockEnabled` 同时为真时注册，检查预付账户，当余额低于阈值且 UTC 当日上限未耗尽时发起充值支付意图，并将金额钳制到剩余上限。意图键 `auto:<account>:<unix>`、引用 `auto-recharge`、流水来源 `auto_recharge`；无启用的模拟渠道时不执行操作 | 有界、可预测的充值；每日上限防止失控支出，受模拟开关约束可避免遗留无法支付的待处理意图（设计 D4） |
| AD5 | **新增错误码** —— `CodePaymentChannelInvalid`、`CodePaymentIntentInvalid`、`CodeInvoiceNotFound`、`CodeAutoRechargeInvalid`、`CodeInvoiceInvalid`（10515）、`CodePaymentProviderError`（10517） | 校验、不存在、非法状态迁移与真实 PSP 调用失败保持区分，镜像功能 #8 的模式（设计 D5） |
| AD6 | **模拟渠道可显式开启且是一等公民** —— 仅当 `billing.payment.mockEnabled` 为 true 时播种；其 `:pay` 回调是同步、幂等的入账。真实 PSP 适配器实现与模拟渠道相同的支付意图/入账契约，但通过 PSP 托管支付与签名回调结算 | 接口即契约，模拟渠道证明它；显式播种避免模拟渠道成为意外的入账路径，同时 compose 可显式开启 |
| AD7 | **真实 PSP 凭据静态加密、回调只验签不依赖会话** —— `billing.payment.secretEncryptionKey` 是渠道凭据的 AES-256-GCM 主密钥（Chart 生成并保存）；所有渠道凭据只写。公开 `POST /api/v1/billing/payment-callbacks/{channel}` 由对应的 `paymentProvider` 适配器验证原始请求（Stripe 的 `Stripe-Signature`、微信的平台证书签名加 API v3 资源解密、支付宝的 RSA2 表单签名），随后校验意图、渠道、金额、币种，并在同一事务完成状态迁移与充值；未知事件按渠道返回 2xx 应答 | PSP 不可能携带管理员会话；签名是回调的真实性边界。与管理员 API 分离、原始请求体不转码，满足各渠道的签名与幂等语义（设计 D6） |

## 3. 组件设计

```mermaid
flowchart TD
    subgraph cp["控制面"]
        direction TB
        CGW["控制网关 (grpc-gateway)<br/>HTTP 管理 API"]
        BILL["billing 模块<br/>accounts · transactions · payment_channels (新)<br/>payment_intents (新) · invoices (新)<br/>auto-recharge runner (新)"]
        PG[("PostgreSQL<br/>payment_channels · payment_intents · invoices (新)<br/>accounts · transactions")]
        CGW --> BILL
        BILL --> PG
    end
    ADMIN["管理控制台<br/>支付 · 发票 · 账户自动充值"]
    ADMIN --> CGW
```

| 组件 | 在本功能中的职责 |
| --- | --- |
| 控制网关（`grpc-gateway`） | 支付/发票 RPC 在 `/api/v1/admin/billing` 下的 HTTP/JSON 门面；透传 `X-Organization-Id` 为 gRPC metadata |
| `billing` 模块（`services/billing`） | 支付渠道注册表、支付意图流程、发票生成/下载/状态迁移、自动充值 runner |
| PostgreSQL | `payment_channels`、`payment_intents`、`invoices` 表（新）；`accounts`/`transactions` 增加自动充值字段 |
| 控制台 | 支付页、发票页、账户配额对话框中的自动充值控件与账户详情中的摘要 |

### 3.1 文件布局与函数级职责

| 模块 | 文件 | 内容 |
| --- | --- | --- |
| `services/billing` | `payment_model.go` | GORM 模型 `PaymentChannel`、`PaymentIntent`、`Invoice` + `TableName`；意图含 `currency`、`pay_url`、`provider_ref` |
| | `payment_repository.go` | `PaymentRepository`：`SeedMockChannel`（按模拟配置门控）、`CreateChannel`、`ListChannels`、`FindChannel`、`SetChannelEnabled`、`CreateIntent`、`FindIntentByIdempotencyKey`、`FindIntentByID`、`FindIntentByProviderRef`、`UpdateIntentCheckout`、`MarkIntentPaidAtomic`（单事务 pending→paid）、`MarkIntentPaidAtomicFromProvider`（允许 failed/expired→paid）、`MarkIntentTerminalFromProvider`、`ListIntents` |
| | `payment_config.go` | 渠道路由/运行时配置、渠道凭据加密解密（AES-256-GCM）、渠道输入校验、`HTTPRoutes` 公共路由 |
| | `payment_stripe.go` | Stripe 适配器：`POST /v1/checkout/sessions`、零小数币种最小单位换算、`Stripe-Signature` 原始体验签、事件映射 |
| | `payment_wechat.go` | 微信支付 v3 Native 适配器：`POST /v3/pay/transactions/native` 与商户 RSA 授权、按平台证书验证回调头、AES-256-GCM 资源解密、事件映射 |
| | `payment_alipay.go` | 支付宝适配器：`alipay.trade.precreate`、RSA2 请求签名、RSA2 回调验签、事件映射 |
| | `payment_keys.go` | 微信与支付宝适配器共用的 RSA PEM 解析与签验辅助函数 |
| | `payment_callback.go` | 公共回调处理器：读取原始请求体、解析渠道配置、验签、解析意图、金额/币种/渠道校验、幂等状态迁移与入账 |
| | `payment_service.go` | RPC：`CreatePaymentChannel`（mock/stripe/微信/支付宝配置写入）、`ListPaymentChannels`、`EnablePaymentChannel`、`DisablePaymentChannel`、`CreatePaymentIntent`（各渠道分支、幂等重放/冲突、渠道下单创建）、`PayPaymentIntent`/`completePaymentIntent`（仅 mock）、`ListPaymentIntents`；全部支付 RPC 要求平台管理员 |
| | `invoice_repository.go` | `InvoiceRepository`：`GenerateFromBill`（按账单键 `<organizationId>:<monthStartUnix>` 幂等）、`FindInvoiceByID`、`ListInvoices`、`MarkPaid`、`Void`、`DownloadContent` |
| | `invoice_service.go` | RPC：`GenerateInvoice`（计算月账单，每次调用发布 `billing.invoice_created`）、`ListInvoices`、`GetInvoice`、`DownloadInvoice`、`MarkInvoicePaid`（实际转为 paid 时发出一次 `billing.invoice_paid`）、`VoidInvoice` |
| | `auto_recharge_runner.go` | `AutoRechargeRunner`（server.Runner，ticker）+ 为测试抽取的 `RunOnce(ctx)`；`autoRechargeOne` 检查 UTC 当日上限、钳制充值额、创建模拟渠道意图（`auto:<account>:<unix>`，引用 `auto-recharge`），并以来源 `auto_recharge` 自动支付 |
| | `account_model.go` | `Account` 增加自动充值字段：`AutoRechargeEnabled`、`AutoRechargeThresholdCents`、`AutoRechargeTopupCents`、`AutoRechargeDailyCapCents` |
| | `account_repository.go` | `AutoRechargeCandidates`（预付、启用、低于阈值）与 `AutoRechargedSinceCents`（按 `auto_recharge` 充值交易汇总 UTC 当日已用额度） |
| `proto/taas/billing/v1` | `billing.proto` | 新增：支付/发票 RPC 与消息（第 5 节） |
| `pkg/errors` + `pkg/config` | `codes.go`/`messages.go`；`api.go`/`configuration.go` | 新增错误码；`billing.autoRecharge` 下的 `BillingAutoRechargeConfig{Enabled, Interval}` 与 `billing.payment` 下的 `BillingPaymentConfig{MockEnabled}` |
| `pkg/server` | `server.go`/`service_http.go` | `ServiceWithHTTPRoutes` 与 `RegisterServiceHTTPRoutes`：把无法经 gRPC-JSON 转码的原始 HTTP 路由（支付回调）挂到网关 mux |
| `apps/taas-server` + `web/src` + `test` | `main.go`；`pages/BillingPaymentsPage.tsx`、`pages/BillingInvoicesPage.tsx`、`pages/AccountsPage.tsx`；`fvt/payments_fvt_test.go`/`e2e/tests/paymentsInvoices.js` | `srv.Init()` 在网关初始化时注册服务原始 HTTP 路由；仅在自动充值与模拟支付同时启用时注册自动充值 runner；控制台页面；第 8 节 |

### 3.2 配置新增

| 键 | 默认 | 描述 |
| --- | --- | --- |
| `billing.autoRecharge.enabled` | `true` | 自动充值 runner 是否注册（仍需模拟支付启用） |
| `billing.autoRecharge.interval` | `1m` | runner 的 tick 间隔 |
| `billing.payment.mockEnabled` | `false` | 启用模拟渠道：启动时播种并允许创建/支付模拟意图。compose 栈为本地演示设为 true（`BILLING_PAYMENT_MOCK_ENABLED`） |
| `billing.payment.secretEncryptionKey` | 空（Chart 生成） | 支付渠道凭据的 AES-256-GCM 主密钥；为空时回退到基于 MQ namespace 的开发密钥，生产必须提供稳定值（`CONFIG_BILLING_PAYMENT_SECRETENCRYPTIONKEY`） |

### 3.3 控制台约定（为开发者 agent 钉死）

| 页面 / 组件 | 用途 | 关键 testid |
| --- | --- | --- |
| **支付页**（`/admin/billing/payments`） | 渠道表含添加渠道对话框、渠道 ID/Webhook 路径与启用/禁用；添加渠道对话框支持 mock、Stripe、微信支付与支付宝，暴露各渠道凭据、返回地址与 notify URL 提示；支付意图含创建意图对话框与 mock "模拟支付"、Stripe "前往支付"或微信/支付宝二维码链接 | `payments-table`、`payment-channel-create-open`、`payment-channel-row-{id}`、`payment-channel-actions-{id}`、`payment-channel-webhook-{id}`、`payment-channel-id`、`payment-channel-type`、`payment-channel-display-name`、`payment-stripe-secret-key`、`payment-stripe-webhook-secret`、`payment-stripe-success-url`、`payment-stripe-cancel-url`、`payment-stripe-webhook-path`、`payment-wechat-app-id`、`payment-wechat-mch-id`、`payment-wechat-merchant-serial`、`payment-wechat-private-key`、`payment-wechat-api-v3-key`、`payment-wechat-platform-serial`、`payment-wechat-platform-cert`、`payment-wechat-webhook-path`、`payment-alipay-app-id`、`payment-alipay-private-key`、`payment-alipay-public-key`、`payment-alipay-webhook-path`、`payment-intent-create-open`、`payment-intent-row-{id}`、`payment-intent-account`、`payment-intent-amount`、`payment-intent-channel`、`payment-intent-reference`、`payment-intent-idempotency-key`、`payment-intent-create-submit`、`payment-intent-pay-{id}`、`payment-intent-status-{id}` |
| **发票页**（`/admin/billing/invoices`） | 发票列表显示组织名称与 ID、周期、总额与状态，并带组织列；生成对话框的组织选择器从组织目录加载，展示目标组织的名称与 ID；下载按响应内容类型保存为 HTML 或 JSON 文件并显示成功反馈，而非浏览器弹窗；标记已支付与作废行操作 | `invoices-table`、`invoice-row-{id}`、`invoice-generate-open`、`invoice-organization`、`invoice-month`、`invoice-generate-submit`、`invoice-download-{id}`、`invoice-mark-paid-{id}`、`invoice-void-{id}` |
| **账户配额对话框 / 详情** | 配额对话框中的自动充值字段（启用、阈值、充值、每日上限）；账户详情上的只读自动充值摘要 | `quota-auto-recharge-enabled`、`quota-auto-recharge-threshold`、`quota-auto-recharge-topup`、`quota-auto-recharge-daily-cap`、`quota-submit`、`detail-auto-recharge-state`、`detail-auto-recharge-threshold`、`detail-auto-recharge-topup`、`detail-auto-recharge-daily-cap` |

## 4. 数据模型

### 4.1 `payment_channels` 表

| 列 | PostgreSQL 类型 | 约束 | 描述 |
| --- | --- | --- | --- |
| `id` | `varchar(64)` | PRIMARY KEY | 渠道 id（`mock` 或平台管理员定义的渠道 id） |
| `type` | `varchar(32)` | NOT NULL | `mock`、`stripe`、`wechat` 或 `alipay` |
| `display_name` | `varchar(128)` | NOT NULL | 人类可读名称 |
| `config` | `text` | | 渠道配置 JSON（mock 为空）；渠道凭据（Stripe Secret Key/Webhook Secret、微信商户私钥/API v3 密钥、支付宝商户私钥）为 AES-256-GCM 密文，任何 RPC 不回显；非敏感标识与微信平台证书保持可读 |
| `enabled` | `boolean` | NOT NULL 默认 true | 渠道是否接受新意图 |
| `created_at` | `timestamptz` | NOT NULL | 创建时间 |

### 4.2 `payment_intents` 表

| 列 | PostgreSQL 类型 | 约束 | 描述 |
| --- | --- | --- | --- |
| `id` | `uuid` | PRIMARY KEY | 服务端生成的 UUID v4 |
| `account_id` | `uuid` | NOT NULL，索引 | 被注资的账户 |
| `amount_cents` | `bigint` | NOT NULL，> 0 | 支付金额 |
| `channel` | `varchar(64)` | NOT NULL | 渠道 id |
| `status` | `varchar(16)` | NOT NULL | `pending` / `paid` / `failed` / `expired` |
| `idempotency_key` | `varchar(128)` | NOT NULL，唯一 | 重放防护 |
| `reference` | `varchar(255)` | | 自由文本备注 |
| `currency` | `varchar(8)` | | 意图创建时的 ISO 4217 币种 |
| `pay_url` | `text` | | PSP 托管支付地址（mock 为控制台 `:pay` 路径） |
| `provider_ref` | `varchar(255)` | 索引 | PSP Checkout Session 标识 |
| `created_at` | `timestamptz` | NOT NULL | 创建时间 |
| `paid_at` | `timestamptz` | | 支付时间 |

### 4.3 `invoices` 表

| 列 | PostgreSQL 类型 | 约束 | 描述 |
| --- | --- | --- | --- |
| `id` | `uuid` | PRIMARY KEY | 服务端生成的 UUID v4 |
| `bill_id` | `varchar(128)` | NOT NULL，唯一 | 确定性文本账单键 `<organizationId>:<monthStartUnix>`（每个 `(org, month)` 一张发票） |
| `organization_id` | `varchar(64)` | NOT NULL，索引 | 被开票的组织 |
| `period_start` | `bigint` | NOT NULL | 账单周期开始（unix） |
| `period_end` | `bigint` | NOT NULL | 账单周期结束（unix） |
| `total_cents` | `bigint` | NOT NULL | 账单总额 |
| `currency` | `varchar(8)` | NOT NULL | 平台币种 |
| `status` | `varchar(16)` | NOT NULL | `issued` / `paid` / `void` |
| `issued_at` | `timestamptz` | NOT NULL | 开具时间 |
| `paid_at` | `timestamptz` | | 支付时间 |

`bill_id` 保存的是确定性文本键，而非 UUID。AutoMigrate 之前，`Migrate` 与 `MigrateSchemaForFVT` 都会执行 `migrateInvoiceBillIDColumn`：当 `invoices` 表及其 `bill_id` 列已存在，且 PostgreSQL 报告该列类型包含 `uuid` 时，执行 `ALTER TABLE invoices ALTER COLUMN bill_id TYPE varchar(128) USING bill_id::text`。全新安装与 SQLite 跳过该转换，因此对已完成迁移的数据库该迁移是幂等的。

### 4.4 账户自动充值字段

`accounts` 增加：`auto_recharge_enabled`（bool）、`auto_recharge_threshold_cents`（bigint）、`auto_recharge_topup_cents`（bigint）、`auto_recharge_daily_cap_cents`（bigint）。全部默认 0/false；后付账户忽略它们。

## 5. API 设计

所有 RPC 属于 **`taas.billing.v1.BillingService`**，在 `/api/v1/admin/billing/*` 下提供（管理面）。

| RPC | HTTP | 状态 | 用途 |
| --- | --- | --- | --- |
| `CreatePaymentChannel` | `POST /api/v1/admin/billing/payment-channels` | **新** | 注册渠道 |
| `ListPaymentChannels` | `GET /api/v1/admin/billing/payment-channels` | **新** | 列出渠道 |
| `EnablePaymentChannel` | `POST .../payment-channels/{channel_id}:enable` | **新** | 启用 |
| `DisablePaymentChannel` | `POST .../payment-channels/{channel_id}:disable` | **新** | 停用 |
| `CreatePaymentIntent` | `POST /api/v1/admin/billing/payment-intents` | **新** | 创建意图 |
| `PayPaymentIntent` | `POST .../payment-intents/{intent_id}:pay` | **新** | 模拟渠道支付 |
| `ListPaymentIntents` | `GET /api/v1/admin/billing/payment-intents` | **新** | 列出意图 |
| `GenerateInvoice` | `POST /api/v1/admin/billing/invoices` | **新** | 按组织与 UTC 计费月生成 |
| `ListInvoices` | `GET /api/v1/admin/billing/invoices` | **新** | 列出发票 |
| `GetInvoice` | `GET .../invoices/{invoice_id}` | **新** | 单张发票 |
| `DownloadInvoice` | `GET .../invoices/{invoice_id}:download` | **新** | 下载文档 |
| `MarkInvoicePaid` | `POST .../invoices/{invoice_id}:mark-paid` | **新** | `issued → paid` 迁移；发出一次 `billing.invoice_paid` |
| `VoidInvoice` | `POST .../invoices/{invoice_id}:void` | **新** | `issued → void` 迁移 |

支付渠道与支付意图的管理 RPC 都要求平台管理员。真实渠道回调不是管理员 RPC：它由服务级原始 HTTP 路由提供为公开 `POST /api/v1/billing/payment-callbacks/{channel}`，仅接受 POST，按签名认证，不经过 gRPC-JSON 转码（避免改写原始请求体）。

## 6. 时序流程

### 6.1 支付意图（模拟渠道）

```mermaid
sequenceDiagram
    autonumber
    actor Admin as 平台管理员
    participant Console as 管理控制台
    participant Bill as billing 模块
    participant DB as PostgreSQL

    Admin->>Console: 打开支付页，创建支付意图
    Console->>Bill: CreatePaymentIntent(account, amount, channel=mock)
    Bill->>DB: INSERT payment_intent (pending)
    Bill-->>Console: 返回带 pay_url 的意图
    Console->>Bill: POST payment-intents/{id}:pay（模拟，模拟渠道）
    Bill->>DB: 标记意图已支付，INSERT recharge 交易（幂等）
    Bill-->>Console: 意图已支付，余额入账（不发发票事件）
```

### 6.2 自动充值

```mermaid
sequenceDiagram
    autonumber
    participant Runner as AutoRechargeRunner
    participant Bill as billing 模块
    participant DB as PostgreSQL

    Runner->>Bill: RunOnce（仅在自动充值 + 模拟支付均启用时注册）
    Bill->>DB: SELECT accounts WHERE mode=prepaid AND auto_recharge_enabled AND balance < threshold
    Bill->>Bill: 对每个账户计算 UTC 当日已用；上限耗尽则停止，否则将充值额钳制到剩余上限
    Bill->>DB: INSERT payment_intent (pending)
    Bill->>Bill: 经启用的模拟渠道自动支付（键 auto:<account>:<unix>，引用 auto-recharge）
    Bill->>DB: 标记已支付，INSERT recharge 交易
```

### 6.3 真实渠道（Stripe Checkout、微信支付、支付宝）

```mermaid
sequenceDiagram
    autonumber
    actor Admin as 平台管理员
    participant Console as 管理控制台
    participant Bill as billing 模块
    participant Stripe as Stripe API
    participant DB as PostgreSQL

    Admin->>Console: 添加 Stripe 渠道（Secret Key、Webhook Secret、返回地址）
    Console->>Bill: CreatePaymentChannel(type=stripe)
    Bill->>DB: INSERT payment_channels（密钥密文）
    Admin->>Console: 创建支付意图
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>Stripe: POST /v1/checkout/sessions（Idempotency-Key）
    Stripe-->>Bill: Checkout Session id + url
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref, currency)
    Bill-->>Console: pending 意图（pay_url）
    Admin->>Stripe: 在托管页面完成支付
    Stripe->>Bill: POST /api/v1/billing/payment-callbacks/{channel}（Stripe-Signature）
    Bill->>Bill: 验证签名、意图/渠道/金额/币种
    Bill->>DB: pending/failed/expired → paid + recharge（单事务）
    Bill-->>Stripe: 2xx（重复投递幂等）
```

```mermaid
sequenceDiagram
    autonumber
    actor Admin as 平台管理员
    participant Console as 管理控制台
    participant Bill as billing 模块
    participant PSP as 微信支付 / 支付宝
    participant DB as PostgreSQL

    Admin->>Console: 添加二维码渠道（凭据与 notify URL）
    Console->>Bill: CreatePaymentChannel(type=wechat|alipay)
    Bill->>DB: INSERT payment_channels（凭据密文）
    Admin->>Console: 创建 CNY 支付意图
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>PSP: POST /v3/pay/transactions/native 或 alipay.trade.precreate
    PSP-->>Bill: code_url 或 qr_code
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref)
    Bill-->>Console: pending 意图（二维码）
    Admin->>PSP: 扫码支付
    PSP->>Bill: POST /api/v1/billing/payment-callbacks/{channel}
    Bill->>Bill: 验证渠道签名、按需解密、校验金额/币种
    Bill->>DB: pending/failed/expired → paid + recharge（单事务）
    Bill-->>PSP: 渠道对应的成功应答
```

## 7. 错误处理

| 条件 | 码 | 常量 |
| --- | --- | --- |
| 未知/停用的支付渠道 | **10511** | `CodePaymentChannelInvalid` |
| 无效支付意图（非正金额、未知账户、幂等键复用） | **10512** | `CodePaymentIntentInvalid` |
| 未知发票 | **10513** | `CodeInvoiceNotFound` |
| 无效自动充值规则（负阈值/充值/上限） | **10514** | `CodeAutoRechargeInvalid` |
| 非法发票状态迁移（支付已作废发票、作废已支付发票） | **10515** | `CodeInvoiceInvalid` |
| 真实 PSP 请求/响应失败（网络、鉴权、HTTP 非 2xx、响应缺字段） | **10517** | `CodePaymentProviderError` |

## 8. 验收标准可追溯性

| AC | 机制 | 验证 |
| --- | --- | --- |
| AC1 创建意图，尚未入账 | `CreatePaymentIntent` 插入 `pending` 意图；无 recharge 交易 | 单元 + FVT |
| AC2 模拟支付恰好入账一次 | `PayPaymentIntent` 标记已支付并写入一条 recharge 交易 | 单元 + FVT |
| AC3 重试回调幂等 | 意图状态守卫 + recharge 幂等键 | 单元 |
| AC4 从账单生成发票，幂等 | `GenerateInvoice` 计算月账单；唯一账单键 `<organizationId>:<monthStartUnix>` 保证每个 `(org, month)` 一张发票 | 单元 + FVT |
| AC5 下载返回文档 | `DownloadInvoice` 返回 JSON/HTML 呈现 | FVT |
| AC6 自动充值受每日上限约束 | `AutoRechargeRunner.RunOnce` 发起受上限约束的意图 | 单元 + FVT |
| AC7 支付页渲染 | 控制台支付页 | E2E |
| AC8 发票页渲染 | 控制台发票页；生成时从组织目录按名称与 ID 选择组织，列表显示组织名称与 ID，下载按内容类型保存为 HTML 或 JSON 并显示成功反馈 | E2E |
| AC9 自动充值控件渲染 | 账户详情页 | E2E |
| AC10 模拟渠道显式开启 | 仅当 `billing.payment.mockEnabled` 时启动播种 `mock`；禁用时创建/支付模拟渠道返回 10511；compose 设置 `BILLING_PAYMENT_MOCK_ENABLED=true` | 单元 + FVT |
| AC11 发票状态迁移 | `MarkInvoicePaid` 将 issued→paid 并仅发出一次 `billing.invoice_paid`（`inv-paid-<id>`）；重放为空操作；作废已支付发票或支付已作废发票返回 10515 | 单元 + FVT |
| AC12 发票生成事件 | 两次调用返回同一发票，且每次以 `inv-<id>` 发出 `billing.invoice_created`；无账单返回 10504 | 单元 + FVT |
| AC13 自动充值门控与上限 | 仅两个开关均开启时注册 runner；充值额钳制到 UTC 当日剩余上限并使用键 `auto:<account>:<unix>` | 单元 + FVT |
| AC14 Stripe 渠道配置 | 平台管理员创建 `stripe` 渠道时校验 Secret Key/Webhook Secret/成功返回地址，密钥加密存储且不回显，返回 Webhook 路径；非管理员返回 10036；配置缺失/非法返回 10511 | 单元 + FVT + E2E |
| AC15 Stripe 意图创建 | `CreatePaymentIntent` 调用 Checkout Sessions API，保存 `pay_url`/`provider_ref` 后返回 pending；同键重放不重复创建；PSP 失败返回 10517 并保留可用同一幂等键重试的 pending；账户在回调前不入账 | 单元 + FVT |
| AC16 真实回调 | 通过 `Stripe-Signature` 原始体验签、5 分钟时间窗、金额/币种/渠道一致性校验；`paid` 事件单事务入账一次；重复事件幂等；`unpaid` 等待 async 成功；failed/expired 状态迁移；停用渠道不影响既有意图 | 单元 + FVT |
| AC17 Stripe 控制台 | 添加渠道表单展示 Stripe 字段、Webhook 端点与订阅事件；意图列表对真实渠道显示"前往支付"；渠道行展示 Webhook 路径 | E2E |
| AC18 微信支付与支付宝 | 微信 Native 与支付宝预下单生成支付并保存二维码载荷；回调验证渠道签名（微信另需解密资源）并恰好入账一次；渠道凭据加密且不回显；控制台暴露各渠道字段与回调地址 | 单元 + E2E |

## 9. 发布与升级说明

1. **部署顺序**：单一二进制（`taas-server`）。proto 重新生成、新表（AutoMigrate）、runner 与控制台一起发布。
2. **数据库**：三张新表（`payment_channels`、`payment_intents`、`invoices`）与四个新 `accounts` 列，经 GORM AutoMigrate（增量）。保留一步手写 PostgreSQL DDL：§4.3 所述、AutoMigrate 之前幂等执行的 `bill_id` `uuid` → `varchar(128)` 转换；全新安装与 SQLite 跳过。
3. **播种**：仅当 `billing.payment.mockEnabled` 为 true 时于启动播种 mock 渠道（生产默认 false；compose 通过 `BILLING_PAYMENT_MOCK_ENABLED` 开启）。自动充值 runner 仅在自动充值与模拟支付均启用时注册。
4. **真实渠道**：Chart 生成/复用 `payment-secret-encryption-key` 并在未通过 `secretConfig` 提供时注入 `CONFIG_BILLING_PAYMENT_SECRETENCRYPTIONKEY`；生产必须提供稳定主密钥。管理员在控制台添加 Stripe 渠道并把它显示的 Webhook 端点注册到 Stripe，订阅 `checkout.session.completed`、`checkout.session.async_payment_succeeded`、`checkout.session.async_payment_failed`、`checkout.session.expired`。微信渠道需登记 app id 与商户凭据、保存平台证书并配置 notify URL；支付宝渠道需提供 app id、商户私钥、支付宝公钥与 notify URL。微信与支付宝意图必须使用 CNY。回调端点必须公网可达，生产必须 HTTPS。
5. **向后兼容**：现有账户默认禁用自动充值；mock 行为仅在显式开启时生效；新增意图字段通过 GORM AutoMigrate 增量添加，旧 mock 意图按 `channel=mock` 回退生成 `pay_url`。

## 10. 官方文档依据

- Checkout Sessions 创建（`POST /v1/checkout/sessions`、`mode=payment`、`success_url`/`cancel_url`、`client_reference_id`、`metadata`、幂等键）：[Stripe API](https://docs.stripe.com/api/checkout/sessions/create)
- 托管 Checkout 的履行与事件类型（`checkout.session.completed`、`checkout.session.async_payment_succeeded`、`checkout.session.async_payment_failed`、`checkout.session.expired`）：[Fulfill orders](https://docs.stripe.com/checkout/fulfillment)
- 原始请求体验签、`t`/`v1` 解析、5 分钟时间窗、多签名与调试字段处理：[Webhook signatures](https://docs.stripe.com/webhooks#verify-manually)
- 幂等重试语义：[Idempotent requests](https://docs.stripe.com/api/idempotent_requests)
- 金额最小单位与零小数币种：[Supported currencies](https://docs.stripe.com/currencies)
- 微信支付 v3 Native 下单（`POST /v3/pay/transactions/native`）、商户请求签名与回调验签：[WeChat Pay API v3](https://pay.weixin.qq.com/docs/merchant/apis/native-payment/direct-jsons/native-create.html) 与 [签名验证](https://pay.weixin.qq.com/docs/merchant/development/interface-rules/signature-verification.html)
- 支付宝预下单（`alipay.trade.precreate`）、RSA2 签名与异步通知验签：[支付宝开放平台](https://opendocs.alipay.com/open/02ekfg)
