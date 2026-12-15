<div align="center">

# OpenFlywheel

**别再盲改 `AGENTS.md` 和 `SKILL.md`。**

把 Agent 的失败变成容器测试，让每条新规则带着可靠性、Token 和延迟的对照证据上线。要求已确认回归集零退化。

[English](./README.md) · [简体中文](./README.zh-CN.md) · [跑通闭环](./docs/EVOLVE.md) · [部署](./deploy/catena-mvp1/README.md) · [API](./SPEC.md)

</div>

![OpenFlywheel 架构](docs/images/openflywheel-architecture.jpg)

## Agent 犯过的错，应该变成测试

Agent 反复调用不存在的命令。你给 `AGENTS.md` 加一条规则，下周再加一条。Prompt 越来越长，Token 越来越多，却没人知道昨天的任务还能不能跑通。

OpenFlywheel 把这件事做成工程闭环：

**Trace → 确定性 Signal → 审阅复现 Case → GEPA-Pareto 搜索 → 新鲜容器对照 → Adopt → 应用 → 观察复发 → 回滚。**

可以把它理解成 Agent 故障的 Sentry，加上指令与 Skill 的评测 CI。内置 Web 控制台名为 CATENA。

## 四步走完

### 1. 接上本机 Codex / Claude Code

准备 Python 3.9+、Node 22+ 和目标 CLI，在本源码仓库根目录执行：

```sh
go -C backend build -o ../.local/openflywheel-cli ./cmd/openflywheel-cli
export PATH="$PWD/.local:$PATH"
openflywheel-cli init --install --target all \
  --url http://127.0.0.1:5570 \
  --token "$OPENFLYWHEEL_API_KEY" --pat "$OPENFLYWHEEL_API_TOKEN"
```

在控制台创建 Agent 接入密钥和个人 API Token。`init` 安装 Codex tracing 插件，并合并 Claude Code 的 Stop / SessionEnd Hook，保留其他 Hook 分组。无需修改业务代码，无需代理目标 Agent 的模型流量。安装后重启目标 CLI。

当前安装依赖源码目录持续可用；首次下载不承诺十秒完成。服务启动与完整评测条件见[部署指南](./deploy/catena-mvp1/README.md)：需要 evaluation overlay、Brain worker、Docker 权限，以及控制台中配置的模型。

### 2. 零 LLM 调用，自动找重复失败

```sh
openflywheel-cli signals
openflywheel-cli pull <signal-id>
```

Signals 用确定性规则聚类工具重试、非零退出码和异常终止。检测本身不调用模型。一次工具失败是调查证据，不直接等于整个任务失败。

### 3. 一键草拟、确认、进化，再跑真容器对照

```sh
openflywheel-cli draft-case <signal-id> --harness codex
openflywheel-cli evolve <signal-id> --dir /path/to/your/repo \
  --strategy gepa-pareto --rounds 3 --wait
```

先审阅，再确认。自动复现目前支持 **缺失 `rg`**：镜像安装真实目标 CLI、移除 `rg`，离线校验答案与命令结果。其他故障需要人工登记经过审阅的 Harbor Case；系统不会用通用通过模板冒充真实复现。

Train 与独立验证 Case 经 SHA-256 冻结。优化器只看到训练证据；候选冻结后，Harbor 才在新鲜 Docker 容器中对 Baseline / Candidate 跑独立验证及历史回归。滚动回归集最多选取同租户、同 Harness 的 14 个历史确认 Case。

`gepa-pareto` 是 GEPA-inspired 实现，维护候选谱系和质量、Token、延迟的帕累托档案。最优仅针对实际测过的候选，不承诺全局最优或 Token 必然下降；请审阅真实取舍。

| 目标运行时 | 可进化的文件 |
| --- | --- |
| Codex | `AGENTS.md`、`.agents/skills/<name>/SKILL.md` |
| Claude Code | `CLAUDE.md`、`.claude/skills/<name>/SKILL.md` |
| DSH | `dsh-system-prompt.json`、`.agents/skills/<name>/SKILL.md` |

本版 Hook 用于采集，不进化可执行 Hook 脚本。

### 4. 人工 Adopt，本地应用或提 PR，必要时回滚

```sh
# 先审阅控制台中的独立对照，再授权落地：
openflywheel-cli apply <improvement-job-id> --dir /path/to/your/repo \
  --adopt --reason "已审阅冻结回归集与实际成本取舍"

# 已 Adopt 后也可创建并推送分支，再提 GitHub PR：
# openflywheel-cli apply <improvement-job-id> --dir /path/to/your/repo --pr

openflywheel-cli rollback --dir /path/to/your/repo
```

网页 Adopt 授权交付；本机 CLI 负责写文件或提 PR。应用前保存旧内容，回滚恢复本地备份并删除候选新加的文件。应用下一版本前，先回滚当前版本。

Tap 给后续 Trace 附上活动版本。Adopt 后同指纹再次出现，Signal 自动标记 `REGRESSED`。它是复发提示，不直接证明候选造成了故障；本版没有邮件或 Slack 通知。

**“零回归”指已确认测试集里没有观测到退化，不能保证所有未来任务。** 进化和真实 Agent 评测会消耗模型 Token，缺失的费用数据保留为未知。

## 配置 RSI Skills

在 **Managed Agent → Skills → 在工作流中配置 RSI Skills** 选择包含改进的流程，勾选至少一种方法并保存。Single-shot 单轮提案，Reflexion 逐轮修改上一版，GEPA 从帕累托前沿选择父候选。分析阶段不加载算法，改进任务将本次选中的算法与领域技能一起保存为快照。未设置 `strategies` 的旧定义仍可使用全部三种方法。预算、验证与人工审批规则保持不变。

## 看证据，再谈效果

[11 月 21 日受控 Codex 验收](./docs/evidence/evolve-release-20261121.json)：3 轮优化、16 次原生 Harbor trial，最终 **6/6 独立对照通过、观测回归 0**。新训练/验证检查由 **0/2 → 2/2**，4 个历史变体保持通过；六组独立对照总 Token **下降 33.09%**，不含优化开销。这是小型合成回归集的一次结果，不是生产可靠性保证。

安装、Adopt/apply、活动版本标记、故障注入后的 `REGRESSED` 与逐字回滚也已验收。Claude Code 的额外原生检查与限制单独记录。

![受控故障注入后自动标记 REGRESSED](./docs/images/evolve-regressed-20261121.png)

[闭环操作与本次验收](./docs/EVOLVE.md)区分工程链路、受控复现与实际改善。历史研究与吞吐测试也保留原始口径：

- [Trace 数据平面压测](./docs/benchmarks/trace-capacity-20261108.md)
- [真实 Codex / Claude Code Trace 研究](./evals/agent-case-set/README.md)
- [历史工程验收](./docs/ACCEPTANCE.md)
- [架构](./docs/ARCHITECTURE.md)、[产品与 API](./SPEC.md)

## 开源与部署边界

Apache-2.0，第三方来源见 [NOTICE](./NOTICE)。这是自托管工程工具。Harbor 执行需要受信任的操作者和明确 Docker 权限；公开源码不等于开放匿名执行服务。
