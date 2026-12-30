# 支付、发票与自动充值 — 需求分析与 UI/UX 设计

| 属性 | 内容 |
| --- | --- |
| 功能点 | 支付、发票与自动充值 |
| 文档范围 | 计费模块支付面的需求分析与 UI/UX 设计：支付渠道、发票生成与下载、自动充值阈值规则，构建在余额/配额账户核心（功能 #8）之上 |
| 所属模块 | `billing`（支付意图、发票、自动充值规则）、`web`（管理控制台支付/发票页面） |
| 相关文档 | [架构设计](./architecture.md) — §2.6 `billing` · [余额（预付）与配额（后付）](./balance-quota.md) — 本功能构建的账户核心（其非目标将支付、发票与自动充值延后至此）· [模型 × 卡型价格矩阵与阶梯定价](./pricing.md) — 本功能开票所依据的计费引擎与账单 |
| 状态 | 已实现 |

---

## 1. 背景

功能 #8 交付了账户核心：按组织的预付/后付账户、带幂等键的充值与退款、结算时扣款、推理门控，以及只追加的交易台账。平台仍然无法做到的是**自动收款**：充值仍是管理员手动操作，没有支付渠道，不为计费周期生成发票，预付账户耗尽后只能等运维手动充值。本功能增加支付面：**支付渠道**（为预付账户注资的方式）、**发票**（组织可下载的按周期计费单据）、以及**自动充值**（当余额低于阈值时自动为预付账户充值）。

### 1.1 同类产品如何处理支付与开票

| 产品 | 支付渠道 | 开票 | 自动充值 |
| --- | --- | --- | --- |
| **OpenAI Platform** | 绑定卡；企业开票 | 按用量开票；可下载 | 企业套餐自动充值 |
| **Anthropic Console** | 绑定卡 | 月度发票 | 自动充值阈值 |
| **SiliconFlow** | 支付宝/微信充值 | 按需开票 | 仅手动充值 |
| **Together AI** | 绑定卡（团队） | 月度发票 | 绑定卡，无阈值 |
| **百度千帆** | 企业结算 | 月度发票 | 套餐购买 |
| **阿里云百炼** | 控制台充值（支付宝/微信/卡） | 月度发票 | 阈值自动充值 |

### 1.2 提炼的模式与决策

值得采纳的模式：(1) **支付意图是幂等的** —— 支付渠道回调必须恰好入账一次，复用功能 #8 的充值幂等键模式；(2) **发票由账单派生** —— 功能 #5 的账单是事实来源，发票是其可展示、可下载的呈现；(3) **自动充值是一条阈值规则** —— 当余额低于下限时充值到目标值，并用每日上限约束敞口。

要避免的坑：浮点金额（功能 #8 已用整数分）；支付渠道重试导致重复入账；发票与账单不一致；无上限的自动充值（失控支出）。

**go-taas 的决策**：

