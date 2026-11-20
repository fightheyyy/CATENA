import { Datasets } from "./Datasets";
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { CSSProperties } from "react";
import { api } from "./api";
import { navigationModule, primaryNavigationRoutes, readNavigation, navigationURL, type Route, type EvidenceSelection } from "./navigation";
import { useWorkspace } from "./useWorkspace";
import { CatenaMark, Icon, type IconName } from "./Icons";
import type { AnalysisJob, Session, WorkspaceData } from "./types";

const AgentWorkspace = lazy(() => import("./AgentWorkspace").then((module) => ({ default: module.AgentWorkspace })));
const ApiManagementPage = lazy(() => import("./ApiManagementPage").then((module) => ({ default: module.ApiManagementPage })));
const AgentStudio = lazy(() => import("./AgentStudio").then((module) => ({ default: module.AgentStudio })));
const WorkbenchWorkspace = lazy(() => import("./WorkbenchWorkspace").then((module) => ({ default: module.WorkbenchWorkspace })));
const AnalysisWorkspace = lazy(() => import("./AnalysisWorkspace").then((module) => ({ default: module.AnalysisWorkspace })));
const TraceExplorer = lazy(() => import("./TraceExplorer").then((module) => ({ default: module.TraceExplorer })));

type Locale = "zh" | "en";
type Theme = "system" | "light" | "dark";

const copy = {
  zh: {
    nav: {
      connections: "接入与策略",
      studio: "诊断策略",
      reports: "评测 CI",
      home: "概览",
      assistant: "诊断策略",
      cases: "评测",
      agents: "Agent",
      apiKeys: "接入与策略",
      conversations: "对话",
      traces: "Traces",
      signals: "故障信号",
      issues: "分析发现",
      datasets: "冻结数据集",
      evolution: "对比评测",
      versions: "版本与交付",
      settings: "设置",
    },
    signIn: "使用 GitHub 登录",
    oauthFlowExpired: "登录流程已过期或从另一个地址发起，请重新登录。",
    oauthUpstreamUnavailable: "GitHub 连接暂时超时，请重新登录。",
    oauthCancelled: "GitHub 授权已取消，可随时重新登录。",
    landingEyebrow: "PRODUCTION AGENT OBSERVABILITY & EVAL CI",
    landingTitle: "面向生产 Agent 的故障取证、冻结评测与防回归交付",
    landingBody: "采集真实 OTLP Trace，按因果链定位根因，在隔离容器中对照评测 Prompt 与 Skill 补丁，人工审批后安全交付并保留回滚基线。",
    landingNote: "目标 Agent 留在你的环境中运行；OpenFlywheel 负责证据链、容器隔离与发布门禁。",
    settingsTitle: "设置",
    language: "界面语言",
    theme: "外观主题",
    themeSystem: "跟随系统",
    themeLight: "浅色",
    themeDark: "深色",
    retry: "重试",
    account: "账户",
    accountSettings: "设置",
    switchAccount: "切换账户",
    signOut: "退出登录",
    loading: "正在加载 OpenFlywheel",
    loadFailed: "无法读取平台状态",
  },
  en: {
    nav: {
      connections: "Connections",
      studio: "Policies",
      reports: "Eval CI",
      home: "Overview",
      assistant: "Policies",
      cases: "Evaluations",
      agents: "Agents",
      apiKeys: "Connections",
      conversations: "Conversations",
      traces: "Traces",
      signals: "Signals",
      issues: "Findings",
      datasets: "Datasets",
      evolution: "Evaluations",
      versions: "Releases",
      settings: "Settings",
    },
    signIn: "Continue with GitHub",
    oauthFlowExpired: "This sign-in flow expired or originated elsewhere. Please restart sign-in.",
    oauthUpstreamUnavailable: "GitHub timed out temporarily. Please restart sign-in.",
    oauthCancelled: "GitHub authorization was cancelled. Restart anytime.",
    landingEyebrow: "PRODUCTION AGENT OBSERVABILITY & EVAL CI",
    landingTitle: "Observability and Eval CI for Production Agents",
    landingBody: "Capture causal OTLP Traces, freeze SHA-256 regression contracts, evaluate Prompt/Skill patches in isolated Harbor containers, and ship only after human review.",
    landingNote: "Target Agents stay in your runtime; OpenFlywheel owns evidence, isolation, and release gates.",
    settingsTitle: "Settings",
    language: "Language",
    theme: "Appearance",
    themeSystem: "System",
    themeLight: "Light",
    themeDark: "Dark",
    retry: "Retry",
    account: "Account",
    accountSettings: "Settings",
    switchAccount: "Switch account",
    signOut: "Sign out",
    loading: "Loading OpenFlywheel",
    loadFailed: "Could not load platform state",
  },
} as const;

