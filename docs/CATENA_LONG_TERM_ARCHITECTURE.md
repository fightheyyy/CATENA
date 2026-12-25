# CATENA 长期主义产品与系统架构蓝图

> **一句话产品定位**：
> **CATENA 是一个内置托管式归因分析与改进 Agent 的可观测平台，将生产环境中的执行轨迹转化为可验证的工程改进。**
>
> *English*: **Agent Observability Platform with Managed Analysis and Improvement Agents.**

---

## 一、为什么这是值得长期主义押注的方向？

判断一个 AI 工程方向是否符合长期主义，只有一个最硬的检验标准：**假设 5 年后基础模型智商再翻 10 倍，这个系统是会被模型吃掉，还是会变得更不可或缺？**

* **会被模型吸收的表层形态**：单纯的 Prompt 拼接框架、浅层 RAG 聊天套壳、静态人工调参工具。
* **模型越强反而越刚需的底层闭环**：
  1. **生产级可观测性（Zero-Loss Observability）**：当越来越多复杂工程任务由自主 Agent 长时间接管，人类不可能盯住每一次执行；必须有一套零丢数、高吞吐、低查询延迟的数据底座忠实记录每一条执行轨迹。
  2. **从“被动看日志”到“主动闭环改进”**：传统可观测平台只负责帮人类看 Trace 和告警，排查、修复、写回归测试全靠人力；**CATENA 的核心 Insight 是让 Agent 自身的执行轨迹成为驱动系统持续改进的工程资产**——通过内置托管式 Analysis / Improvement Agent 自动完成归因与候选生成。
  3. **确定性验证与防回退（Deterministic Verification）**：大模型本质是概率系统，无论能力多强都不能直接盲改线上配置；**容器化双盲回归评测（Harbor）+ 人工 Adopt 门禁 + 精确回滚**是生产系统永不过时的安全阀。
  4. **长时任务执行的分布式容错（Durable Control Plane）**：只要后台归因与回归任务需要跑几分钟到几十分钟，节点就会崩溃、网络就会分区、副作用就不能盲目重放——持久化状态机、双 Fencing Token、加密 Checkpoint 与副作用栅栏是计算机系统永恒的硬通货。

---

## 二、产品边界：做什么 vs 坚决不做什么

消除“四不像”的关键，是把边界画得像手术刀一样锋利（详见 [ADR-0001](./adr/0001-managed-agent-internal-boundary.md)）：

* **CATENA 做什么**：
  * 采集并可靠存储生产环境 Coding / Tool-Use Agent 的 OTLP 执行轨迹；
  * 无 LLM 成本确定性聚簇线上高频失败（Signals）；
  * 在平台内部可靠调度托管式 **Analysis Agent**（根因归因）与 **Improvement Agent**（候选生成）；
  * 在隔离容器（Harbor）里执行双盲回归评测，对比可靠性、Token 与延迟权衡，经人工审查后交付并追踪后续回归。
* **CATENA 坚决不做什么（显式非目标）**：
  * **不是对外通用的 Agent 托管/编排云**：Managed Agent 是 CATENA 实现智能化可观测与持续改进的**内部机制**，不追求支持任意用户自定义 DAG 或通用多 Agent 编排。
  * **不重复造容器沙箱大轮子**：沙箱执行隔离直接复用成熟的 **OpenSandbox + Kubernetes**（像生产用 Redisson 而不盲目手写分布式锁一样），不为了炫技另写一套通用沙箱产品。
  * **不硬塞通用推理网关**：控制面内置的 `ModelGateway` 只服务于内部 Managed Agent 的零密钥代理与请求预算管控，不做脱离自身场景的通用多机 vLLM 路由产品。

---

## 三、与传统可观测平台的本质差异

| 维度 | 传统可观测平台（Datadog / Langfuse 等） | CATENA |
| :--- | :--- | :--- |
| **发现问题** | Trace、指标、静态告警 | 零丢数 Trace、分层 Rollup 指标、无 LLM 确定性 **Signal** |
| **分析问题** | 人工翻查 Trace 与日志 | 内置托管式 **Analysis Agent** 自主归因 |
| **解决问题** | 人工修改配置与代码 | 内置托管式 **Improvement Agent** 生成改进候选 |
| **验证问题** | 人工补写或缺少回归测试 | **Harbor** 隔离容器双盲回归评测（要求确认套件零回归） |
| **知识沉淀** | 静态日志与事后复盘文档 | SHA-256 冻结的回归用例集与可追溯演进资产 |