| # | 决策 | 理由 |
| --- | --- | --- |
| D1 | **支付渠道是可插拔注册表** —— `payment_channels` 表（渠道 id、类型、显示名、配置、启用状态）与 `PaymentIntent` 流程：`CreatePaymentIntent` → 渠道跳转/二维码 → 渠道回调 → 幂等入账。内置一个**模拟渠道**，通过 `billing.payment.mockEnabled` **显式开启**（默认 **false**；compose 栈为本地演示设为 true）。真实渠道通过适配器实现：**Stripe Checkout**（`type=stripe`）使用 Checkout Sessions API 与 `Stripe-Signature`；**微信支付 v3 Native**（`type=wechat`）使用 Native 二维码下单、商户 RSA 签名及平台证书回调验签；**支付宝**（`type=alipay`）使用 `alipay.trade.precreate`、RSA2 签名与 RSA2 回调验签。渠道凭据是只写字段，经 `billing.payment.secretEncryptionKey` 加密后保存在 `payment_channels.config`；微信还保存 API v3 密钥与平台证书，而非敏感标识（app id、商户号、notify URL）保持可读以便诊断。微信与支付宝当前仅支持 CNY，多币种与 FX 仍延后 | 模拟渠道在一次裸 POST 上即可入账，因此默认开启会在生产形成免费加钱路径；显式开启让流程在 compose 可测而不把该风险带入生产。同一适配器契约覆盖各渠道：创建支付、对未修改的请求验签，再交由单一幂等入账路径结算意图 |
| D2 | **支付意图恰好入账一次** —— `payment_intents` 表（意图 id、账户 id、金额分、渠道、状态、幂等键、引用、创建/支付/过期时间戳）；渠道回调将其标记为已支付并写入一条 `recharge` 交易（复用功能 #8 的幂等键机制） | 镜像功能 #8 的充值幂等；重试的回调不会重复入账 |
| D3 | **发票由账单派生** —— `invoices` 表（发票 id、文本账单键 `bill_id varchar(128)`、组织 id、周期、总金额分、币种、状态、开具/支付时间戳）；`ListInvoices`/`GetInvoice`/`DownloadInvoice` RPC，以及按 `(organization, billing month)` 的 `GenerateInvoice`、`MarkInvoicePaid` 和 `VoidInvoice`。生成时由计费记录计算该月账单，并按确定性文本账单键 `<organizationId>:<monthStartUnix>` 每个 `(org, month)` 至多创建一张发票；状态为 `issued`、`paid` 或 `void`。重复标记已支付或作废是空操作；已支付发票不可作废，已作废发票不可标记已支付（10515） | 账单是事实来源，发票是其上的呈现层；账单键让生成幂等，显式状态迁移保持文档可审计。既有 PostgreSQL 安装会在 AutoMigrate 之前把旧 `uuid` 的 `bill_id` 升级为 `varchar(128)`（架构 §4.3） |
| D4 | **自动充值是一条按账户的阈值规则** —— 账户上的 `auto_recharge` 字段（启用、阈值分、充值分、每日上限分）；runner 仅在 `billing.autoRecharge.enabled` 与 `billing.payment.mockEnabled` 同时为真时注册，检查预付账户，当余额低于阈值时发起充值支付意图，除非 UTC 当日上限已耗尽。充值额会被钳制到当日剩余上限；意图使用幂等键 `auto:<account>:<unix>`、引用 `auto-recharge`、流水来源 `auto_recharge`；没有启用的模拟渠道时 runner 不执行任何操作 | 有界、可预测的充值；每日上限防止失控支出，且受模拟开关约束的 runner 不会遗留无法支付的意图 |
| D5 | **新增错误码** —— `CodePaymentChannelInvalid`、`CodePaymentIntentInvalid`、`CodeInvoiceNotFound`、`CodeAutoRechargeInvalid`、`CodeInvoiceInvalid`（10515）、`CodePaymentProviderError`（10517） | 校验、不存在、非法状态迁移与真实 PSP 调用失败保持区分，镜像功能 #8 的模式 |
| D6 | **真实渠道回调以签名认证，不依赖管理员会话** —— 公开 `POST /api/v1/billing/payment-callbacks/{channel}` 接收 PSP 回调。Stripe 按 `Stripe-Signature` 对原始请求体验签（`<timestamp>.<raw body>` 的 HMAC-SHA256，5 分钟时间窗，接受任一匹配的 `v1`，忽略 `v0` 与调试字段）；微信按 `Wechatpay-Signature` 头与渠道的平台证书验签，并用 API v3 密钥（AES-256-GCM）解密事件资源；支付宝对表单参数做 RSA2 验签。各适配器随后校验意图、渠道、金额与币种，同一事务完成 `pending/failed/expired → paid` 与充值，重复事件幂等。应答体按渠道区分（支付宝 `success`、微信 `{"code":"SUCCESS","message":"成功"}`、Stripe JSON） | PSP 不可能携带管理员会话；签名认证防止伪造回调。各 PSP 的签名与幂等语义要求不修改原始请求体、不能按事件到达顺序推断状态。控制面只可信地修改自己的意图与账本 |