function useRoute() {
  const [selection, setSelection] = useState(() => readNavigation(window.location));
  useEffect(() => {
    const onPopState = () => setSelection(readNavigation(window.location));
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);
  const navigate = useCallback((next: Route, evidence: EvidenceSelection = {}) => {
    const url = navigationURL(next, evidence);
    if (url === window.location.pathname + window.location.search) return;
    window.history.pushState({}, "", url);
    setSelection(readNavigation(window.location));
    window.scrollTo({ top: 0, behavior: "instant" });
  }, []);
  return { route: selection.route, selection, navigate };
}

export function App() {
  const [locale, setLocale] = useState<Locale>(() => (localStorage.getItem("catena.locale") === "en" ? "en" : "zh"));
  const [theme, setTheme] = useState<Theme>(() => {
    const saved = localStorage.getItem("catena.theme");
    return saved === "light" || saved === "dark" ? saved : "system";
  });
  const [session, setSession] = useState<Session | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const { route, selection, navigate } = useRoute();
  const workspaceState = useWorkspace(route, session?.authenticated ? `${session.mode}:${session.user?.id ?? "local"}` : "");
  const workspace = workspaceState.data;
  const { updateJobs, removeJob } = workspaceState;
  const t = copy[locale];

  const changeLocale = () => {
    const next = locale === "zh" ? "en" : "zh";
    localStorage.setItem("catena.locale", next);
    setLocale(next);
  };

  const selectLocale = (next: Locale) => {
    localStorage.setItem("catena.locale", next);
    setLocale(next);
  };

  const selectTheme = (next: Theme) => {
    localStorage.setItem("catena.theme", next);
    setTheme(next);
  };

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
  }, [theme]);

  useEffect(() => {
    document.documentElement.lang = locale === "zh" ? "zh-CN" : "en";
  }, [locale]);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const nextSession = await api.session();
      setSession(nextSession);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Unknown request error");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const openAnalysisJob = useCallback((job: AnalysisJob) => {
    updateJobs([job]);
    navigate(job.pipeline === "analyze" ? "issues" : "evolution", { agentID: job.source_agent_id, jobID: job.job_id });
  }, [navigate, updateJobs]);

  const analyzeAgent = useCallback((agentID: string) => {
    navigate("traces", { agentID });
  }, [navigate]);

  const selectAnalysisJob = useCallback((jobID: string) => {
    const job = workspace?.analysisJobs.find((item) => item.job_id === jobID);
    navigate(
      job?.pipeline === "analyze" || (!job && selection.route === "issues")
        ? "issues"
        : selection.route === "versions"
          ? "versions"
          : "evolution",
      { agentID: selection.agentID, jobID },
    );
  }, [navigate, selection.agentID, selection.route, workspace]);

  const removeAnalysisJob = useCallback((jobID: string) => {
    removeJob(jobID);
    navigate("evolution", { agentID: selection.agentID });
  }, [navigate, removeJob, selection.agentID]);

  const openAgentTraces = useCallback((agentID: string, traceID?: string, spanID?: string) => {
    navigate("traces", { agentID, traceID, spanID });
  }, [navigate]);

  const navigateFromSidebar = useCallback((next: Route) => {
    navigate(next);
  }, [navigate]);

  if (loading && session === null) {
    return <LoadingPage label={t.loading} />;
  }

  if (error && session === null) {
    return <FailurePage title={t.loadFailed} detail={error} action={t.retry} onRetry={load} />;
  }

  if (!session?.authenticated) {
    return (
      <Landing
        locale={locale}
        onLocale={changeLocale}
        loginURL={session?.login_url ?? "/v1/auth/github"}
        oauthError={new URLSearchParams(window.location.search).get("auth_error") ?? ""}
      />
    );
  }

  const logout = async () => {
    await api.logout();
    window.location.assign("/");
  };

  const switchAccount = async () => {
    await api.logout();
    window.location.assign("/v1/auth/github");
  };

  const canRefresh = ["home", "agents", "apiKeys", "traces", "signals", "datasets", "evolution", "connections", "studio", "reports", "issues", "versions"].includes(route);

  return (
    <div className="app-shell">
      <a className="skip-link" href="#workspace-content">{locale === "zh" ? "跳转至内容" : "Skip to content"}</a>
      <Sidebar
        route={route}
        locale={locale}
        session={session}
        onNavigate={navigateFromSidebar}
        onSettings={() => navigate("settings")}
        onSwitchAccount={switchAccount}
        onLogout={logout}
        onRefresh={canRefresh ? workspaceState.refresh : undefined}
        refreshing={workspaceState.loading}
      />
      <main className={`main-canvas route-${route}`} id="workspace-content" tabIndex={-1}>
        {error ? <InlineError message={error} action={t.retry} onRetry={load} /> : null}
        {workspaceState.error ? <InlineError message={workspaceState.error} action={t.retry} onRetry={workspaceState.refresh} /> : null}
        {workspaceState.ready || route === "settings" ? (
          <RouteView
            route={route}
            locale={locale}
            workspace={workspace}
            session={session}
            onNavigate={navigate}
            selectedAnalysisJobID={selection.jobID}
            selectedAnalysisAgentID={selection.agentID}
            selectedTraceAgentID={selection.agentID}
            selectedTraceID={selection.traceID}
            selectedTraceSpanID={selection.spanID || ""}
            selectedAgentID={selection.agentID}
            refreshVersion={workspaceState.updatedAt}
            onOpenAnalysisJob={openAnalysisJob}
            onSelectAnalysisJob={selectAnalysisJob}
            onDeleteAnalysisJob={removeAnalysisJob}
            onJobsUpdated={updateJobs}
            onAnalyzeAgent={analyzeAgent}
            onOpenAgentTraces={openAgentTraces}
            onConnectAgent={() => navigate("connections")}
            onOpenAgent={(agentID) => navigate("agents", { agentID })}
            onRefresh={workspaceState.refresh}
            theme={theme}
            onLocale={selectLocale}
            onTheme={selectTheme}
            onLogout={logout}
          />
        ) : workspaceState.loading ? (
          <LoadingPanel label={t.loading} />
        ) : null}
      </main>
    </div>
  );
}

