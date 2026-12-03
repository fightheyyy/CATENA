# Web 工作流

React 只调用同源 Go API；认证、Signal、Case、Job、Artifact、Review 与 Delivery 的事实来源在后端。

## 四大模块与源码

| 模块 / 页面 | 路由 | 源码 | 职责 |
|---|---|---|---|
| Traces / 故障信号 | `/traces`、`/signals`、`/agents` | `src/TraceExplorer.tsx`、`src/SignalsWorkbench.tsx`、`src/TraceNarrative.tsx`、`src/AgentWorkspace.tsx` | Agent / Session / Trace 瀑布流与证据检查（支持 `?span=` 深链接）、确定性故障信号聚合、规则管理、一键草拟复现 Case 并启动 GEPA-Pareto 自动进化、CLI 桥接 |
| 评测 CI | `/reports`、`/issues`、`/datasets`、`/experiments`、`/versions` | `src/AnalysisWorkspace.tsx`、`src/Datasets.tsx` | 根因分析报告、冻结数据集、多 Harness（`codex` / `claude-code` / `dsh`）RSI 优化与 Harbor 隔离对照评测、帕累托前沿归档、人工审批、文件导出及 `openflywheel-cli apply` / `rollback` 交付 |
| Managed Agent | `/studio` | `src/AgentStudio.tsx` | Managed Execution Harness 运行态监控（活跃 Brain Workers、执行轮次、副作用熔断、沙箱策略）、常驻 Brain Worker 启动配置引导、受管分析 Agent 定义（System Prompt / Skills / Tools / Workflows）与版本快照 |
| 接入与模型 | `/connections`、`/settings` | `src/ApiManagementPage.tsx`、`src/App.tsx` | 目标生产 Agent 注册与 OTLP 密钥、Owner 分析模型服务配置、语言与主题设置 |

`src/navigation.ts` 管理 URL 与三模块映射；`src/useWorkspace.ts` 管理按页面加载与刷新；`src/api.ts` 是 API Client；`src/signals.ts` 封装故障信号筛选、Harness 推断与 CLI 命令拼接。

## Signal → Draft Case → Evolve 闭环

1. **确定性信号捕获**：`/signals` 聚合硬失败（工具重试循环、非零退出码、工具执行报错、链路异常终止与发版后回归），不依赖大模型打分。
2. **草拟复现 Case**：点击「一键进化（草拟复现 Case）」调用 `POST /v1/signals/{id}/draft-case`，在内联审阅抽屉中预览/编辑 Train 与 Held-out Validation 的 `instruction.md`、`Dockerfile`、`tests/test.sh` 确定性验证脚本及目标 Harness 基线（`AGENTS.md` / `CLAUDE.md` / `dsh-system-prompt.json`）。
3. **人工确认入库并启动进化**：确认后调用 `POST /v1/cases/confirm` 冻结入库并附带同 Harness 回归用例集，再调用 `POST /v1/signals/{id}/evolve` 启动 GEPA-Pareto 飞轮。
4. **Harbor 对照评测与交付**：在「评测 CI」审查 Baseline vs Candidate 对比与零回归门禁；人工采纳后可导出文件或复制 `openflywheel-cli apply <job_id> --adopt` / `openflywheel-cli rollback <job_id>` 落地与回滚。

## 必须保留的行为

- 报告先于历史任务；窄屏历史默认收起。问题分开呈现证据、假设、不确定性，原始 JSON 和引用可展开。
- 分析完成不自动优化；Signal 进化须经人工审阅草拟 Case 并显式确认后才入库并启动。
- Compare 保留缺失值；不把一次通过写成普遍提升。Review 只记录决定，不直接修改本地文件。
- 候选文件可展开、复制和下载；已有 Review 的任务不能删除。删除仍需确认。
- 深链接保持精确的 Trace / Span / Job，刷新和历史导航不能静默切换到其他记录。
- 异步请求支持取消和错误恢复；切换语言不触发多余的 Trace 详情重载；跨页面 API 失败不能阻断设置等独立入口。
- 密钥不写入页面或日志；凭证复制沿用已有受限流程。
- 中英文（同步 `document.documentElement.lang`）、深浅色及 390px 窄屏保持无横向溢出；表格在自身容器内横向滚动。

开发与验证见 [贡献指南](../CONTRIBUTING.md)，后端契约见 [Workflow](../docs/IMPROVEMENT_WORKFLOW.md)。
