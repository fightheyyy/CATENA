import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "./api";
import { registeredAgentSummaries } from "./agentConnection";
import { copyText } from "./clipboard";
import { AgentConnectionGuide } from "./AgentConnectionGuide";
import { Icon } from "./Icons";
import type { AgentSummary, ApiToken, AnalysisModelSettings, SystemStatus, WorkspaceData } from "./types";

type Locale = "zh" | "en";

const apiCopy = {
  zh: {
    harnessTitle: "Managed Execution Harness",
    harnessWorkers: "活跃 Brain Workers",
    harnessRunning: "运行中 / 排队",
    harnessCompleted: "已完成 / 失败",
    harnessBlocked: "副作用熔断",
    harnessSandbox: "沙箱策略",
    llmTitle: "分析模型服务",
    llmProvider: "Provider",
    llmBaseURL: "Base URL",
    llmModel: "Model",
    llmAPIKey: "API Key",
    llmProviderPlaceholder: "openai / anthropic",
    llmBaseURLPlaceholder: "https://api.openai.com/v1",
    llmModelPlaceholder: "gpt-5.5",
    llmAPIKeyPlaceholder: "sk-...",
    llmAPIKeySaved: "已安全保存；留空保持不变",
    llmSave: "保存配置",
    llmSaving: "正在保存…",
    llmSaved: "模型配置已保存。",
    llmConfigured: "已配置",
    llmMissing: "未配置",
    llmClear: "清除配置",
    llmConfirmClear: "确认清除",
    llmCleared: "LLM 配置已清除。",
    createTitle: "接入目标 Agent",
    agentName: "目标 Agent 名称",
    placeholder: "例如：我的 Codex",
    create: "生成接入密钥",
    creating: "正在生成…",
    created: "密钥已生成，请使用下方配置命令完成接入。",
    otlp: "OTLP Trace Endpoint",
    keys: "已接入的目标 Agent",
    empty: "还没有接入目标 Agent。",
    connected: "接入正常",
    waiting: "等待首条数据",
    paused: "接入已停用",
    retained: "历史数据保留",
    noData: "未上传",
    noKey: "密钥已撤销",
    copy: "复制",
    copied: "已复制",
    copyOtlp: "复制 OTLP Trace 接收地址",
    revoke: "撤销密钥",
    confirmRevoke: "确认撤销",
    recreate: "重新生成",
  },
  en: {
    harnessTitle: "Managed Execution Harness",
    harnessWorkers: "Active Workers",
    harnessRunning: "Running / Queued",
    harnessCompleted: "Completed / Failed",
    harnessBlocked: "Side-effect Blocked",
    harnessSandbox: "Sandbox Policy",
    llmTitle: "Analysis Model Service",
    llmProvider: "Provider",
    llmBaseURL: "Base URL",
    llmModel: "Model",
    llmAPIKey: "API key",
    llmProviderPlaceholder: "openai / anthropic",
    llmBaseURLPlaceholder: "https://api.openai.com/v1",
    llmModelPlaceholder: "gpt-5.5",
    llmAPIKeyPlaceholder: "sk-...",
    llmAPIKeySaved: "Stored securely; leave blank to keep",
    llmSave: "Save configuration",
    llmSaving: "Saving…",
    llmSaved: "Model configuration saved.",
    llmConfigured: "Configured",
    llmMissing: "Not configured",
    llmClear: "Clear",
    llmConfirmClear: "Confirm clear",
    llmCleared: "LLM configuration cleared.",
    createTitle: "Connect Target Agent",
    agentName: "Target Agent name",
    placeholder: "e.g. My Codex",
    create: "Generate ingest key",
    creating: "Generating…",
    created: "Key generated. Copy the setup script below.",
    otlp: "OTLP Trace Endpoint",
    keys: "Connected Target Agents",
    empty: "No target Agent connected yet.",
    connected: "Active",
    waiting: "Waiting",
    paused: "Paused",
    retained: "History retained",
    noData: "No data",
    noKey: "Key revoked",
    copy: "Copy",
    copied: "Copied",
    copyOtlp: "Copy OTLP Trace ingest endpoint",
    revoke: "Revoke key",
    confirmRevoke: "Confirm revoke",
    recreate: "Regenerate",
  },
} as const;