## 2. 目标与非目标

**目标**：带可显式开启模拟渠道的支付渠道注册表，以及可用的真实 PSP 适配器（Stripe Checkout、微信支付 v3 Native、支付宝预下单）；支付意图流程（创建 → 渠道跳转/二维码 → 回调验签 → 幂等入账）；从已结算账单生成并下载发票，以及标记已支付/作废迁移；按账户的自动充值阈值规则与每日上限；支付、发票与自动充值配置的控制台页面；激活新增错误码。

**非目标**（延后）：通过支付渠道退款（功能 #8 的 `Refund` 仍是机制）；多币种与 FX（本版微信与支付宝仅支持 CNY）；催收；租户自助支付（v1 仅管理面）；发票邮件投递。

## 3. 角色

| 角色 | 描述 | 与支付的交互 |
| --- | --- | --- |
| **平台管理员** | 运行集群的运维 | 配置支付渠道、查看支付意图、生成发票、设置自动充值规则 |
| **组织管理员（未来）** | 租户侧管理员 | 将看到自己组织的发票与支付历史（按租户隔离） |
| **智能体 / SDK** | 程序化消费者 | 不直接受影响；受益于自动充值保持账户有资金 |

> 术语：消费侧调用方称为 **Agent**（英文）/「智能体」（中文），与仓库约定一致。

## 4. 用户旅程

| # | 旅程 | 步骤 |
| --- | --- | --- |
| J1 | **为预付账户注资** | 管理员打开支付页 → 添加或启用渠道（mock；或填写 Stripe Secret Key、Webhook 签名密钥、成功/取消返回地址的 `stripe` 渠道；或填写 app id、商户号、商户证书序列号、商户私钥、API v3 密钥、平台证书序列号与平台证书的 `wechat` 渠道；或填写 app id、商户私钥与支付宝公钥的 `alipay` 渠道）→ 点击"创建支付意图" → 选择预付账户、金额、渠道与引用（幂等键自动生成且只读）→ mock 渠道使用"模拟支付"，Stripe 渠道点击"前往支付"在 Stripe Checkout 完成付款，微信/支付宝渠道打开渠道提供的二维码支付链接 → 签名回调入账，意图标记为已支付 |
| J2 | **自动充值保持账户有资金** | 在自动充值与模拟渠道均启用时，管理员在账户配置阈值 $10、充值 $50、每日上限 $100 → 用量将余额耗至 $10 以下 → runner 在剩余额度内发起充值的支付意图 → 模拟渠道自动支付 → 余额入账 |
| J3 | **为计费周期开票** | 管理员打开发票页 → 从组织目录选择器按名称与 ID 选择组织并选计费月份 → 由计算出的账单生成发票 → 列表与发票一起显示组织名称与 ID → 下载（按响应内容类型保存为 HTML 或 JSON，并显示成功提示）→ 标记已支付或作废 → 发票与账单总额一致 |
| J4 | **审计一笔支付** | 审计员打开支付意图 → 看到渠道、金额、状态及其产生的充值交易 |

## 5. 功能需求与验收标准

### FR1 — 支付渠道

