# OpenFlywheel

**Agent Reliability & Eval CI Harness — 面向生产 Agent 的数据飞轮与防回归评测基建**

> **一句话定位**：Agent 时代的 **「Sentry + GitHub Actions CI」**——用工程确定性框住大模型的不确定性，把线上业务 Agent 的真实失败（Trace），安全、可复现、防过拟合地转化为经过隔离验证的 Prompt / Skill 版本升级。  
> *(本仓库开源项目名为 **OpenFlywheel**，内置控制台与产品名称为 **CATENA**。)*

![OpenFlywheel — Agent Reliability & Eval CI Harness](docs/images/openflywheel-architecture.jpg)

---

## 我们是什么，以及我们「不是」什么

做 Agent 基础设施最容易陷入两个误区：一是做成又一个低代码 Agent 搭建工具，二是鼓吹“大模型看一眼日志就自动改 Prompt 上线”的伪闭环。OpenFlywheel 的定位非常克制且明确：

- **❌ 不是 Dify / Coze 类通用 Agent 搭建平台**：OpenFlywheel **不托管**你的生产业务 Agent（Codex、Claude Code 或企业内部 Agent 依然运行在你自己的环境里）。
- **❌ 不是“全自动魔法进化”**：在没有隔离盲测与人工确认前，严禁任何模型产物自动修改线上部署。
- **✅ 是 Agent 数据飞轮与防回归评测基建**：类比传统软件工程成熟了 30 年的 CI/CD 确定性闭环，为非确定性的 Agent 迭代补齐四层工程契约：

| 传统软件工程（确定性世界） | Agent 工程的真实痛点 | OpenFlywheel 的工程映射 |
| :--- | :--- | :--- |
| **Sentry**（捕获线上报错现场） | Trace 堆成日志山，且 **`Span error ≠ 任务失败`** | **① Sentry Layer（因果证据数据面）**：OTLP → Kafka → ClickHouse 高吞吐、零丢失、可精确引用 `trace_id/span_id` 的证据链路 |
| **写回归单测**（锁死复现条件） | 拍脑袋改 Prompt 极易过拟合、引发隐性回归 | **② Test Layer（冻结评测契约）**：任务指令、环境与外部 Verifier 计算 `SHA-256` 指纹冻结；**Held-out 验证集物理隔离**，绝不进入优化器上下文 |
| **GitHub Actions Runner** | 长耗时取证/评测跑一半崩溃怎么办？不可信 Trace 触发 Prompt Injection 偷密钥怎么办？Shell 副作用重跑怎么办？ | **③ CI Runner Layer（高可靠内部执行底座）**：Go/PG 双状态机 + Fencing Token 防脑裂 + 加密 Checkpoint 续传 + 写前 `tool-intent` 副作用熔断 + 懒加载无密钥 OpenSandbox |
| **PR + Code Review + Rollback** | 工业界绝不信任 AI 无审批直接发版 | **④ PR & Release Layer（可验证补丁 + 人工门禁）**：Harbor 新鲜 Docker 容器双盲对照（Pass@1 / Regression / Token 成本），**Human-in-the-loop 审批放行并保留一键回滚基线** |

> **关于底层 Agent Infra 的定位说明**：正如 GitHub Actions 的产品定位是 CI/CD 基建（而不是卖通用云服务器），但其底层必须具备极高可靠的 Runner 调度、沙箱隔离与密钥保护——OpenFlywheel 中的 Managed Execution Harness 同样**不是对外售卖的通用 Agent 托管云，而是驱动数据飞轮内部长周期、有副作用风险的取证、优化与评测任务的「高可靠 CI Runner 心脏」**。

---

## 核心闭环：分析部分如何工作？

在 OpenFlywheel 的设计里，**分析（Analysis）不是让昂贵的大模型对着每一条日志写“诊断小作文”**，而是参考 Sentry 设计的**「两级漏斗」**：

1. **第 1 级 · 零模型成本的确定性初筛与聚类（Deterministic Triage）**：先通过规则扫描与聚合（如未恢复的 Shell 非零退出码、重复工具调用死循环等）从数千条 Trace 中收敛出高频异常信号簇，同时严守 **`Span error ≠ 任务失败`** 的工程红线（不把工具重试或非零退出码直接当失败）。
2. **第 2 级 · 证据受限的深度取证（Evidence-Grounded Diagnosis）**：仅对目标样本派出内部受控 Brain Worker 精查——强制每条发现绑定已核查的完整 `trace_id/span_id`、强制分离**「观察事实 / 根因假设 / 不确定性」**，并在存在疑点时支持基于加密 Checkpoint 的**多轮人工追问续查**。
3. **桥接下游 Test Layer**：确认可行动（`actionable`）的根因与冻结后的 Harbor 复现/验证用例绑定，进入候选补丁生成、新鲜容器双盲对照与人工审批导出，上线后通过 `POST /v1/flywheels/{id}/traces` 将新版本 Trace 回流闭环。