function AccountMenu({
  locale,
  session,
  onSettings,
  onSwitchAccount,
  onLogout,
}: {
  locale: Locale;
  session: Session;
  onSettings: () => void;
  onSwitchAccount: () => Promise<void>;
  onLogout: () => Promise<void>;
}) {
  const t = copy[locale];
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [popoverPosition, setPopoverPosition] = useState({ left: 0, bottom: 0 });
  const menuRef = useRef<HTMLDivElement>(null);
  const user = session.user;
  const displayName = user?.display_name || user?.login || (locale === "zh" ? "本地账户" : "Local account");
  const initial = displayName.trim().slice(0, 1).toUpperCase() || "O";

  useLayoutEffect(() => {
    if (!open) return;
    const positionPopover = () => {
      const bounds = menuRef.current?.getBoundingClientRect();
      if (bounds) setPopoverPosition({ left: bounds.right + 10, bottom: window.innerHeight - bounds.bottom });
    };
    positionPopover();
    const closeOnOutside = (event: MouseEvent) => {
      if (!menuRef.current?.contains(event.target as Node)) setOpen(false);
    };
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", closeOnOutside);
    document.addEventListener("keydown", closeOnEscape);
    window.addEventListener("resize", positionPopover);
    window.addEventListener("scroll", positionPopover, true);
    return () => {
      document.removeEventListener("mousedown", closeOnOutside);
      document.removeEventListener("keydown", closeOnEscape);
      window.removeEventListener("resize", positionPopover);
      window.removeEventListener("scroll", positionPopover, true);
    };
  }, [open]);

  const runAccountAction = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : (locale === "zh" ? "账户操作失败" : "Account action failed"));
      setBusy(false);
    }
  };

  return (
    <div className="account-menu" ref={menuRef}>
      <button
        className="account-trigger"
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={`${t.account}: ${displayName}`}
        onClick={() => {
          setError("");
          setOpen((value) => !value);
        }}
      >
        <span className="account-avatar">
          {user?.avatar_url ? <img src={user.avatar_url} alt="" referrerPolicy="no-referrer" /> : initial}
        </span>
        <span className="account-trigger-name">{displayName}</span>
        <Icon name="settings" className="account-chevron" />
      </button>
      {open ? (
        <div
          className="account-popover"
          role="menu"
          style={{ "--account-popover-left": `${popoverPosition.left}px`, "--account-popover-bottom": `${popoverPosition.bottom}px` } as CSSProperties}
        >
          <div className="account-identity">
            <span className="account-avatar large">
              {user?.avatar_url ? <img src={user.avatar_url} alt="" referrerPolicy="no-referrer" /> : initial}
            </span>
            <div>
              <strong>{displayName}</strong>
              {user?.login ? <small>@{user.login}</small> : <small>{session.mode}</small>}
            </div>
          </div>
          <div className="account-actions">
            <button type="button" role="menuitem" onClick={() => { setOpen(false); onSettings(); }}>
              <Icon name="settings" /><span>{t.accountSettings}</span>
            </button>
            {session.mode === "github" ? (
              <button type="button" role="menuitem" disabled={busy} onClick={() => void runAccountAction(onSwitchAccount)}>
                <span>{t.switchAccount}</span>
              </button>
            ) : null}
            {session.mode === "github" ? (
              <button className="danger" type="button" role="menuitem" disabled={busy} onClick={() => void runAccountAction(onLogout)}>
                <span>{t.signOut}</span>
              </button>
            ) : null}
          </div>
          {error ? <p className="account-error" role="alert">{error}</p> : null}
        </div>
      ) : null}
    </div>
  );
}

