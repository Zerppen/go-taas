# 运维工作台 — 需求分析与 UI/UX 设计

| 属性 | 内容 |
| --- | --- |
| 特性点 | 平台管理员运维工作台：默认运维概览、按任务分组的导航、可分享的列表状态、故障处置、配置变更安全与跨功能运维入口 |
| 文档范围 | `/admin/ops` 概览、管理侧导航分组与徽标、URL 化列表状态、故障策略与详情流程、配置变更溯源、无权限状态、运维交叉链接、压测基线对比、命令面板、本地保存视图、批量节点引用/导出，以及 runbook 与复盘导出 |
| 归属模块 | `web` 管理控制台（`AdminShell`、`OpsOverviewPage` 及各运维页面）、`audit` 提供策略变更历史，`fault`、`cluster`、`accelerator`、`loadtest`、`routing` API 经现有管理网关读取 |
| 相关文档 | [故障诊断与自动恢复](./fault-diagnosis-auto-recovery.zh-cn.md) · [推理负载测试](./load-testing.zh-cn.md) · [多集群管理](./multi-cluster-management.zh-cn.md) · [加速卡清单](./accelerator-inventory.zh-cn.md) · [兼容性矩阵](./compatibility-matrix.zh-cn.md) · [控制台表单规范](./console-form-guidelines.zh-cn.md) |
| 状态 | 已实现（UI），待真实部署验收 |

## 1. 背景

此前运营者从各个独立列表进入，导航扁平且缺少分组，筛选条件刷新或分享后丢失。故障恢复操作缺少明确影响说明，配置变更也没有可见的修改来源。本工作台针对这些评审结论进行改进，且不新增后端聚合 RPC：概览与导航徽标通过前端并行调用现有管理列表 API 组合，「活跃」状态的定义由前端明确。

## 2. 决策

| # | 决策 | 依据 |
| --- | --- | --- |
| D1 | **`/admin/ops` 作为管理控制台默认落地页**，也是运维导航首项。管理领域、面路由、作用域落地与 404 均指向它 | 先有稳定概览，再进入任务列表 |
| D2 | **运维导航按任务分组**：概览、故障处置、容量与资源、性能验证、流量路由。分组标题由 `groupKey` 数据驱动 | 长列表应按任务阅读而非平铺清单 |
| D3 | **故障恢复策略成为一级导航入口**（`/admin/faults/policy`），`activeNavPath` 使用最长前缀匹配，使详情路由只高亮一个入口 | 恢复策略与事件处置相邻，必须可发现 |
| D4 | **集群返回指向运维概览**，不再进入用户面 | 修复错误的返回路径 |
| D5 | **高频列表的筛选与分页写入 URL**（`useUrlState`）；搜索输入先防抖；空值删除参数，页偏移 0 不写入 | 可分享、刷新不丢、浏览器前进后退可用 |
| D6 | **概览与徽标采用前端并行组合请求**，调用 `/admin/faults` 三个活跃状态、`/admin/clusters`、`/admin/accelerators/nodes`、`/admin/load-tests`、`/admin/vgpu-pools` | 没有聚合 RPC；前端投影避免后端改动并与各列表筛选口径一致。徽标轮询失败保留上次计数而非显示虚假的 0 |
| D7 | **运维交叉链接携带上下文**（如 `targetType`、`search`、`cardType`、`name`）。服务详情可进入故障、压测、容量/兼容性、vGPU 池、路由策略与集群；路由决策可进入分组和模型；兼容性与加速卡互相链接 | 跨页跳转需落到已筛选列表而非泛化页面 |
| D8 | **恢复动作统一确认弹层并说明影响**，覆盖重启、重调度、覆盖；排空仍保留确认。故障详情展示持续时间、影响范围、目标链接与证据入口 | 避免误操作并集中收集证据 |
| D9 | **故障策略编辑区分 base 与 draft**：勾选只改 draft，保存前列出待提交差异并写完整 `autoRestart`/`autoReschedule`；放弃恢复 base。最后修改时间/操作者来自审计事件并跳转到过滤后的审计日志 | 防止误改策略并说明恢复行为的修改来源 |
| D10 | **共享弹层 `Dialog`** 提供 `role="dialog"`、`aria-modal`、标题关联、Esc 关闭、初始焦点、焦点陷阱与关闭后恢复焦点 | 运维弹层统一继承无障碍行为 |
| D11 | **压测基线对比**：从同一服务的其他已完成运行中选择基线，对比吞吐、p95 延迟、token 速率与错误率 | 将历史变为对比面，不新增后端资源 |
| D12 | **命令面板（Ctrl/Cmd+K）** 搜索全部管理导航并仅执行跳转；**保存视图**按页面将命名筛选查询保存在 `localStorage`，不包含页偏移 | 加快跳转、重复排查；不新增后端模型 |
| D13 | **批量节点操作限于引用与导出**：多选、复制节点名、导出 CSV、清除选择。执行端不提供节点 cordon/drain API，因此不提供破坏性批量操作并在界面说明 | 不虚构后端能力，只交付只读清单支持的安全操作 |
| D14 | **Runbook 与复盘导出在浏览器端生成**：Markdown runbook 含恢复步骤，JSON 复盘含事件、步骤与动作 | 没有故障导出 API，浏览器下载已足够交接评审 |
| D15 | **缺少平台权限时使用统一状态**：运维页面识别网关 `10036`/`10038` 并渲染 `PermissionDenied`，保留页面标题和返回路径，而不是直接显示原始错误；自动扩缩容策略与故障策略一样，从审计事件展示最后修改信息并跳转到过滤后的审计日志 | 让操作者看到可执行的权限说明与配置来源，而不是含义不明的失败 |