---

## 核心工程设计与关键 Trade-off

### 1. 高可靠内部执行引擎：双状态机、防脑裂与副作用安全
- **双状态机解耦**（[brain_turns.go](backend/internal/control/brain_turns.go)）：业务工作流编排（`spiral_evolution_jobs`）与单回合执行权（`brain_turns`）彻底分表、互不抢占队列；通过 PostgreSQL `FOR UPDATE OF b SKIP LOCKED` 实现并发 Worker 原子认领。
- **父子双重 Fencing Token 防脑裂**：每次认领单调递增 `fence`，并在心跳续约、工具调用与结果提交时联合校验父 Job 的 `fencing_token == b.job_fence`。旧 Worker 假死恢复后的任何延迟写回均被 100% 拒绝。
- **崩溃恢复边界与写前 `tool-intent` 门禁**（[worker.ts](engine/brain/worker.ts) / [runtime.ts](engine/brain/runtime.ts)）：
  - 原生 DSH JSONL Context Checkpoint 加密落盘至 PostgreSQL；Worker 收到 `SIGTERM` 时停止接单并优雅排空，遭遇 `SIGKILL` 时租约到期由其他节点跨进程恢复上下文。
  - **关键取舍**：纯推理或只读 Trace 查询 Turn 崩溃可自动安全接管；但一旦涉及 `shell` 副作用操作，必须在执行前向控制面登记 `tool-intent`（标记 `unsafe_started`）。若登记后崩溃，系统**拒绝自动重跑**并冻结转交人工审查，杜绝有副作用命令被重复执行。

### 2. 最小权限与懒加载沙箱：常驻 Worker + Turn 级 OpenSandbox
- **为什么不每个 Turn 启动一个容器？** 绝大多数取证 Turn 仅调用受控的 `list_traces` / `get_trace`，常驻 TypeScript/Bun Worker 并发托管多个隔离的 Cordis Context，仅在显式授权并触发 `shell` 工具时通过官方 JS SDK 按需拉起 **OpenSandbox**（禁外网 egress、Turn 结束自动销毁），大幅降低冷启动开销。
- **密钥零入沙箱**：模型 Provider 凭据仅存于 Go 控制面，Worker 只持有短生命周期 Capability Token；所有工具白名单由 Go 服务端独立强校验，防止不可信 Trace 中的 Prompt Injection 泄露模型凭据或越权调用。

### 3. 高吞吐、零丢失、重投读幂等的 Trace 数据面
- **明确的确认与背压边界**（[TRACE_DATA_PLANE.md](docs/TRACE_DATA_PLANE.md)）：Go Ingress 强行覆写客户端不可信的 `owner.id` / `agent.id` 并实施并发与 30 MiB 包体限流；Gateway 与 Consumer 禁用异步内存队列（`sending_queue.enabled: false`、`async_insert: false`），Kafka `required_acks: -1`，Consumer 在 ClickHouse 实际 `INSERT` 完成后才提交位点。
- **读幂等与查询优化**：ClickHouse 使用 `ReplacingMergeTree(CatenaIngestedAt)`，排序键 `(CatenaOwnerId, TraceId, SpanId)` 并按 Owner 稳定哈希分 16 区，读视图执行 `FINAL` 确保 At-least-once 重投下逻辑不重复、跨租户互不覆盖；列表查询仅扫物化窄列，详情页按需解码完整大 Payload 元数据，避免大列全扫 OOM。

### 4. 防数据泄漏的容器化评测闭环与可插拔 RSI 优化策略
- **可插拔 RSI 策略注册表**（[strategies.py](engine/catena_engine/strategies.py) / [improvement.py](engine/catena_engine/improvement.py)）：支持按需选择 **`single-shot`**（单轮基线）、**`reflexion-multi-round`**（Reflexion / TextGrad 风格多轮失败轨迹反思）或 **`gepa-pareto`**（GEPA / DGM 风格候选谱系归档 + Token/耗时帕累托前沿择优），并支持注入用户自定义 `strategy_guidance` 反思指引（受 `1..4` 轮硬预算与保留对比配额严格约束）。
- **防刷分与防过拟合**：每个评测用例连同指令、环境配方与外部 Verifier 计算 `SHA-256` 指纹冻结；**无论选用何种 RSI 策略或自定义指引，Held-out 验证集指令与 Verifier Reward 均物理隔离，绝不进入优化器上下文**。
- **先冻结后对照**：候选 Prompt/Skill 产出后先冻结为不可变产物，再由 **Harbor** 在新鲜 Docker 容器中对 Baseline 与 Candidate 做独立双盲对照，保留原生轨迹、演进谱系归档、Verifier 得分、回归项与 Token 开销，未获人工 Adopt 审批严禁导出，并同时提供 Baseline 回滚包。