---

## 四、产品架构与 8 大核心模块映射

```mermaid
flowchart TD
    ProdAgents["生产 Agent (Claude Code / Codex / DSH / 任意 OTel Agent)"]

    subgraph DataPlane["1. 可观测数据底座 (Zero-Loss Trace Data Plane)"]
        Ingress["Go OTLP Ingress\n租户鉴权 + 30MiB 限制 + 429 背压"]
        Kafka["OTel Gateway -> 3-Node Kafka KRaft\nacks=-1 / RF=3 / minISR=2"]
        CHRaw["ClickHouse otel_traces\nReplacingMergeTree + FINAL (单 Trace 精确详情)"]
        CHRollup["ClickHouse catena_trace_rollups\nAggregatingMergeTree + uniqExactState (零 FINAL 列表)"]
        Ingress --> Kafka --> CHRaw
        CHRaw -->|"003_trace_summary_mv.sql"| CHRollup
    end

    subgraph SignalLayer["2. 确定性故障发现"]
        Signal["Signal Engine\n无 LLM 规则聚簇高频失败指纹 & REGRESSED 检测"]
    end

    subgraph ControlPlane["3. Go 分布式调度器 + PostgreSQL 17 (内部 Managed Agent 可靠执行底座)"]
        Scheduler["Dual State Machines\nspiral_evolution_jobs <-> brain_turns\nFOR UPDATE SKIP LOCKED"]
        Fencing["Lease / Dual Fencing Tokens / Encrypted Checkpoint\nSIGKILL 跨节点接管 + unsafe_started 副作用栅栏"]
        CapGate["短周期 Capability Token & 零密钥模型代理"]
    end

    subgraph ManagedAgents["4. 内部托管式 Agent (Resident Brain + OpenSandbox)"]
        Analysis["Analysis Agent\nTrace 证据调查与根因归因"]
        Improve["Improvement Agent\n基于归因与用例生成 L1/L2/L3 候选"]
        Sandbox["OpenSandbox + K8s\n零密钥、断外网、按需销毁隔离执行"]
    end

    subgraph EvalLayer["5. 容器化回归验证与受控交付"]
        Harbor["Harbor Eval CI\nSHA-256 冻结用例 + Fresh Docker 双盲对比"]
        Delivery["人工 Review -> Adopt / PR / config.version 追踪 / 精确 Rollback"]
    end

    ProdAgents -->|"OTLP/HTTP + Tap Hooks"| Ingress
    CHRollup -->|"低延迟列表查询"| Signal
    CHRaw -->|"单 Trace 精确 Span"| ControlPlane
    Signal -->|"触发调查 / 演进"| ControlPlane
    ControlPlane <-->|"Lease + Capability Token"| ManagedAgents
    ManagedAgents --> Sandbox
    ControlPlane -->|"双盲基线 vs 候选"| Harbor
    Harbor --> Delivery
    Delivery -.->|"config.version 回流观测"| ProdAgents
```

### 模块职责与源码精确映射

