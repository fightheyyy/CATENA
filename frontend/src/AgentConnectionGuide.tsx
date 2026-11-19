import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { agentConnectionConfig, type ConnectionShell } from "./agentConnection";
import { copyText } from "./clipboard";
import { Icon } from "./Icons";
import type { AgentSummary, ApiToken } from "./types";

const labels = {
  zh: {
    title: "配置 Agent 接入",
    shell: "终端类型",
    copy: "复制完整配置",
    copied: "配置已复制",
    copying: "正在复制…",
    hidden: "预览仅展示占位符；点击复制时注入真实密钥至剪贴板。",
    run: "在运行目标 Agent 的终端中执行配置，重启后执行一次任务即可上报。",
    capture: "Codex CLI / Claude Code 完整采集需启用 Runtime 插件。",
    docs: "采集文档",
    waiting: "等待首条 Trace 或对话",
    checking: "正在检测接入状态",
    connected: "已收到这个 Agent 的数据",
    timeout: "暂未收到数据，请核对地址与密钥后重新检测。",
    failed: "检测失败，尚未确认接入状态",
    retry: "重新检测",
    open: "查看 Agent",
    close: "收起",
    copyFailed: "复制失败，请允许浏览器访问剪贴板后重试。",
  },
  en: {
    title: "Configure Agent ingestion",
    shell: "Terminal",
    copy: "Copy full configuration",
    copied: "Configuration copied",
    copying: "Copying…",
    hidden: "Preview uses a placeholder; copying injects the real credential into clipboard only.",
    run: "Run this snippet in your Agent's terminal, restart the Agent, then run a task.",
    capture: "Full Codex CLI / Claude Code capture requires the Runtime tap plugin.",
    docs: "Tap docs",
    waiting: "Waiting for the first Trace or conversation",
    checking: "Checking ingestion status",
    connected: "Evidence received from this Agent",
    timeout: "No evidence received yet. Verify endpoint and key, then retry.",
    failed: "Could not confirm ingestion status",
    retry: "Check again",
    open: "View Agent",
    close: "Close",
    copyFailed: "Copy failed. Allow clipboard access and try again.",
  },
} as const;

export function AgentConnectionGuide({
  agent,
  credential,
  locale,
  onRefresh,
  onOpen,
  onClose,
}: {
  agent: AgentSummary;
  credential: ApiToken;
  locale: "zh" | "en";
  onRefresh: () => Promise<void>;
  onOpen: (agentID: string) => void;
  onClose: () => void;
}) {
  const t = labels[locale];
  const heading = useRef<HTMLHeadingElement>(null);
  const [shell, setShell] = useState<ConnectionShell>(navigator.platform.startsWith("Win") ? "powershell" : "sh");
  const [state, setState] = useState<"checking" | "waiting" | "connected" | "timeout" | "failed">("checking");
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const [copying, setCopying] = useState(false);
  const [copied, setCopied] = useState(false);
  const preview = agentConnectionConfig(window.location.origin, agent.display_name, shell);

  useEffect(() => {
    heading.current?.focus();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const deadline = Date.now() + 120000;
    let timer = 0;
    setState("checking");
    const check = async () => {
      if (Date.now() >= deadline) {
        setState("timeout");
        return;
      }
      if (document.hidden) {
        timer = window.setTimeout(() => void check(), 3000);
        return;
      }
      try {
        const result = await api.registeredAgent(agent.agent_id, controller.signal);
        if (controller.signal.aborted) return;
        if (result.connected) {
          setState("connected");
          void onRefresh();
          return;
        }
        setState("waiting");
        timer = window.setTimeout(() => void check(), 3000);
      } catch {
        if (!controller.signal.aborted) setState("failed");
      }
    };
    void check();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [agent.agent_id, credential.id, retry, onRefresh]);

  const copyConfig = async () => {
    if (copying) return;
    setCopying(true);
    setCopied(false);
    setError("");
    try {
      const result = await api.revealApiToken(credential.id);
      if (!(await copyText(agentConnectionConfig(window.location.origin, agent.display_name, shell, result.token)))) {
        throw new Error(t.copyFailed);
      }
      setCopied(true);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : t.copyFailed);
    } finally {
      setCopying(false);
    }
  };

  return (
    <section className="agent-connection-guide" aria-labelledby="connection-guide-title">
      <header className="guide-head">
        <div>
          <h2 id="connection-guide-title" ref={heading} tabIndex={-1}>
            {t.title} · {agent.display_name}
          </h2>
          <p className="muted-text">{t.hidden}</p>
        </div>
        <button className="ghost-button xs" type="button" onClick={onClose}>
          <Icon name="close" />
          <span>{t.close}</span>
        </button>
      </header>

      <div className="guide-toolbar">
        <label className="guide-shell-select">
          <span>{t.shell}</span>
          <select
            value={shell}
            onChange={(event) => {
              setShell(event.target.value as ConnectionShell);
              setCopied(false);
            }}
          >
            <option value="sh">macOS / Linux (sh)</option>
            <option value="powershell">Windows (PowerShell)</option>
          </select>
        </label>
        <button className="secondary-button compact" type="button" disabled={copying} onClick={() => void copyConfig()}>
          <Icon name={copied ? "check" : "copy"} />
          <span>{copying ? t.copying : copied ? t.copied : t.copy}</span>
        </button>
      </div>

      <pre className="code-well mono connection-config-preview">
        <code>{preview}</code>
      </pre>

      {error ? <p className="inline-alert error" role="alert">{error}</p> : null}

      <p className="guide-note">
        {t.run} {t.capture}{" "}
        <a href="https://github.com/fightheyyy/OpenFlywheel/tree/main/tap#readme" target="_blank" rel="noreferrer">
          {t.docs} ↗
        </a>
      </p>

      <div className={`connection-check state-${state}`} role="status">
        <div className="connection-check-left">
          <i className={`status-dot ${state === "connected" ? "ok" : state === "failed" ? "error" : "warn"}`} />
          <strong>{t[state]}</strong>
        </div>
        {state === "connected" ? (
          <button className="primary-button compact" type="button" onClick={() => onOpen(agent.agent_id)}>
            {t.open}
          </button>
        ) : state === "failed" || state === "timeout" ? (
          <button className="secondary-button compact" type="button" onClick={() => setRetry((value) => value + 1)}>
            {t.retry}
          </button>
        ) : null}
      </div>
    </section>
  );
}