## 3. 需求

### FR1 — 落地与导航
- `/admin/ops` 展示概览：活跃故障、降级集群、降级加速节点、运行中压测、vGPU 池等统计，活跃事件、降级集群、快捷入口，以及加载/错误/过期/最后更新时间状态，30 秒轮询。
- 管理导航分组展示运维项，故障、集群、运行中压测旁显示计数；计数仅在非零时显示，平台作用域每 60 秒刷新。
- 故障策略可从导航和故障列表进入；集群返回概览。

### FR2 — URL 化列表
- 故障、集群、加速卡、压测、兼容性、路由策略/分组、路由决策、vGPU 池与审计日志均将筛选和 `page.offset` 写入查询串。
- 搜索输入防抖；分享链接和前进后退恢复相同切片。兼容性选择集合在结果集变化时清空。

### FR3 — 故障流程
- 故障详情展示持续时间、影响、目标链接、证据入口（日志、指标、加速卡、调用链、变更、审计），重启/重调度/覆盖均有影响确认弹层。
- 故障策略支持草稿对比、提交前确认、保存、放弃、最后修改者来源与审计跳转。
- 默认自动扩缩容策略从审计事件展示最后修改时间/操作者并跳转到过滤后的审计日志。
- 需要平台角色的运维页面在网关拒绝会话时展示统一的无权限空状态。

### FR4 — 交叉链接与基线
- 服务详情带上下文进入故障与压测，并可进入容量兼容性、vGPU 池、路由策略与集群。
- 路由决策可打开路由分组与模型。
- 压测详情可为同一服务选择基线并显示相对变化及改善/回退标识。

### FR5 — 全局辅助与导出
- Cmd/Ctrl+K 打开可搜索的页面面板；Esc 关闭并恢复焦点。
- 保存视图捕获当前筛选查询，应用时跳回同一页面与查询，删除移除该视图。
- 加速节点支持多选、复制名称与 CSV 导出；页面说明只读 API 限制。
- 故障详情导出 Markdown runbook 与 JSON 复盘。