- **FR1.1** `CreatePaymentChannel`/`ListPaymentChannels`/`EnablePaymentChannel`/`DisablePaymentChannel` 管理渠道注册表（渠道 id、类型、显示名），并要求平台管理员角色。支持 `mock`、`stripe`、`wechat`（微信支付 v3 Native）与 `alipay`（支付宝预下单）四种类型：内置**模拟渠道**（`mock`）仅在 `billing.payment.mockEnabled` 为 true 时于启动时播种；生产保持 false，compose 栈通过 `BILLING_PAYMENT_MOCK_ENABLED=true` 开启。`stripe` 渠道创建要求非空的 Secret Key、Webhook 签名密钥、合法 HTTP(S) 成功返回地址；取消返回地址可选。`wechat` 渠道要求 app id、商户号、商户证书序列号、合法 RSA 商户私钥、32 字节 API v3 密钥、平台证书序列号、平台证书以及合法 HTTP(S) notify URL。`alipay` 渠道要求 app id、合法 RSA 商户私钥、支付宝公钥以及合法 HTTP(S) notify URL。所有渠道凭据只写，经 `billing.payment.secretEncryptionKey` 加密后保存在 `payment_channels.config`，任何 RPC 都不回显。创建成功返回 `webhook_path`（`/api/v1/billing/payment-callbacks/{channel_id}`）。创建渠道要求非空的 id、类型与显示名；未知类型或缺失/非法配置返回 10511。
- **FR1.2** `CreatePaymentIntent`（`POST /api/v1/admin/billing/payment-intents`）为预付账户创建意图：`amount_cents > 0`、非空 `channel`、非空调用方提供的 `idempotency_key`，可选 `reference`，并要求平台管理员角色。渠道必须存在且已启用，且仅当模拟支付开启时才接受模拟渠道（否则 10511）；非预付账户被拒绝（10512）。使用同一幂等键与相同的账户、金额、渠道、引用重放会返回原意图；以不同参数复用该键返回 10512。模拟渠道返回 `pay_url`（控制台 `:pay` 端点）；Stripe 渠道调用 Checkout Sessions API（`mode=payment`，使用平台币种的最小单位、意图 ID 作为 `client_reference_id` 与 metadata、渠道配置的成功/取消地址，并以意图幂等键作为 Stripe `Idempotency-Key`），保存 Stripe 返回的 `url`（`pay_url`）与 Checkout Session ID（`provider_ref`）后返回 pending 意图；微信渠道以由意图派生的商户订单号调用 v3 Native 下单并将 `code_url` 保存为 `pay_url`；支付宝渠道调用 `alipay.trade.precreate` 并将 `qr_code` 保存为 `pay_url`。微信与支付宝意图要求 CNY，其他币种返回 10511。创建意图时账户不入账。渠道调用失败返回 10517，并保留 `pay_url` 为空的 pending 意图；用同一幂等键重试会复用同一意图 ID 与同一组渠道下单参数，使渠道的幂等层能在网络结果不确定时收敛到已创建的支付单。
- **FR1.3** 完成意图（`POST /api/v1/admin/billing/payment-intents/{intent_id}:pay`）仅用于 mock 渠道，要求启用模拟渠道且模拟支付开启、账户为预付；它在单个事务中把意图标记为已支付并恰好入账一次。重放已支付意图幂等并返回该已支付意图；未知意图、非待支付终态或真实渠道意图被拒绝。预付充值是充值而非发票，因此完成时不发布 `billing.invoice_paid` 事件。
- **FR1.4** 真实渠道回调入口为公开 `POST /api/v1/billing/payment-callbacks/{channel_id}`（无管理员会话鉴权，仅接受 POST）。Stripe 适配器必须对**原始请求体**验证 `Stripe-Signature`：构造 `<t>.<raw body>`，以该渠道的 Webhook 签名密钥做 HMAC-SHA256，与任一 `v1` 值常量时间比较，并拒绝时间戳偏差超过 5 分钟的事件；`v0` 与 `secret`/`destination`/`payload` 调试字段不参与认证。处理事件：`checkout.session.completed` 仅在 `payment_status=paid` 时入账，`payment_status=unpaid` 时等待 `checkout.session.async_payment_succeeded`；`checkout.session.async_payment_failed` 把 pending 意图记为 `failed`；`checkout.session.expired` 把 pending 意图记为 `expired`；未知事件返回 2xx 并忽略。微信适配器按渠道的平台证书与时间戳验证 `Wechatpay-Signature` 请求头，以 API v3 密钥解密 `AEAD_AES_256_GCM` 资源（nonce、associated data 与密文），处理 `trade_state=SUCCESS` 的 `TRANSACTION.SUCCESS` 事件，并返回 `{"code":"SUCCESS","message":"成功"}`。支付宝适配器以支付宝公钥对 `sign` 做 RSA2 验签，接受 `TRADE_SUCCESS`/`TRADE_FINISHED`，并以纯文本 `success` 应答。各适配器先按 `provider_ref` 定位意图，缺失时回退渠道载荷中的意图 ID；必须校验渠道、金额与币种完全一致。支付成功在单个事务中把意图转为 `paid` 并写入 `recharge` 交易，重复投递幂等，允许失败的意图在收到合法成功事件后转为 `paid`；已停用渠道不影响既有意图的回调结算。签名或载荷非法返回 400，瞬时内部错误返回 500。