---

## 实测证据与验收数据

> 以下所有数据均来自本仓库可复现的真实容器压测与集成验证，严格区分**系统压测指标**、**真实 Trace 研究**与**端到端冒烟验证**，不混淆口径。

### 1. Trace 数据面压测与故障注入实测
环境：4 核 / 32 GiB 同机，Go 1.25 + OTel Collector `0.137.0` + Kafka `3.9.1`（3 节点 KRaft，RF=3 / minISR=2）+ ClickHouse `25.10` + PostgreSQL 17；约 `3.38 KB/Span`、20 租户。详见 [容量阶梯报告](docs/benchmarks/trace-capacity-20261108.md) 与 [数据面验收报告](docs/benchmarks/trace-collector-kafka-20261108.md)。

| 验证项 | 实测结果 | 校验口径与结论 |
| :--- | :--- | :--- |
| **60s 稳态写入基线**（目标 1,000 Span/s） | 窗口实际落库 **`995.0 Span/s`**（60,000 Span 零丢数） | 429 / 503 为 `0 / 0`，排空 `0.32s`，所有 Span 逐项核对 Owner/TraceId/SpanId 一致 |
| **12 分区 / 2 Gateway / 2 Consumer 延迟** | 入口 → Kafka P99 **`106.9 ms`** · 落库 P99 **`106.3 ms`** | 含真实 PG 鉴权、身份覆写与 `meta.v1` 元数据落库开销 |
| **高压背压探索**（2k–20k Span/s） | 窗口峰值落库 **`1,998.3 Span/s`** | 验证有界并发与 429 背压保护；所有获 HTTP 200 的 Span 排空后零丢失 |
| **千租户列表查询**（1,000 Owner） | P95 **`157.8 ms`** · P99 **`186.7 ms`** | `EXPLAIN` 命中 Owner+TraceId 主键与哈希分区，窄列物化避免全列 OOM |
| **故障注入①：CH 停机 + 全杀 Consumer** | **`10,000` Span 零丢数** · 恢复后 **`9.43 s`** 排空 | ClickHouse 停机 10s 叠加 `SIGKILL` 全部 Consumer，12 分区位点不前移，恢复后 lag 归零 |
| **故障注入②：强杀 1 个 Kafka Broker** | **`20,000` Span 全部确认校验通过** | 触发 25 次 429，经有界退避重试后逐项身份核对零丢失 |
| **重投去重与跨租户隔离** | 3 份物理副本逻辑读出 **1 条 Span** | 暂停后台合并下通过 `ReplacingMergeTree + FINAL` 验通；跨 Owner 同 ID 互不覆盖 |

### 2. Managed Execution Harness 容错与安全验收
详见 [ACCEPTANCE.md](docs/ACCEPTANCE.md)：
- **分布式容错与恢复**：真实 PostgreSQL + Docker 多 Worker 测试通过——并发多租户 Session 隔离、真实 `SIGKILL` 跨节点接管、加密 JSONL Context 恢复、旧 Fence 100% 拒绝、旧 Capability 撤销、`SIGTERM` 活跃回合优雅排空。
- **沙箱隔离**：真实 OpenSandbox 测试通过——按需执行 Shell 命令、同回合文件系统复用、Turn 结束后自动销毁。
- **工程回归**：Go 后端回归 **102 项**通过，前端单元测试 **38 项** + 浏览器 E2E 核心旅程 **14 条**全部通过。

### 3. 真实 Trace 研究 vs 端到端冒烟验证（分层口径）
- **真实 Trace 失败研究**（[evals/agent-case-set/README.md](evals/agent-case-set/README.md)）：
  - 扫描本机 `2,216 MiB` 原始会话与 ClickHouse 数据，覆盖 **`3,021` 条真实 Codex / Claude Code Trace（`93,682` 个唯一 Span）**，提取出缺失命令回退、重复 Shell 调用等高频信号。
  - 针对提取出的 `powershell-missing-rg` 失败模式，在 Harbor 三臂对照研究（Baseline / Memory / Skill，共 18 次有效 Trial）中，**缺失 `rg` 错误由 `4 → 3 → 0`**，同时真实量化出 **Skill 组总 Token 增加 `+15.2%`** 的成本 Trade-off。