function Landing({ locale, onLocale, loginURL, oauthError }: { locale: Locale; onLocale: () => void; loginURL: string; oauthError: string }) {
  const t = copy[locale];
  const oauthErrorMessage = oauthError === "upstream"
    ? t.oauthUpstreamUnavailable
    : oauthError === "cancelled"
      ? t.oauthCancelled
      : oauthError
        ? t.oauthFlowExpired
        : "";
  return (
    <main className="landing">
      <header className="landing-nav">
        <Brand />
        <button className="ghost-button" type="button" onClick={onLocale}>
          {locale === "zh" ? "EN" : "中文"}
        </button>
      </header>
      <section className="landing-hero">
        <div className="landing-copy">
          <span className="eyebrow">{t.landingEyebrow}</span>
          <h1>{t.landingTitle}</h1>
          <p>{t.landingBody}</p>
          {oauthErrorMessage ? <p className="inline-alert error" role="alert">{oauthErrorMessage}</p> : null}
          <div className="landing-cta">
            <a className="primary-button" href={loginURL}>{t.signIn}</a>
            <a className="secondary-button" href="https://github.com/fightheyyy/OpenFlywheel" target="_blank" rel="noreferrer">GitHub</a>
          </div>
        </div>
        <div className="landing-mark" aria-hidden="true">
          <div className="landing-mark-frame">
            <CatenaMark className="landing-catena-mark" />
          </div>
        </div>
      </section>
      <footer className="landing-footer">
        <span>{t.landingNote}</span>
        <span className="mono">OpenFlywheel · Catena</span>
      </footer>
    </main>
  );
}

function Brand({ onNavigate }: { onNavigate?: () => void }) {
  return (
    <a
      className="brand"
      href="/"
      aria-label="OpenFlywheel home"
      onClick={(event) => {
        if (!onNavigate) return;
        event.preventDefault();
        onNavigate();
      }}
    >
      <CatenaMark className="brand-mark" />
      <span>OpenFlywheel</span>
    </a>
  );
}