| 模块 | 架构定位 | 核心源码与配置路径 |
| :--- | :--- | :--- |
| **Kafka + ClickHouse** | 零丢数可观测数据底座 + 零 `FINAL` 分层查询 | [collector_trace.go](../backend/internal/control/collector_trace.go)、[trace_admission.go](../backend/internal/control/trace_admission.go)、[clickhouse_trace.go](../backend/internal/control/clickhouse_trace.go)、[001_otel_traces.sql](../deploy/catena-mvp1/telemetry/migrations/001_otel_traces.sql)、[003_trace_summary_mv.sql](../deploy/catena-mvp1/telemetry/migrations/003_trace_summary_mv.sql) |
| **Signal** | 无 LLM 成本从 Trace 中发现高频失败指纹与回归 | [signals.go](../backend/internal/control/signals.go)、[detectors.go](../backend/internal/control/detectors.go) |
| **Analysis Agent** | 内部托管式故障根因归因 Agent | [trace_investigation.go](../backend/internal/control/trace_investigation.go)、[analysis_workflow.go](../backend/internal/control/analysis_workflow.go) |
| **Improvement Agent** | 根据归因与确认用例生成候选改进（GEPA-Pareto） | [evolve.go](../backend/internal/control/evolve.go)、[engine/](../engine/) |
| **Go 分布式调度器** | 可靠调度内部 Managed Agent 异步长任务 | [analysis_worker.go](../backend/internal/control/analysis_worker.go)、[analysis_queue.go](../backend/internal/control/analysis_queue.go)、[harness_workflow.go](../backend/internal/control/harness_workflow.go) |
| **Lease / Fencing / Checkpoint** | 内部 Agent 执行容错、防脑裂、副作用栅栏与断点续跑 | [brain_turns.go](../backend/internal/control/brain_turns.go)、[workflow_sessions.go](../backend/internal/control/workflow_sessions.go) |
| **OpenSandbox + K8s** | 复用成熟沙箱与容器网络隔离执行环境 | [ARCHITECTURE.md](./ARCHITECTURE.md)、[harness_workflow.go](../backend/internal/control/harness_workflow.go)（零密钥 Capability Token 代理） |
| **Harbor** | 容器化双盲回归评测与门禁验证 | [EVOLVE.md](./EVOLVE.md)、[ACCEPTANCE.md](./ACCEPTANCE.md) |

---

## 五、三大深水区系统工程拆解

### 1. 零丢数可观测数据底座与 ClickHouse 分层查询
* **写入零丢数链路**：Go Ingress 实施租户鉴权、身份覆写（防客户端伪造 `owner_id`）、30 MiB 载荷上限与进程级并发背压（超限直接返回 `HTTP 429`，绝不静默丢包）；下游经 OTel Gateway 写入 **3 节点 Kafka KRaft（`acks=-1, RF=3, minISR=2`）**，OTel Consumer 仅在 ClickHouse 落盘确认后提交 Offset。
* **读时去重与零 `FINAL` 列表优化（[ADR-0002](./adr/0002-clickhouse-rollup-materialized-view.md)）**：
  * 原始表 `otel_traces` 采用 `ReplacingMergeTree(CatenaIngestedAt)`，按 `cityHash64(CatenaOwnerId) % 16` 分区，解决 Kafka 至少一次投递产生的物理重复 Span。
  * 针对租户列表页 `ListTraces` 使用 `FINAL` 会随 Part 数量增长触发全租户读时归并放大的瓶颈，新增 [003_trace_summary_mv.sql](../deploy/catena-mvp1/telemetry/migrations/003_trace_summary_mv.sql)：使用 `AggregatingMergeTree` + **`uniqExactState(SpanId)` / `uniqExactIfState(SpanId, ...)`** 增量聚合，既彻底消除了列表页 `FINAL` 扫描，又防止了普通 `count()` 物化视图在 Kafka 重复投递下的计数翻倍 Bug；单 Trace 详情页继续保留 `catena_otel_spans`（单 Trace 范围精确 `FINAL` 点查）。

### 2. 面向内部 Managed Agent 的 Go + PostgreSQL 持久化执行引擎
为什么可观测平台需要如此硬核的分布式控制面？因为内部托管的 Analysis / Improvement Agent 一次运行动辄耗时数分钟、调用多轮模型与容器，**绝不能因为单机重启或网络抖动就丢进度、重复跑或写脏数据**：
* **双状态机解耦**：`spiral_evolution_jobs`（外层工作流任务）与 `brain_turns`（内层 Agent 单轮推理）彻底解耦，各自通过 PostgreSQL `FOR UPDATE SKIP LOCKED` 实现无锁竞争的多副本安全领取。
* **双 Fencing Token 防脑裂**：每次领取递增 `fence`；心跳、模型请求预算扣减（`consumeBrainModelRequest`）、Checkpoint 提交和 Turn 完结全部在单条 SQL 原子校验 `b.fence` 与父任务 `j.fencing_token` 以及双租约有效期，旧 Worker 恢复后 100% 被 `409 Brain lease lost` 拒绝。
* **加密 Checkpoint 跨节点接管**：每次成功 Turn 将原生 DSH JSONL 上下文按 `turn/owner` 派生的 AAD 加密写入 `workflow_sessions`，支持 `SIGKILL` 崩溃后由健康 Worker 自动接管恢复，同时支持 `SIGTERM` 优雅停止接新并排空在跑会话。
* **副作用栅栏（`unsafe_started`）**：在执行外部 `shell` 工具前原子落盘 `unsafe_started = true`。纯推理阶段崩溃允许自动重放接管；一旦越过副作用栅栏后崩溃，绝不盲目重试，直接标 `failed` 转人工审查。
* **零密钥隔离边界**：沙箱和执行 Worker 永远拿不到明文租户模型 API Key，仅持有单 Turn 短周期、可实时撤销的 **Capability Token**，所有模型请求与 Trace 查询均由 Go 控制面校验双租约后代理转发。