### FR2 — 发票

- **FR2.1** `ListInvoices`/`GetInvoice`/`DownloadInvoice` 返回从已结算账单派生的发票（D3）。`GenerateInvoice`（`POST /api/v1/admin/billing/invoices`）接受 `organization_id` 与目标 UTC 计费月内的 `period_start`，由计费记录计算该月账单，并针对 `(organization, month)` 至多创建一张发票（按账单键 `<organizationId>:<monthStartUnix>` 幂等）。组织为空、周期非正或该月无账单返回 10504。每次调用都会以事件 id `inv-<invoice_id>` 向 webhook 与通知消费者发布 `billing.invoice_created`，包括幂等重放（消费者按事件 id 去重）。
- **FR2.2** 发票携带周期（存储的结束时间为月初 + 30 天）、总金额分、币种与状态 `issued | paid | void`；下载返回可展示文档（v1 为 JSON/HTML 呈现；PDF 为后续）。`MarkInvoicePaid` 将 `issued → paid`，仅在实际状态迁移时以事件 id `inv-paid-<invoice_id>` 发布 `billing.invoice_paid`（重放为空操作且不重发），并以 10515 拒绝已作废发票。`VoidInvoice` 将 `issued → void`（重放为空操作），并以 10515 拒绝已支付发票。未知 id 返回 10513。

### FR3 — 自动充值

- **FR3.1** `UpdateAccount` 增加可选的自动充值字段（`auto_recharge_enabled`、`auto_recharge_threshold_cents`、`auto_recharge_topup_cents`、`auto_recharge_daily_cap_cents`）；省略的可选字段保留已存储值。阈值/充值/每日上限为负返回 10514，启用自动充值要求账户为预付且充值金额为正（否则 10514）。
- **FR3.2** runner 仅在 `billing.autoRecharge.enabled` 与 `billing.payment.mockEnabled` 同时为 true 时注册，查找启用自动充值且余额低于阈值的预付账户。对每个账户，它按此前 `auto_recharge` 交易计算 UTC 当日已用额度，当日上限耗尽则停止，否则将充值额钳制到剩余上限，创建模拟渠道意图（`auto:<account>:<unix>`，引用 `auto-recharge`）并自动支付。没有启用的模拟渠道或充值额非正时不执行任何操作；不会留下无法支付的自动意图。

### FR4 — 控制台

- **FR4.1** 管理控制台新增支付页（渠道列表含添加/启用/禁用、渠道 ID 与 Webhook 路径；添加渠道对话框支持 mock、Stripe、微信支付与支付宝：Stripe 字段为 Secret Key、Webhook 签名密钥、成功/取消返回地址、当前站点对应的 Webhook 端点与需订阅事件提示；微信字段为 app id、商户号、商户证书序列号、商户私钥、API v3 密钥、平台证书序列号与平台证书；支付宝字段为 app id、商户私钥与支付宝公钥；支付意图含创建与 mock 的"模拟支付"、真实渠道的"前往支付"或二维码链接，以及尚未生成支付链接的 pending 真实意图的"重试创建支付链接"操作）、发票页（列表显示组织名称与 ID 并带组织列；生成对话框的组织从组织目录选择，每个选项显示名称与 ID；下载按响应内容类型保存为 HTML 或 JSON 文件并显示成功反馈，而非浏览器弹窗；标记已支付/作废），以及账户配额对话框中的自动充值控件和账户详情上的摘要。