function Sidebar({
  route,
  locale,
  session,
  onNavigate,
  onSettings,
  onSwitchAccount,
  onLogout,
  onRefresh,
  refreshing,
}: {
  route: Route;
  locale: Locale;
  session: Session;
  onNavigate: (route: Route, evidence?: EvidenceSelection) => void;
  onSettings: () => void;
  onSwitchAccount: () => Promise<void>;
  onLogout: () => Promise<void>;
  onRefresh?: () => Promise<void>;
  refreshing: boolean;
}) {
  const t = copy[locale];
  const icons: Record<Route, IconName> = {
    connections: "plug",
    studio: "agents",
    reports: "outputs",
    home: "home",
    assistant: "assistant",
    traces: "activity",
    signals: "alert",
    issues: "outputs",
    datasets: "layers",
    evolution: "outputs",
    versions: "outputs",
    agents: "agents",
    apiKeys: "plug",
    settings: "settings",
  };
  const activeMod = navigationModule(route);
  return (
    <aside className="sidebar">
      <div className="sidebar-brand">
        <Brand onNavigate={() => onNavigate("traces")} />
        {onRefresh ? (
          <button
            className={`icon-button ${refreshing ? "spinning" : ""}`}
            type="button"
            aria-label={locale === "zh" ? "刷新" : "Refresh"}
            title={locale === "zh" ? "刷新" : "Refresh"}
            disabled={refreshing}
            onClick={() => void onRefresh()}
          >
            <Icon name="refresh" />
          </button>
        ) : null}
      </div>
      <nav className="sidebar-nav" aria-label={locale === "zh" ? "工作空间" : "Workspace"}>
        {primaryNavigationRoutes.map((item) => (
          <button
            className={activeMod === item && route !== "settings" ? "nav-item active" : "nav-item"}
            key={item}
            type="button"
            aria-current={activeMod === item && route !== "settings" ? "page" : undefined}
            onClick={() => onNavigate(item)}
          >
            <Icon name={icons[item]} />
            <span>{t.nav[item]}</span>
          </button>
        ))}
      </nav>
      <div className="sidebar-footer">
        <AccountMenu
          locale={locale}
          session={session}
          onSettings={onSettings}
          onSwitchAccount={onSwitchAccount}
          onLogout={onLogout}
        />
      </div>
    </aside>
  );
}