### 3. 容器化双盲验证与工程资产沉淀
* **确定性防泄露**：训练用例与独立验证用例按 **SHA-256 冻结**，优化器仅可见训练证据；候选冻结后再在全新的 Harbor Docker 容器中对独立验证集 + 历史回归套件执行双盲对比。
* **诚实权衡与安全回滚**：不盲目追求“自动上线”，要求确认回归套件零退化并显式量化 Quality / Tokens / Latency 权衡；人工 Adopt 后支持本地备份覆盖或自动提 PR，自动用 `config.version` 标记后续 Trace，线上复现即标 `REGRESSED` 并支持精确 Rollback。

---

## 六、100% 实测工程证据（零水分）

以下全部数据均来自本仓库可复现的压测与故障注入记录（详见 [trace-capacity-20261108.md](./benchmarks/trace-capacity-20261108.md)、[ACCEPTANCE.md](./ACCEPTANCE.md)、[EVOLVE.md](./EVOLVE.md)）：

| 验证项 | 实测结果 | 环境与说明 |
| :--- | :--- | :--- |
| **Trace 60s 稳态写入**（目标 1,000 Span/s） | **`995.0 Span/s`**（60,000 spans，**0 丢数**） | 4 vCPU / 32 GiB · 429/503 = `0/0` · drain `0.32s` |
| **高并发背压峰值**（2k–20k Span/s） | 峰值落盘 **`1,998.3 Span/s`** | 有界并发 + HTTP 429 保护；所有 200 OK 零丢失 |
| **1,000 租户列表查询延迟** | P95 **`157.8 ms`** · P99 **`186.7 ms`** | 命中 `(CatenaOwnerId, TraceId)` 主键；`003` 物化视图进一步消除读时 `FINAL` |
| **故障注入 ①：ClickHouse 宕机 10s + `SIGKILL` 全部 Consumer** | **`10,000` spans，0 丢数** · 恢复排空 **`9.43 s`** | Offset 严格在 CH 落盘后提交 |
| **故障注入 ②：强杀 1 个 Kafka Broker** | **`20,000` spans 验证，0 丢数** | `RF=3 / minISR=2` 下 25 次 429 干净重试 |
| **重复投递幂等去重** | 3 份物理副本 → **1 条逻辑 Span** | 暂停后台 Merge 下验证去重正确性 |
| **分布式控制面 `SIGKILL` 故障接管** | 并发多租户、`SIGKILL` 跨节点加密 Checkpoint 恢复、**100% 过期 Fence 拒绝** | 真实 PostgreSQL + Docker 多 Worker 验收通过 |
| **真实 Codex / Claude Code 轨迹研究与回归闭环** | 扫描 **`2,216 MiB` / `3,021` traces / `93,682` spans**；受控 Codex 演进 **6/6 独立通过、0 回归、对比 Token `-33.09%`** | 完整演练本地 Apply、版本自动打标、注入复发标 `REGRESSED` 与精确 Rollback |

---

## 七、克制的长期演进路线（只做深化，不做膨胀）

1. **可观测数据底座深化**：对 `catena_trace_rollups` 补齐真实 ClickHouse 容器基准压测（对比迁移前后在大租户高未合并 Part 数下的 P99 与内存下降幅度），并引入冷热分层 TTL。
2. **评测资产与信号泛化**：将确定性 Signal 与自动 Case 生成从单一 `missing-rg` 扩展到更广泛的 Coding / Tool-Use 高频故障模式（依赖缺失、权限错误、死循环重试、上下文截断），沉淀为团队级回归测试资产库。
3. **OpenSandbox + K8s 生产部署标准化**：保持对 OpenSandbox 成熟沙箱运行时的复用，完善生产 K8s 部署清单与多租户 `NetworkPolicy` 隔离基线，绝不重复造通用沙箱或通用推理网关轮子。