### 验收标准

| # | 标准（给定 / 当 / 则） | 验证 |
| --- | --- | --- |
| AC1 | **给定**一个预付账户，**当**调用 `CreatePaymentIntent`，**则**创建带 `pay_url` 的意图且账户尚未入账 | 单元 + FVT |
| AC2 | **给定**一个待支付意图，**当**模拟渠道支付它，**则**意图标记为已支付且账户恰好入账一次 | 单元 + FVT |
| AC3 | **给定**一个已支付意图，**当**回调被重试，**则**幂等（不重复入账） | 单元 |
| AC4 | **给定**一张已结算账单，**当**调用 `GenerateInvoice`，**则**创建与账单总额一致的发票；再次调用幂等 | 单元 + FVT |
| AC5 | **给定**一张发票，**当**调用 `DownloadInvoice`，**则**返回可展示文档 | FVT |
| AC6 | **给定**一个启用自动充值的预付账户，**当**余额低于阈值，**则** runner 发起受每日上限约束的支付意图 | 单元 + FVT |
| AC7 | **给定**支付页，**当**管理员创建并支付意图，**则**意图状态与产生的充值交易渲染 | E2E |
| AC8 | **给定**发票页，**当**管理员从组织目录按名称与 ID 选择组织、生成并下载发票，**则**列表显示组织名称与 ID，下载按内容类型保存为 HTML 或 JSON 并显示成功反馈，且发票与账单一致 | E2E |
| AC9 | **给定**账户详情页，**当**管理员启用自动充值，**则**规则渲染且 runner 据此行动 | E2E |
| AC10 | **给定**模拟支付被禁用（默认），**当**运维未预先创建模拟渠道且以 `channel=mock` 创建意图或支付模拟意图，**则**不播种模拟渠道且调用返回 10511；compose 栈可通过 `BILLING_PAYMENT_MOCK_ENABLED` 开启 | 单元 + FVT |
| AC11 | **给定**已开具发票，**当**标记为已支付，**则**变为 `paid` 且仅发出一次 `billing.invoice_paid`；重放标记已支付为空操作且不重发；作废已支付发票与支付已作废发票均返回 10515；作废已开具发票使其变为 `void` | 单元 + FVT |
| AC12 | **给定**有账单的组织与月份，**当**两次调用 `GenerateInvoice`，**则**两次返回同一发票 id 且每次以事件 id `inv-<id>` 发布 `billing.invoice_created`；账单总额与币种一致；无账单返回 10504 | 单元 + FVT |
| AC13 | **给定**自动充值启用而模拟支付禁用，**当** runner 在余额低于阈值时运行，**则**不创建意图；模拟支付启用时，充值额钳制到 UTC 当日剩余上限并使用幂等键 `auto:<account>:<unix>` | 单元 + FVT |
| AC14 | **给定**一个平台管理员，**当**以合法 Stripe Secret Key、Webhook 签名密钥和成功返回地址创建 `stripe` 渠道，**则**渠道创建成功且返回 `/api/v1/billing/payment-callbacks/{channel_id}`；响应与渠道列表均不包含密钥明文，数据库中密钥为密文；缺失或非法配置返回 10511；非平台管理员返回 10036 | 单元 + FVT + E2E |
| AC15 | **给定**一个启用 Stripe 渠道且配置合法的预付账户，**当**以幂等键创建支付意图，**则**调用 Checkout Sessions API 并返回 pending 意图，`pay_url` 为 Stripe 托管支付地址，`provider_ref` 为 Checkout Session ID，且账户未入账；同键重放返回同一意图且不重复创建会话；Stripe 调用失败返回 10517 并保留可用同一幂等键重试的 pending 意图；账户余额在成功回调前不变 | 单元 + FVT |
| AC16 | **给定**一个 Stripe 渠道意图，**当**收到正确签名且 `payment_status=paid` 的 `checkout.session.completed` 或 `checkout.session.async_payment_succeeded`，**则**意图变为 `paid` 且账户恰好入账一次；重复投递幂等；错误签名、过期时间戳、金额/币种/渠道不匹配返回 400 且不入账；`completed` 但 `unpaid` 的意图保持 pending，等待后续成功事件；`async_payment_failed` 与 `expired` 迁移 pending 意图；停用渠道不影响既有意图的支付回调 | 单元 + FVT |
| AC17 | **给定**支付页，**当**管理员选择 Stripe 渠道类型，**则**表单展示 Secret Key、Webhook 签名密钥、成功/取消返回地址、Webhook 端点与订阅事件提示；创建该渠道后渠道行展示 Webhook 路径 | E2E |
| AC18 | **给定**合法的微信或支付宝凭据，**当**管理员创建渠道并创建 CNY 意图，**则**保存二维码载荷，且正确签名的回调恰好入账一次预付账户 | 单元 + E2E |