function RouteView({
  onNavigate,
  route,
  locale,
  workspace,
  session,
  selectedAnalysisJobID,
  selectedAnalysisAgentID,
  selectedTraceAgentID,
  selectedTraceID,
  selectedTraceSpanID,
  selectedAgentID,
  refreshVersion,
  onOpenAnalysisJob,
  onSelectAnalysisJob,
  onDeleteAnalysisJob,
  onJobsUpdated,
  onAnalyzeAgent,
  onOpenAgentTraces,
  onConnectAgent,
  onOpenAgent,
  onRefresh,
  theme,
  onLocale,
  onTheme,
  onLogout,
}: {
  route: Route;
  locale: Locale;
  workspace: WorkspaceData;
  session: Session;
  onNavigate: (route: Route, evidence?: EvidenceSelection) => void;
  selectedAnalysisJobID: string;
  selectedAnalysisAgentID: string;
  selectedTraceAgentID: string;
  selectedTraceID: string;
  selectedTraceSpanID: string;
  selectedAgentID: string;
  refreshVersion: string;
  onOpenAnalysisJob: (job: AnalysisJob) => void;
  onSelectAnalysisJob: (jobID: string) => void;
  onDeleteAnalysisJob: (jobID: string) => void;
  onJobsUpdated: (jobs: AnalysisJob[]) => void;
  onAnalyzeAgent: (agentID: string) => void;
  onOpenAgentTraces: (agentID: string, traceID?: string, spanID?: string) => void;
  onConnectAgent: () => void;
  onOpenAgent: (agentID: string) => void;
  onRefresh: () => Promise<void>;
  theme: Theme;
  onLocale: (locale: Locale) => void;
  onTheme: (theme: Theme) => void;
  onLogout: () => void;
}) {
  let content: React.ReactNode;
  if (route === "studio") {
    content = <AgentStudio locale={locale} workspace={workspace} initialAgentID={selectedAgentID} onOpenJob={onOpenAnalysisJob} />;
  } else if (route === "connections" || route === "apiKeys") {
    content = <ApiManagementPage locale={locale} workspace={workspace} onRefresh={onRefresh} onOpenAgent={onOpenAgent} />;
  } else if (route === "home" && !selectedAnalysisJobID) {
    content = (
      <WorkbenchWorkspace
        key={session.user?.id ?? "local"}
        locale={locale}
        workspace={workspace}
        ownerID={session.user?.id ?? "local"}
        initialAgentID={selectedAgentID}
        onOpenTrace={onOpenAgentTraces}
        onOpenJob={onOpenAnalysisJob}
        onConnectAgent={onConnectAgent}
        onRefresh={onRefresh}
      />
    );
  } else if (route === "agents") {
    content = (
      <AgentWorkspace
        locale={locale}
        workspace={workspace}
        initialAgentID={selectedAgentID}
        onSelectAgent={onOpenAgent}
        onAnalyze={onAnalyzeAgent}
        onOpenTraces={onOpenAgentTraces}
        onConnect={onConnectAgent}
      />
    );
  } else if (route === "traces" || route === "signals") {
    content = (
      <TraceExplorer
        locale={locale}
        workspace={workspace}
        initialAgentID={selectedTraceAgentID}
        initialTraceID={selectedTraceID}
        initialSpanID={selectedTraceSpanID}
        initialView={route === "signals" ? "signals" : "traces"}
        onSelectTrace={onOpenAgentTraces}
        onAnalysisStarted={onOpenAnalysisJob}
        onSwitchView={(nextView, targetAgentID) => onNavigate(nextView, { agentID: targetAgentID })}
        onOpenJobByID={onSelectAnalysisJob}
        refreshVersion={refreshVersion}
      />
    );
  } else if (route === "datasets") {
    content = <Datasets jobs={workspace.analysisJobs} locale={locale} onOpen={onOpenAnalysisJob} />;
  } else if (route === "evolution" || route === "home" || route === "issues" || route === "versions" || route === "reports") {
    content = (
      <AnalysisWorkspace
        locale={locale}
        jobs={workspace.analysisJobs}
        agents={workspace.agents}
        initialJobID={selectedAnalysisJobID}
        section={route === "versions" ? "versions" : route === "evolution" ? "experiments" : "issues"}
        onAnalyze={() => onAnalyzeAgent(selectedAnalysisAgentID)}
        onOpenTrace={(traceID, agentID) => onOpenAgentTraces(agentID ?? "", traceID)}
        onJobSelected={onSelectAnalysisJob}
        onJobDeleted={onDeleteAnalysisJob}
        onJobsUpdated={onJobsUpdated}
        refreshVersion={refreshVersion}
      />
    );
  } else if (route === "settings") {
    content = <Settings locale={locale} session={session} theme={theme} onLocale={onLocale} onTheme={onTheme} onLogout={onLogout} />;
  } else {
    content = null;
  }

  const mod = navigationModule(route);
  const zh = locale === "zh";

  return (
    <Suspense fallback={<LoadingPanel label={copy[locale].loading} />}>
      {mod === "reports" ? (
        <div className="module-subnav">
          <div className="module-subnav-head">
            <h1>{zh ? "评测 CI" : "Eval CI"}</h1>
            <nav className="module-tabs" aria-label={zh ? "评测 CI" : "Eval CI"}>
              {([
                ["reports", zh ? "分析发现" : "Findings", "1"],
                ["datasets", zh ? "冻结数据集" : "Frozen Datasets", "2"],
                ["evolution", zh ? "对比评测" : "Evaluations", "3"],
                ["versions", zh ? "版本与交付" : "Releases", "4"],
              ] as const).map(([key, label, step]) => {
                const active = route === key || (key === "reports" && route === "issues");
                return (
                  <button
                    key={key}
                    type="button"
                    className={active ? "module-tab active" : "module-tab"}
                    aria-current={active ? "page" : undefined}
                    onClick={() => onNavigate(key)}
                  >
                    <i className="tab-step" aria-hidden="true">{step}</i>
                    <span>{label}</span>
                  </button>
                );
              })}
            </nav>
          </div>
        </div>
      ) : null}
      {mod === "connections" && route !== "settings" ? (
        <div className="module-subnav">
          <div className="module-subnav-head">
            <h1>{zh ? "接入与策略" : "Connections"}</h1>
            <nav className="module-tabs" aria-label={zh ? "接入与策略" : "Connections"}>
              <button
                type="button"
                className={route === "connections" || route === "apiKeys" ? "module-tab active" : "module-tab"}
                aria-current={route === "connections" || route === "apiKeys" ? "page" : undefined}
                onClick={() => onNavigate("connections")}
              >
                {zh ? "目标 Agent 与模型" : "Targets & Model"}
              </button>
              <button
                type="button"
                className={route === "studio" || route === "assistant" ? "module-tab active" : "module-tab"}
                aria-current={route === "studio" || route === "assistant" ? "page" : undefined}
                onClick={() => onNavigate("studio")}
              >
                {zh ? "诊断策略与 Skills" : "Policies & Skills"}
              </button>
            </nav>
          </div>
        </div>
      ) : null}
      {content}
    </Suspense>
  );
}