- **全链路自动化飞轮冒烟验证（Smoke E2E）**（[ACCEPTANCE.md](docs/ACCEPTANCE.md)）：
  - 在真实本地模型 + 真实 Harbor Docker 环境下跑通 `POST /v1/flywheels` 全链路：OTLP 上报 → ClickHouse 读回 → Brain 证据归因（严格 Span 引用与 JSON Schema 校验）→ 冻结数据集 → 候选生成 → Harbor 独立对照（`evals/dsh-exact` 烟测基线 `0 → 1`）→ 人工 Adopt 审批 → 导出产物与基线校验 → 关联新版本 Trace 闭环。

---

## 快速启动

### 1. 启动完整服务栈（Go 控制面 + PG + OTel/Kafka/ClickHouse + Python Harbor Engine + 常驻 Bun Brain Worker）

```sh
cd deploy/catena-mvp1
cp .env.example .env
# 在 .env 中配置数据库密码、OPENFLYWHEEL_BRAIN_TOKEN (>=32位)、
# OPENFLYWHEEL_EVALUATION_WORKSPACE 与 OPENFLYWHEEL_DOCKER_GID
docker compose -f compose.yml -f compose.evaluation.yml up -d --build
```

### 2. 最小自动化飞轮 API 入口

```http
POST /v1/flywheels
Idempotency-Key: <unique-key>
Content-Type: application/json

{
  "trace_id": "the-owned-source-trace-id",
  "objective": "Investigate the observed failure.",
  "train_case_id": "train",
  "validation_case_id": "validation",
  "train_expected": "Expected training behavior.",
  "validation_expected": "Expected held-out behavior.",
  "baseline": {
    "dsh-system-prompt.json": "{\"personaPrefix\":\"Complete the supplied task.\"}"
  }
}
```

通过 `GET /v1/flywheels/{id}` 追踪 `investigate → evaluate → awaiting_review` 状态；审阅采纳并导出后，可通过 `POST /v1/flywheels/{id}/traces` 将上线后的新 Trace 关联到已采纳版本，形成下一轮观测闭环。

---

## v0.1 当前边界与清醒的架构演进（v0.2 Roadmap）

OpenFlywheel v0.1 的核心目标是**把数据飞轮底层的三块硬核基础设施（Trace 数据面、高可靠执行引擎、防泄漏评测交付门禁）打牢并跑通真实闭环**。我们同样清醒地记录当前 v0.1 的已知边界与演进方向：

1. **控制台心智已收敛为 CI 流水线（已去一级 `Agent Studio` 化）**：控制台一级导航现已收敛为 **`Traces`（线上取证与一键分析）→ `评测 CI`（分析发现 / 冻结数据集 / 对比评测 / 版本与交付）→ `接入与策略`（目标 Agent 接入与折叠的诊断策略/Skills）**，同时 `GET /v1/system/status` 新增暴露 Managed Execution Harness 运行时遥测（含 `brain_turns` 队列、活跃 Worker 数与 `unsafe_side_effect_blocked` 熔断统计）。
2. **解耦目标 Harness（抽象 `Harness Adapter`）**：v0.1 观测层支持通用 OTLP，但优化交付层绑定了 DSH（`dsh-system-prompt.json` + `.agents/skills/*/SKILL.md`）。v0.2 将抽象统一 `Harness Adapter` 接口，支持插拔适配 Claude Code、Codex 与自定义业务 Agent。
3. **打通两级分析与自动复现**：将当前离线的确定性 Trace 聚类扫描（`tap/catena_tap/failure_cli`）接入后端流水线，并在深度取证阶段直接草拟去敏 Harbor 复现用例与 Verifier，降低人工注册用例门槛。
4. **已内置可插拔 RSI 策略框架（v0.1.4 已交付）**：现已内置 `single-shot`、`reflexion-multi-round`（Reflexion/TextGrad）与 `gepa-pareto`（GEPA/DGM 帕累托归档）三种可插拔优化策略与自定义 `strategy_guidance` 入口；后续将在更大规模真实 CLI / Tool-use Held-out 基准集上持续积累长期帕累托评测数据。

---

## 文档导航

- [架构设计与执行边界](docs/ARCHITECTURE.md)
- [Trace 数据面设计与迁移](docs/TRACE_DATA_PLANE.md)
- [产品工作流与 API 规范](SPEC.md)
- [部署与数据库迁移指南](deploy/catena-mvp1/README.md)
- [端到端验收记录与证据](docs/ACCEPTANCE.md)
- [真实 Agent Trace 失败研究](evals/agent-case-set/README.md)
- [Trace 采集插件 (Tap)](tap/README.md) · [开发指南](CONTRIBUTING.md)

Apache-2.0 License. See [LICENSE](LICENSE.md) and [NOTICE](NOTICE).