type LocalAgent = {
  summary: AgentSummary;
  credential: ApiToken;
};

export function ApiManagementPage({
  locale,
  workspace,
  onRefresh,
  onOpenAgent,
}: {
  locale: Locale;
  workspace: WorkspaceData;
  onRefresh: () => Promise<void>;
  onOpenAgent: (agentID: string) => void;
}) {
  const t = apiCopy[locale];
  const nameField = useRef<HTMLInputElement>(null);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [localAgent, setLocalAgent] = useState<LocalAgent | null>(null);
  const [setupAgentID, setSetupAgentID] = useState("");
  const [credentialBusy, setCredentialBusy] = useState(false);
  const [localCredentials, setLocalCredentials] = useState<Record<string, ApiToken>>({});
  const [copiedID, setCopiedID] = useState("");
  const [copiedEndpoint, setCopiedEndpoint] = useState(false);
  const [confirmID, setConfirmID] = useState("");
  const [revokedAgentIDs, setRevokedAgentIDs] = useState<Set<string>>(() => new Set());
  const [systemStatus, setSystemStatus] = useState<SystemStatus | null>(null);

  const [llm, setLLM] = useState<AnalysisModelSettings>({
    provider: "",
    base_url: "",
    model: "",
    api_key_configured: false,
    configured: false,
  });
  const [llmProvider, setLLMProvider] = useState("openai");
  const [llmBaseURL, setLLMBaseURL] = useState("");
  const [llmModel, setLLMModel] = useState("");
  const [llmAPIKey, setLLMAPIKey] = useState("");
  const [llmBusy, setLLMBusy] = useState(false);
  const [llmMessage, setLLMMessage] = useState("");
  const [llmError, setLLMError] = useState("");
  const [confirmLLMClear, setConfirmLLMClear] = useState(false);
  const otlpEndpoint = `${window.location.origin}/v1/otlp/v1/traces`;

  useEffect(() => {
    const controller = new AbortController();
    api
      .systemStatus(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) setSystemStatus(value);
      })
      .catch(() => {
        /* System status is optional in minimal fixtures. */
      });
    return () => controller.abort();
  }, []);

  useEffect(() => {
    let active = true;
    api
      .llmConfig()
      .then((value) => {
        if (!active) return;
        setLLM(value);
        setLLMProvider(value.provider || "openai");
        setLLMBaseURL(value.base_url || "");
        setLLMModel(value.model || "");
      })
      .catch((cause) => {
        if (active) setLLMError(cause instanceof Error ? cause.message : "Request failed");
      });
    return () => {
      active = false;
    };
  }, []);

  const saveLLM = async () => {
    if (!llmProvider.trim() || !llmBaseURL.trim() || !llmModel.trim() || (!llm.api_key_configured && !llmAPIKey.trim()) || llmBusy) return;
    setLLMBusy(true);
    setLLMError("");
    setLLMMessage("");
    try {
      const value = await api.saveLLMConfig({
        provider: llmProvider.trim(),
        base_url: llmBaseURL.trim(),
        model: llmModel.trim(),
        api_key: llmAPIKey,
      });
      setLLM(value);
      setLLMAPIKey("");
      setLLMMessage(t.llmSaved);
    } catch (cause) {
      setLLMError(cause instanceof Error ? cause.message : "Request failed");
    } finally {
      setLLMBusy(false);
    }
  };

  const clearLLM = async () => {
    if (!confirmLLMClear) {
      setConfirmLLMClear(true);
      return;
    }
    setLLMBusy(true);
    setLLMError("");
    try {
      await api.deleteLLMConfig();
      setLLM({ provider: "", base_url: "", model: "", api_key_configured: false, configured: false });
      setLLMProvider("openai");
      setLLMBaseURL("");
      setLLMModel("");
      setLLMAPIKey("");
      setLLMMessage(t.llmCleared);
      setConfirmLLMClear(false);
    } catch (cause) {
      setLLMError(cause instanceof Error ? cause.message : "Request failed");
    } finally {
      setLLMBusy(false);
    }
  };

  const copyEndpoint = async () => {
    const ok = await copyText(otlpEndpoint);
    setCopiedEndpoint(ok);
    if (ok) window.setTimeout(() => setCopiedEndpoint(false), 1800);
    else setError(locale === "zh" ? "复制失败，请允许剪贴板访问后重试。" : "Copy failed. Allow clipboard access and retry.");
  };

  const agents = useMemo(() => {
    const current = registeredAgentSummaries(workspace.agents);
    if (!localAgent || current.some((agent) => agent.agent_id === localAgent.summary.agent_id)) return current;
    return [localAgent.summary, ...current];
  }, [localAgent, workspace.agents]);

  const credentialFor = (agent: AgentSummary) => {
    if (revokedAgentIDs.has(agent.agent_id)) return undefined;
    return localCredentials[agent.agent_id] ?? (localAgent?.summary.agent_id === agent.agent_id ? localAgent.credential : agent.credential);
  };
  const setupAgent = agents.find((agent) => agent.agent_id === setupAgentID);
  const setupCredential = setupAgent ? credentialFor(setupAgent) : undefined;

  const createAgent = async () => {
    if (!name.trim() || busy) return;
    setBusy(true);
    setError("");
    setMessage("");
    try {
      const result = await api.createAgent(name.trim());
      const summary: AgentSummary = {
        agent_id: result.agent.agent_id,
        display_name: result.agent.display_name,
        identity_source: "registered",
        runtime_kind: result.agent.runtime_kind,
        registered: true,
        connected: false,
        conversation_count: 0,
        credential: result.api_token,
        trace_count: 0,
        span_count: 0,
        error_count: 0,
        last_seen_at: "",
      };
      setLocalAgent({ summary, credential: result.api_token });
      setSetupAgentID(summary.agent_id);
      setName("");
      setMessage(t.created);
      void onRefresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Request failed");
    } finally {
      setBusy(false);
    }
  };

  const copyKey = async (agent: AgentSummary, credential: ApiToken) => {
    if (credentialBusy) return;
    setCredentialBusy(true);
    setError("");
    try {
      const result = await api.revealApiToken(credential.id);
      const copied = await copyText(result.token);
      setCopiedID(copied ? agent.agent_id : "");
      if (copied) window.setTimeout(() => setCopiedID(""), 1800);
      else setError(locale === "zh" ? "复制失败，请允许剪贴板访问后重试。" : "Copy failed. Allow clipboard access and retry.");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Request failed");
    } finally {
      setCredentialBusy(false);
    }
  };

  const createKey = async (agent: AgentSummary) => {
    if (credentialBusy) return;
    setCredentialBusy(true);
    setError("");
    try {
      const result = await api.createAgentConnectionKey(agent.agent_id);
      setLocalCredentials((current) => ({ ...current, [agent.agent_id]: result.api_token }));
      setRevokedAgentIDs((current) => {
        const next = new Set(current);
        next.delete(agent.agent_id);
        return next;
      });
      setSetupAgentID(agent.agent_id);
      void onRefresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Request failed");
    } finally {
      setCredentialBusy(false);
    }
  };

  const revokeKey = async (agent: AgentSummary, credential: ApiToken) => {
    if (credentialBusy) return;
    if (confirmID !== credential.id) {
      setConfirmID(credential.id);
      return;
    }
    setError("");
    setCredentialBusy(true);
    try {
      await api.deleteApiToken(credential.id);
      setConfirmID("");
      setRevokedAgentIDs((current) => new Set(current).add(agent.agent_id));
      setCopiedID((current) => (current === agent.agent_id ? "" : current));
      void onRefresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Request failed");
    } finally {
      setCredentialBusy(false);
    }
  };

  const harness = systemStatus?.harness;
  const turns = harness?.brain_turns;

  return (
    <section className="page connections-page">
      <section className="harness-status-bar" aria-label={t.harnessTitle}>
        <div className="harness-bar-title">
          <span className={`live-dot ${systemStatus?.status === "ready" || systemStatus?.status === "ok" ? "ok" : ""}`} />
          <strong>{t.harnessTitle}</strong>
          <span className="badge mono">{harness?.mode ?? systemStatus?.status ?? "checking"}</span>
        </div>
        <div className="harness-metrics">
          <div className="harness-metric">
            <span>{t.harnessWorkers}</span>
            <strong className="mono">{turns ? turns.active_workers : "—"}</strong>
          </div>
          <div className="harness-metric">
            <span>{t.harnessRunning}</span>
            <strong className="mono">{turns ? `${turns.running} / ${turns.queued}` : "—"}</strong>
          </div>
          <div className="harness-metric">
            <span>{t.harnessCompleted}</span>
            <strong className="mono">{turns ? `${turns.completed} / ${turns.failed}` : "—"}</strong>
          </div>
          <div className={`harness-metric ${turns && turns.unsafe_side_effect_blocked > 0 ? "warn" : ""}`}>
            <span>{t.harnessBlocked}</span>
            <strong className="mono">{turns ? turns.unsafe_side_effect_blocked : "—"}</strong>
          </div>
          <div className="harness-metric policy">
            <span>{t.harnessSandbox}</span>
            <code className="mono">{harness?.sandbox_policy ?? systemStatus?.trace_store ?? "—"}</code>
          </div>
        </div>
      </section>

      <div className="connections-grid">
        <section className="surface-card">
          <header className="card-head">
            <div>
              <span className="eyebrow">OTLP INGEST</span>
              <h2>{t.createTitle}</h2>
            </div>
            <span className="count-pill mono">{agents.length}</span>
          </header>

          <form
            className="inline-create-form"
            onSubmit={(event) => {
              event.preventDefault();
              void createAgent();
            }}
          >
            <label className="form-field grow">
              <span>{t.agentName}</span>
              <input
                ref={nameField}
                value={name}
                maxLength={80}
                autoComplete="off"
                placeholder={t.placeholder}
                onChange={(event) => setName(event.target.value)}
              />
            </label>
            <button className="primary-button compact" type="submit" disabled={!name.trim() || busy}>
              <Icon name="plus" />
              <span>{busy ? t.creating : t.create}</span>
            </button>
          </form>

          {error || message ? (
            <p className={error ? "inline-alert error" : "inline-alert ok"} role={error ? "alert" : "status"}>
              {error || message}
            </p>
          ) : null}

          <div className="otlp-bar">
            <span className="otlp-label">{t.otlp}</span>
            <div className="otlp-value">
              <EndpointAddress value={otlpEndpoint} />
              <button
                className="ghost-button xs"
                type="button"
                aria-label={t.copyOtlp}
                onClick={() => void copyEndpoint()}
              >
                <Icon name={copiedEndpoint ? "check" : "copy"} />
                <span>{copiedEndpoint ? t.copied : t.copy}</span>
              </button>
            </div>
          </div>

          {setupAgent && setupCredential ? (
            <AgentConnectionGuide
              key={setupAgent.agent_id}
              agent={setupAgent}
              credential={setupCredential}
              locale={locale}
              onRefresh={onRefresh}
              onOpen={onOpenAgent}
              onClose={() => setSetupAgentID("")}
            />
          ) : null}

          <div className="connected-agents-block">
            <div className="subhead-row">
              <h3>{t.keys}</h3>
              <span className="muted-meta mono">{agents.length}</span>
            </div>
            {agents.length === 0 ? (
              <div className="empty-inline-card">
                <p className="muted-text">{t.empty}</p>
              </div>
            ) : (
              <div className="token-list">
                {agents.map((agent) => {
                  const credential = credentialFor(agent);
                  return (
                    <article className="token-row" key={agent.agent_id}>
                      <div className="token-identity">
                        <div className="token-name-line">
                          <i className={`status-dot ${credential ? (agent.connected ? "ok" : "warn") : "muted"}`} />
                          <strong>{agent.display_name}</strong>
                          <span className={`status-badge ${credential ? (agent.connected ? "ok" : "neutral") : "neutral"}`}>
                            {credential ? (agent.connected ? t.connected : t.waiting) : t.paused}
                          </span>
                        </div>
                        <div className="token-sub-line">
                          <code className="mono">{credential?.masked_token ?? t.noKey}</code>
                          {!credential ? <small className="muted-meta">{agent.connected ? t.retained : t.noData}</small> : null}
                        </div>
                      </div>
                      <div className="token-actions">
                        {credential ? (
                          <>
                            <button className="ghost-button xs" type="button" onClick={() => setSetupAgentID(agent.agent_id)}>
                              {locale === "zh" ? "接入配置" : "Setup"}
                            </button>
                            <button className="ghost-button xs" type="button" disabled={credentialBusy} onClick={() => void copyKey(agent, credential)}>
                              {copiedID === agent.agent_id ? t.copied : t.copy}
                            </button>
                            <button className="danger-ghost-button xs" type="button" disabled={credentialBusy} onClick={() => void revokeKey(agent, credential)}>
                              {confirmID === credential.id ? t.confirmRevoke : t.revoke}
                            </button>
                            {confirmID === credential.id ? (
                              <button className="ghost-button xs" type="button" disabled={credentialBusy} onClick={() => setConfirmID("")}>
                                {locale === "zh" ? "取消" : "Cancel"}
                              </button>
                            ) : null}
                          </>
                        ) : (
                          <button className="ghost-button xs" type="button" disabled={credentialBusy} onClick={() => void createKey(agent)}>
                            {t.recreate}
                          </button>
                        )}
                      </div>
                    </article>
                  );
                })}
              </div>
            )}
          </div>
        </section>

        <section className="surface-card">
          <header className="card-head">
            <div>
              <span className="eyebrow">ANALYSIS BRAIN LLM</span>
              <h2>{t.llmTitle}</h2>
            </div>
            <span className={`status-badge ${llm.configured ? "ok" : "neutral"}`}>
              {llm.configured ? t.llmConfigured : t.llmMissing}
            </span>
          </header>

          <form
            className="stack-form"
            onSubmit={(event) => {
              event.preventDefault();
              void saveLLM();
            }}
          >
            <div className="two-col-fields">
              <label className="form-field">
                <span>{t.llmProvider}</span>
                <input
                  list="llm-provider-options"
                  value={llmProvider}
                  maxLength={128}
                  autoComplete="off"
                  placeholder={t.llmProviderPlaceholder}
                  onChange={(event) => setLLMProvider(event.target.value)}
                />
              </label>
              <datalist id="llm-provider-options">
                <option value="openai" />
                <option value="anthropic" />
                <option value="google" />
              </datalist>
              <label className="form-field">
                <span>{t.llmModel}</span>
                <input
                  className="mono"
                  value={llmModel}
                  maxLength={240}
                  autoComplete="off"
                  placeholder={t.llmModelPlaceholder}
                  onChange={(event) => setLLMModel(event.target.value)}
                />
              </label>
            </div>

            <label className="form-field">
              <span>{t.llmBaseURL}</span>
              <input
                type="url"
                className="mono"
                value={llmBaseURL}
                maxLength={1000}
                autoComplete="url"
                placeholder={t.llmBaseURLPlaceholder}
                onChange={(event) => setLLMBaseURL(event.target.value)}
              />
            </label>

            <label className="form-field">
              <span>{t.llmAPIKey}</span>
              <input
                type="password"
                className="mono"
                value={llmAPIKey}
                maxLength={16384}
                autoComplete="new-password"
                placeholder={llm.api_key_configured ? t.llmAPIKeySaved : t.llmAPIKeyPlaceholder}
                onChange={(event) => setLLMAPIKey(event.target.value)}
              />
            </label>

            <div className="form-actions">
              <button
                className="primary-button compact"
                type="submit"
                disabled={llmBusy || !llmProvider.trim() || !llmBaseURL.trim() || !llmModel.trim() || (!llm.api_key_configured && !llmAPIKey.trim())}
              >
                {llmBusy ? t.llmSaving : t.llmSave}
              </button>
              {llm.configured ? (
                <button
                  className={confirmLLMClear ? "danger-ghost-button" : "ghost-button compact"}
                  type="button"
                  disabled={llmBusy}
                  onClick={() => void clearLLM()}
                >
                  {confirmLLMClear ? t.llmConfirmClear : t.llmClear}
                </button>
              ) : null}
            </div>

            {llmError || llmMessage ? (
              <p className={llmError ? "inline-alert error" : "inline-alert ok"} role={llmError ? "alert" : "status"}>
                {llmError || llmMessage}
              </p>
            ) : null}
          </form>
        </section>
      </div>
    </section>
  );
}

function EndpointAddress({ value }: { value: string }) {
  const origin = new URL(value).origin;
  return (
    <code className="mono endpoint-code-text">
      {origin}
      <wbr />
      {value.slice(origin.length)}
    </code>
  );
}
