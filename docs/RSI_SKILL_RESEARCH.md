# 用技能给托管 Agent 配备 RSI 算法

## 参考项目

根据 LlamaFactory 作者参与和 20+ 算法两条线索，最吻合的是 [PenguinHarness](https://github.com/Prism-Shadow/penguin-harness)。[工具包 RFC](https://github.com/Prism-Shadow/penguin-harness/blob/82f413e06669a6ed14caa1a7f1842d0c25a8a61b/rfcs/PRFC-0019-rsi-toolkits.zh.md) 将方法拆为可独立安装的插件，复用评测协议和记分板。[分发说明](https://github.com/Prism-Shadow/penguin-harness/blob/82f413e06669a6ed14caa1a7f1842d0c25a8a61b/changelog/0.2.19/2026-11-24-rsi-toolkit-market.zh.md) 区分了随附的默认工具包和市场按需安装的其他工具包。20+ 是项目方口径，未逐包验证。

[自我进化说明](https://github.com/Prism-Shadow/penguin-harness/blob/82f413e06669a6ed14caa1a7f1842d0c25a8a61b/packages/docs/content/self-improvement.zh.md) 把出题、评测和优化拆为不同角色。其默认流程依赖 Skill 指令和事后审计隔离评分信息。Catena 应保留引擎侧隔离和独立容器评测。

另一种实现见 [GaryTang32/RSI](https://github.com/GaryTang32/RSI)。它用一个 Claude Code 技能 `rsi-improve` 组织九种方法，分别是 GEPA、RRSI、autoresearch、Meta-Harness、SoL-Pi、Dream-RSI、EvoMap、Harness² 和 SkillOpt。

## 技能和执行器各做什么

- **技能负责选法。** `SKILL.md` 配合九份方法参考，指导 Agent 确认改进对象、任务和评分方式，重复测量基线波动，再解释选法、预算和结果。
- **Python 包负责运行。** 项目把任务和评分封装成 `Domain`，让不同算法复用同一组任务、评分器和预算。仅复制技能文档无法运行这些实现。各方法保留候选的规则也不同，不能把基线噪声阈值当成所有算法的默认行为。详见[上游安装和运行说明](https://github.com/GaryTang32/RSI#3-install-the-skill)。
- **算法决定如何利用反馈。** 以 [GEPA 原论文](https://arxiv.org/pdf/2507.19457) 为例，优化器根据执行轨迹、工具输出和评分反馈诊断失败，提出并测试提示词修改。它从 Pareto 前沿中选择在不同样本上表现突出的候选，保留互补的改进方向。

## Catena 设计提案

一个 Managed Agent 可备选多种方法。每个改进任务只启用一个算法 Skill，配合现有目标格式约束。Agent Studio 的领域 Skill 仍可并用。先用现有三种策略验证设计，不增加策略 DSL、插件市场、调度服务或新的 Agent 角色。

### 一次运行如何选择

1. 在 [Agent Studio](../frontend/src/AgentStudio.tsx) 的 flywheel 定义上增设可选的 `strategies`，只保存允许的内置策略 ID。例如某团队可选 `reflexion-multi-round` 和 `gepa-pareto`。缺省兼容旧定义，显式空列表、重复和未知 ID 拒绝。单项时自动选中。多项时沿用入口默认值，默认值不在允许列表时要求明确选择。无定义的旧任务保留现有行为。
2. 复用 [Signals](../frontend/src/SignalsWorkbench.tsx)、[分析工作区](../frontend/src/AnalysisWorkspace.tsx)、Studio 和 CLI 的单值 `strategy`。不新增第二个算法参数。保留 [evolve](../backend/internal/control/evolve.go) 默认 GEPA 和[引擎](../engine/catena_engine/strategies.py)缺省单轮的差异。用户填写的 `strategy_guidance` 仍作为不可信补充信息。
3. Go 在 [flywheel](../backend/internal/control/flywheel.go) 入口检查策略，创建 [improve job](../backend/internal/control/analysis_job.go) 时按源分析任务保存的定义再次校验，覆盖直接调用。只向改进任务的定义副本追加选中的内置 DefinitionSkill，冻结正文与版本摘要，重试沿用快照。无定义时须保持原 profile 的工具权限。禁止内置名与用户技能重名，不挤占用户已有的 16 个名额。
4. 复用 [Brain 注册和调用](../engine/brain/runtime.ts)。运行时只看到一个算法 Skill。分析任务照旧调用 trace-analysis。让 [harness-improvement](../engine/brain/skills/harness-improvement/SKILL.md) 只描述通用证据和修改原则，JSON 结构交给 [Coding](../engine/brain/profiles/coding-agent-optimize.json) 和 [DSH](../engine/brain/profiles/dsh-optimize.json) 各自规定，消除当前通用 Skill 强制 personaPrefix 的冲突。
5. [Experiment.run](../engine/catena_engine/improvement.py) 继续负责训练探测、去重、预算、冻结与验证。记录策略 ID、Skill 内容哈希、引擎版本、父候选、探测结果和总消耗。Skill 无权注册工具、改评分器、读验证集或发布。Go 与 [Python](../engine/catena_engine/contracts.py) 同步禁止用内置算法 Skill 名作为交付目标。保留人工采纳和回滚。

### 首批方法的差异

| 策略 | Skill 给模型的工作 | 引擎强制执行 |
| --- | --- | --- |
| single-shot | 从基线找一个可验证原因，提出最小改动 | 仅一轮 |
| reflexion-multi-round | 对比上轮预期和实际行为，修订未成立的假设 | 以上轮为父代，冻结最后一个有效候选 |
| gepa-pareto | 对照当前父代与历史轨迹，在保留有效行为的前提下尝试降低成本 | 从前沿按训练质量、Token、耗时择优选父和选优，属于 GEPA 启发式实现 |

[当前轮次输入](../engine/catena_engine/strategies.py) 只在后续轮次给出父代及训练观察。GEPA 的父代可能来自更早轮次。示例 Skill 正文可写为：

> 第一轮读取基线，描述一次可观察的失败并提出一处通用改动。后续按 current_parent.candidate_id 查找对应训练观察，先确认父代已解决哪些问题。若仍失败，只改一个未解决的行为。若已成功，试着删去一次冗余调用并保留原有回退条件。用 text 说明证据、假设和预期影响，按当前 profile 返回候选。不要猜测隐藏分数或复制题目答案。

例如缺少 rg 时，第一轮建议失败后改用 grep。第二轮若训练轨迹显示每次搜索仍先执行一次失败的 rg，可尝试让目标 Agent 在同一环境中复用已知的工具可用性。另用有 rg 的独立环境检查是否错误地永久禁用了它。

### 如何扩展

若仅改变提案写法，沿用原搜索策略，作为 Skill 版本比较。若需要新的反馈、候选数或淘汰规则，先实现并测试引擎行为，再开放方法。例子是 [OPRO](https://arxiv.org/abs/2309.03409) 需要历史指令和分数。当前优化输入隐去训练质量分，也没有完整的历史指令与分数对。先保持该边界，不把普通多轮反思标成 OPRO。若以后引入公开训练分，应单独评审数据契约，始终隔离验证集。

### 验收

- Go、Brain 和前端覆盖旧定义、限制列表、直接调用、重试、同名冲突及两种输出格式。用同一定义分别发起两种任务，断言分析阶段无算法，改进阶段各仅加载选中的一个，目标文件无平台技能。
- Python 用预置探测结果构造第二轮比第一轮差的情形，断言第三轮反思沿用第二轮、Pareto 回到第一轮。检查实际父代 ID、最终选择、预算预留、重复停止和验证信息隔离。
- 比较同一策略启用新 Skill 前后，固定模型、任务、初始文件和预算，重复测量独立通过率、历史回归和含优化开销的总成本。先用现有 rg 用例验证接线，再用不同真实失败验证泛化。若无稳定收益则保留旧版本。

本次为调研和设计，未修改运行逻辑，未运行第三方算法或验证收益。