## 4. 页面与 API 面

| 页面 | 数据与操作 | API |
| --- | --- | --- |
| `/admin/ops` | 概览统计与列表 | `GET /api/v1/admin/status`、`GET /api/v1/admin/faults?status=…`、`GET /api/v1/admin/clusters`、`GET /api/v1/admin/accelerators/nodes?health=degraded`、`GET /api/v1/admin/load-tests?status=running`、`GET /api/v1/admin/vgpu-pools` |
| 故障策略 | 策略、保存、审计来源 | `GET/PATCH /api/v1/admin/faults/policy`、`GET /api/v1/admin/audit/events?resourceType=fault_policy` |
| 自动扩缩容策略 | 默认策略、保存、审计来源 | `GET/PUT /api/v1/admin/autoscaling/policy`、`GET /api/v1/admin/audit/events?resourceType=autoscaling_policy` |
| 故障详情 | 事件、证据、动作、导出 | `GET /api/v1/admin/faults/{id}`、`POST /api/v1/admin/faults/{id}:recover`、`POST /api/v1/admin/faults/{id}:override` |
| 压测详情 | 运行与基线对比 | `GET /api/v1/admin/load-tests/{id}`、`GET /api/v1/admin/load-tests?service_id=…&status=completed` |
| 审计日志 | 过滤事件 | `GET /api/v1/admin/audit/events?...` |
| 加速卡 | 清单、选择、导出 | `GET /api/v1/admin/accelerators/nodes`、`GET /api/v1/admin/accelerators/card-types` |

未新增后端聚合、保存视图、节点变更或故障导出接口。

## 5. 验收标准

1. `/admin/ops` 为管理默认落地页，具备加载、错误、过期与最后更新时间状态。
2. 运维导航分组并包含故障恢复策略；`/admin/faults` 与 `/admin/faults/policy` 仅各高亮一个入口。
3. 集群返回与 404 均回到 `/admin/ops`。
4. 故障、集群、加速卡与压测从 URL 恢复筛选，刷新与前进后退有效；分页更新 URL。
5. 故障详情显示持续时间、影响与证据链接；重启、重调度、覆盖均出现含影响说明的确认弹层。
6. 故障策略修改在保存前保持 dirty；保存前展示待提交差异；放弃恢复 base；最后修改者/时间与审计入口来自审计事件。
7. 导航徽标仅在平台作用域显示非零的活跃故障、降级集群、运行中压测数量；轮询失败不清空上次计数。
8. 无障碍：所有运维弹层为带标题的模态对话框，Esc 关闭、焦点陷阱、关闭后恢复焦点。
9. 服务详情提供故障、压测、容量、池、路由与集群上下文入口。
10. 压测详情可选择已完成基线并显示变化及改善/回退标签。
11. 审计日志接受 URL 中的 `resourceType` 等筛选并返回过滤结果。
12. Cmd/Ctrl+K 打开命令面板，可过滤导航并 Enter 跳转；Esc 关闭。
13. 保存视图可保存、应用、删除页面查询且去除页偏移。
14. 加速卡批量选择可复制名称、导出 CSV，不提供破坏性节点操作。
15. 故障详情可下载包含事件、步骤与动作的 Markdown runbook 与 JSON 复盘。

## 6. 测试与验证

- 静态：`cd web && npm run check:locales && npm run build`。
- 仓库验收：`make lint ut fvt`。
- E2E：`test/e2e/tests/opsWorkspace.js`，标签 `ops-workspace`，脚本 `test:ops-workspace`；需在已部署且包含平台管理员种子数据的环境运行。
- 目标集群没有 `taas` 部署/Helm release 时，真实控制台验收处于阻塞状态，必须如实报告。

## 7. 非目标

后端聚合 RPC；服务端保存视图；集群/节点驱逐或封锁 API；服务端 runbook 存储；向租户暴露运维数据；WebSocket 实时更新。