### 支付流程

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
    Bill-->>Console: 意图已支付，余额入账
```

### 真实渠道（Stripe Checkout、微信支付、支付宝）流程

```mermaid
sequenceDiagram
    autonumber
    actor Admin as 平台管理员
    participant Console as 管理控制台
    participant Bill as billing 模块
    participant Stripe as Stripe API
    participant DB as PostgreSQL

    Admin->>Console: 添加 Stripe 渠道（密钥 + Webhook Secret + 返回地址）
    Console->>Bill: CreatePaymentChannel(type=stripe)
    Bill->>DB: INSERT payment_channels（PSP 密钥加密）
    Admin->>Console: 创建支付意图
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>Stripe: POST /v1/checkout/sessions（Idempotency-Key）
    Stripe-->>Bill: id + url
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref)
    Bill-->>Console: pending 意图（展示"前往支付"）
    Admin->>Stripe: 在托管页面完成付款
    Stripe->>Bill: POST /api/v1/billing/payment-callbacks/{channel}（Stripe-Signature）
    Bill->>Bill: 验证签名、渠道、金额、币种
    Bill->>DB: pending/failed/expired → paid + recharge 交易（单事务）
    Bill-->>Stripe: 200（重复事件幂等）
    Stripe->>Console: 返回 success_url
```

微信支付 v3 Native（`type=wechat`）与支付宝（`type=alipay`）复用同一意图与结算路径，只是支付方式为二维码：

```mermaid
sequenceDiagram
    autonumber
    actor Admin as 平台管理员
    participant Console as 管理控制台
    participant Bill as billing 模块
    participant PSP as 微信支付 / 支付宝
    participant DB as PostgreSQL

    Admin->>Console: 添加二维码渠道（凭据 + notify URL）
    Console->>Bill: CreatePaymentChannel(type=wechat|alipay)
    Bill->>DB: INSERT payment_channels（凭据加密）
    Admin->>Console: 创建 CNY 支付意图
    Console->>Bill: CreatePaymentIntent(channel, amount, key)
    Bill->>PSP: Native 下单 / alipay.trade.precreate
    PSP-->>Bill: code_url / qr_code
    Bill->>DB: UPDATE payment_intents (pay_url, provider_ref)
    Bill-->>Console: pending 意图（展示二维码）
    Admin->>PSP: 扫码支付
    PSP->>Bill: POST /api/v1/billing/payment-callbacks/{channel}
    Bill->>Bill: 验证渠道签名、按需解密、校验金额/币种
    Bill->>DB: pending/failed/expired → paid + recharge 交易（单事务）
    Bill-->>PSP: 渠道对应的成功应答