function Settings({
  locale,
  session,
  theme,
  onLocale,
  onTheme,
  onLogout,
}: {
  locale: Locale;
  session: Session;
  theme: Theme;
  onLocale: (locale: Locale) => void;
  onTheme: (theme: Theme) => void;
  onLogout: () => void;
}) {
  const t = copy[locale];
  return (
    <section className="page settings-page">
      <header className="page-header">
        <h1>{t.settingsTitle}</h1>
      </header>
      <div className="settings-card-list">
        <section className="settings-card">
          <div className="settings-card-copy">
            <h2>{t.language}</h2>
          </div>
          <div className="segmented-control" role="group" aria-label={t.language}>
            <button className={locale === "zh" ? "active" : ""} type="button" onClick={() => onLocale("zh")}>中文</button>
            <button className={locale === "en" ? "active" : ""} type="button" onClick={() => onLocale("en")}>English</button>
          </div>
        </section>
        <section className="settings-card">
          <div className="settings-card-copy">
            <h2>{t.theme}</h2>
          </div>
          <div className="segmented-control" role="group" aria-label={t.theme}>
            <button className={theme === "system" ? "active" : ""} type="button" onClick={() => onTheme("system")}>{t.themeSystem}</button>
            <button className={theme === "light" ? "active" : ""} type="button" onClick={() => onTheme("light")}>{t.themeLight}</button>
            <button className={theme === "dark" ? "active" : ""} type="button" onClick={() => onTheme("dark")}>{t.themeDark}</button>
          </div>
        </section>
        <section className="settings-card">
          <div className="settings-card-copy">
            <h2>{t.account}</h2>
            <p className="muted-text">{session.user?.display_name || (locale === "zh" ? "本地账户" : "Local account")}</p>
          </div>
          {session.mode === "github" ? (
            <button className="danger-button" type="button" onClick={onLogout}>{t.signOut}</button>
          ) : (
            <span className="badge mono">local</span>
          )}
        </section>
      </div>
    </section>
  );
}

function InlineError({ message, action, onRetry }: { message: string; action: string; onRetry: () => void }) {
  return (
    <div className="inline-error" role="alert">
      <span>{message}</span>
      <button type="button" className="ghost-button compact" onClick={onRetry}>{action}</button>
    </div>
  );
}

function LoadingPage({ label }: { label: string }) {
  return (
    <main className="loading-page">
      <Brand />
      <div className="loading-lines" aria-label={label}><i /><i /><i /></div>
      <p className="muted-text">{label}</p>
    </main>
  );
}

function LoadingPanel({ label }: { label: string }) {
  return (
    <section className="page loading-panel">
      <div className="loading-lines" aria-label={label}><i /><i /><i /></div>
    </section>
  );
}

function FailurePage({ title, detail, action, onRetry }: { title: string; detail: string; action: string; onRetry: () => void }) {
  return (
    <main className="failure-page">
      <Brand />
      <h1>{title}</h1>
      <p className="muted-text">{detail}</p>
      <button className="primary-button" type="button" onClick={onRetry}>{action}</button>
    </main>
  );
}