```

## 6. 控制台约定

| 页面 / 组件 | 用途 | 关键 testid |
| --- | --- | --- |
| **支付页**（`/admin/billing/payments`） | 渠道表含添加渠道对话框、渠道 ID/Webhook 路径与启用/禁用操作；支付意图（状态、金额、渠道、创建时间）含创建意图对话框（账户、金额、渠道、引用、自动生成且只读的幂等键、无启用渠道提示）与 mock 的"模拟支付"或 Stripe 的"前往支付"链接 | `payments-table`、`payment-channel-create-open`、`payment-channel-row-{id}`、`payment-channel-actions-{id}`、`payment-channel-webhook-{id}`、`payment-channel-id`、`payment-channel-type`、`payment-channel-display-name`、`payment-stripe-secret-key`、`payment-stripe-webhook-secret`、`payment-stripe-success-url`、`payment-stripe-cancel-url`、`payment-stripe-webhook-path`、`payment-intent-create-open`、`payment-intent-row-{id}`、`payment-intent-account`、`payment-intent-amount`、`payment-intent-channel`、`payment-intent-reference`、`payment-intent-idempotency-key`、`payment-intent-create-submit`、`payment-intent-pay-{id}`、`payment-intent-status-{id}` |
| **发票页**（`/admin/billing/invoices`） | 发票列表（组织名称与 ID、周期、总额、状态）、生成对话框（组织选择器从组织目录加载并显示名称与 ID）、按内容类型下载为 HTML 或 JSON 并显示成功反馈、标记已支付与作废行操作 | `invoices-table`、`invoice-row-{id}`、`invoice-generate-open`、`invoice-organization`、`invoice-month`、`invoice-generate-submit`、`invoice-download-{id}`、`invoice-mark-paid-{id}`、`invoice-void-{id}` |
| **账户配额对话框 / 详情** | 配额对话框中的自动充值字段（启用、阈值、充值、每日上限）；账户详情上的只读自动充值摘要 | `quota-auto-recharge-enabled`、`quota-auto-recharge-threshold`、`quota-auto-recharge-topup`、`quota-auto-recharge-daily-cap`、`quota-submit`、`detail-auto-recharge-state`、`detail-auto-recharge-threshold`、`detail-auto-recharge-topup`、`detail-auto-recharge-daily-cap` |

空状态：支付页显示"暂无支付意图"；发票页显示"暂无发票"；账户为后付时自动充值开关禁用。颜色语言：待支付意图 = 琥珀色，已支付 = 绿色，失败 = 红色；发票状态镜像账单状态。

## 7. 真实渠道配置与运维

- 渠道配置：平台管理员在支付页选择 `stripe`，填写 Secret Key（`sk_...` 或 `rk_...`）、Webhook 签名密钥（`whsec_...`）、成功返回地址与可选取消返回地址。成功返回地址可使用 `{CHECKOUT_SESSION_ID}`。在 Stripe 控制台创建 Webhook 端点时，URL 为 `<console 公共地址>/api/v1/billing/payment-callbacks/<channel_id>`，订阅 `checkout.session.completed`、`checkout.session.async_payment_succeeded`、`checkout.session.async_payment_failed`、`checkout.session.expired`。
- 静态加密：`billing.payment.secretEncryptionKey` 是支付渠道密钥的 AES-256-GCM 主密钥；Chart 默认生成并保存。生产必须通过 `secrets.existingSecret` 或 `taasServer.secretConfig.billing.payment.secretEncryptionKey` 提供稳定密钥，轮换会导致已有渠道密钥无法解密。
- 回调端点必须公开可达；生产里的 Stripe 端点必须使用 HTTPS。控制器不要求回调携带管理员会话，安全边界是签名验证，以及金额、币种、渠道与意图的一致性校验。
- 官方文档：[Checkout Sessions API](https://docs.stripe.com/api/checkout/sessions/create)、[Checkout 履行指南](https://docs.stripe.com/checkout/fulfillment)、[Webhook 签名验证](https://docs.stripe.com/webhooks#verify-manually)、[幂等请求](https://docs.stripe.com/api/idempotent_requests)、[币种与最小单位](https://docs.stripe.com/currencies)、[API 密钥](https://docs.stripe.com/keys)。
