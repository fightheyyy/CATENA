package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
)

var evolvePollInterval = 2 * time.Second

type persistedConfig struct {
	URL       string `json:"url,omitempty"`
	APIToken  string `json:"api_token,omitempty"`
	AgentKey  string `json:"agent_key,omitempty"`
	AgentName string `json:"agent_name,omitempty"`
}

type cliConfig struct {
	baseURL string
	token   string
	client  *http.Client
}

type signalItem struct {
	ID                   string   `json:"id"`
	DetectorID           string   `json:"detector_id"`
	Severity             string   `json:"severity"`
	Title                string   `json:"title"`
	Signature            string   `json:"signature"`
	AgentID              string   `json:"agent_id"`
	AgentName            string   `json:"agent_name"`
	ToolName             string   `json:"tool_name"`
	ExitCode             string   `json:"exit_code"`
	OccurrenceCount      int      `json:"occurrence_count"`
	AffectedTraces       int      `json:"affected_traces"`
	LatestTraceID        string   `json:"latest_trace_id"`
	SampleSpanID         string   `json:"sample_span_id"`
	SampleInput          string   `json:"sample_input"`
	SampleError          string   `json:"sample_error"`
	TraceIDs             []string `json:"trace_ids"`
	Stage                string   `json:"stage"`
	Regressed            bool     `json:"regressed"`
	RecommendedObjective string   `json:"recommended_objective"`
}

type signalsPayload struct {
	Available bool         `json:"available"`
	Signals   []signalItem `json:"signals"`
}

type tracePayload struct {
	Summary struct {
		TraceID     string `json:"trace_id"`
		AgentID     string `json:"agent_id"`
		ServiceName string `json:"service_name"`
		DurationMS  int64  `json:"duration_ms"`
		SpanCount   uint64 `json:"span_count"`
		ErrorCount  uint64 `json:"error_count"`
	} `json:"summary"`
	Spans []struct {
		SpanID        string `json:"span_id"`
		Name          string `json:"name"`
		StatusCode    int32  `json:"status_code"`
		StatusMessage string `json:"status_message"`
		Input         string `json:"input"`
		Output        string `json:"output"`
	} `json:"spans"`
}

type caseDraft struct {
	CaseID          string `json:"case_id"`
	Harness         string `json:"harness"`
	Role            string `json:"role"`
	SourceSignalID  string `json:"source_signal_id"`
	Title           string `json:"title"`
	InstructionMD   string `json:"instruction_md"`
	Dockerfile      string `json:"dockerfile"`
	TaskTOML        string `json:"task_toml"`
	TestSH          string `json:"test_sh"`
	VerifierSummary string `json:"verifier_summary"`
}

type draftCaseResponse struct {
	SignalID   string    `json:"signal_id"`
	Harness    string    `json:"harness"`
	Train      caseDraft `json:"train"`
	Validation caseDraft `json:"validation"`
}

type confirmCasesResponse struct {
	Cases []struct {
		ID             string `json:"id"`
		SHA256         string `json:"sha256"`
		Harness        string `json:"harness"`
		Role           string `json:"role"`
		SourceSignalID string `json:"source_signal_id"`
	} `json:"cases"`
	RegressionCaseIDs []string `json:"regression_case_ids"`
}

type evolveResponse struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	SignalID string `json:"signal_id"`
}

type flywheelStatus struct {
	ID               string          `json:"id"`
	State            string          `json:"state"`
	AnalysisJobID    string          `json:"analysis_job_id"`
	ImprovementJobID string          `json:"improvement_job_id"`
	Error            string          `json:"error,omitempty"`
	FollowupTraces   json.RawMessage `json:"followup_traces,omitempty"`
}

type artifactRecord struct {
	ID               string          `json:"id"`
	JobID            string          `json:"job_id"`
	Type             string          `json:"type"`
	SchemaVersion    string          `json:"schema_version"`
	Payload          json.RawMessage `json:"payload"`
	Provenance       json.RawMessage `json:"provenance"`
	ValidationStatus string          `json:"validation_status"`
}

type analysisJobRecord struct {
	ID        string           `json:"job_id"`
	State     string           `json:"state"`
	Pipeline  string           `json:"pipeline"`
	Artifacts []artifactRecord `json:"artifacts"`
}

type evalTrial struct {
	ID           string             `json:"id"`
	CaseID       string             `json:"case_id"`
	CandidateID  string             `json:"candidate_id"`
	Phase        string             `json:"phase"`
	Valid        bool               `json:"valid"`
	Rewards      map[string]float64 `json:"rewards"`
	Metrics      map[string]float64 `json:"metrics,omitempty"`
	TotalTokens  float64            `json:"total_tokens,omitempty"`
	InputTokens  *float64           `json:"input_tokens"`
	OutputTokens *float64           `json:"output_tokens"`
}

type regressionSummary struct {
	TotalCases           int  `json:"total_cases"`
	HeldOutCases         int  `json:"held_out_cases"`
	PassedCases          int  `json:"passed_cases"`
	RegressedCases       int  `json:"regressed_cases"`
	ZeroRegressions      bool `json:"zero_regressions"`
	CandidatePassesTrain bool `json:"candidate_passes_train"`
}

type artifactProvenance struct {
	BaselineID        string             `json:"baseline_id"`
	Harness           string             `json:"harness"`
	TokenDelta        *float64           `json:"token_delta,omitempty"`
	RegressionSummary *regressionSummary `json:"regression_summary,omitempty"`
	Compare           []struct {
		CaseID    string    `json:"case_id"`
		Baseline  evalTrial `json:"baseline"`
		Candidate evalTrial `json:"candidate"`
	} `json:"compare"`
}

type deliveryResponse struct {
	Delivery struct {
		JobID         string `json:"job_id"`
		ArtifactID    string `json:"artifact_id"`
		Version       string `json:"version"`
		VersionID     string `json:"version_id"`
		ContentSHA256 string `json:"content_sha256"`
		Harness       string `json:"harness"`
	} `json:"delivery"`
	Artifact struct {
		ID            string            `json:"id"`
		ContentSHA256 string            `json:"content_sha256"`
		Harness       string            `json:"harness"`
		Files         map[string]string `json:"files"`
	} `json:"artifact"`
}

type activeVersionRecord struct {
	VersionID     string            `json:"version_id"`
	ContentSHA256 string            `json:"content_sha256"`
	JobID         string            `json:"job_id"`
	ArtifactID    string            `json:"artifact_id"`
	Harness       string            `json:"harness"`
	AppliedAt     string            `json:"applied_at"`
	AppliedFiles  []string          `json:"applied_files,omitempty"`
	BaselineFiles map[string]string `json:"baseline_files"`
}

func main() {
	if err := runWithIO(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "openflywheel-cli: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	return runWithIO(args, strings.NewReader(""), stdout, stderr)
}

func runWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printUsage(stderr)
		return fmt.Errorf("missing subcommand")
	}
	cmd := args[0]
	rest := args[1:]
	switch cmd {
	case "signals":
		return runSignals(rest, stdout)
	case "pull":
		return runPull(rest, stdout)
	case "init":
		return runInit(rest, stdout)
	case "draft-case":
		return runDraftCase(rest, stdout)
	case "evolve":
		return runEvolve(rest, stdin, stdout, stderr)
	case "status":
		return runStatus(rest, stdout)
	case "apply":
		return runApply(rest, stdout, stderr)
	case "rollback":
		return runRollback(rest, stdout)
	case "-h", "--help", "help":
		printUsage(stdout)
		return nil
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown subcommand %q", cmd)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "OpenFlywheel CLI — Agent-native triage, evolution & delivery")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  openflywheel-cli init --url URL --token AGENT_KEY [--pat PAT] [--agent NAME] [--shell sh|powershell] [--install --target codex|claude|all --home DIR --dry-run]")
	fmt.Fprintln(w, "  openflywheel-cli signals [--url URL] [--token PAT] [--agent AGENT_ID] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli pull <sig-...|trace_id> [--url URL] [--token PAT] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli draft-case <sig-id> [--harness codex|claude-code|dsh] [--url URL] [--token PAT] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli evolve <sig-id> [--dir .] [--harness H] [--strategy gepa-pareto] [--rounds 3] [--yes] [--wait] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli status <flywheel-id> [--url URL] [--token PAT] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli apply <job-id> [--dir .] [--adopt] [--reason R] [--pr] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli rollback [<job-id>] [--dir .] [--json]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Configuration precedence: flags > environment > ~/.openflywheel/config.json")
	fmt.Fprintln(w, "Environment:")
	fmt.Fprintln(w, "  OPENFLYWHEEL_URL        OpenFlywheel server URL")
	fmt.Fprintln(w, "  OPENFLYWHEEL_API_TOKEN  Personal API Token (barena_pat_*) for control-plane commands")
	fmt.Fprintln(w, "  OPENFLYWHEEL_API_KEY    Agent connection key (catena_agent_*) for OTLP init")
}

// --- Config persistence ---

func defaultHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func configFilePath(home string) string {
	if strings.TrimSpace(home) == "" {
		home = defaultHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".openflywheel", "config.json")
}

func loadPersistedConfig(home string) persistedConfig {
	p := configFilePath(home)
	if p == "" {
		return persistedConfig{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return persistedConfig{}
	}
	var cfg persistedConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return persistedConfig{}
	}
	return cfg
}

func savePersistedConfig(home string, cfg persistedConfig) (string, error) {
	p := configFilePath(home)
	if p == "" {
		return "", errors.New("could not resolve home directory for config.json")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	return p, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func firstNonEmptyEnv(keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

func defaultURL() string {
	cfg := loadPersistedConfig("")
	return firstNonEmpty(os.Getenv("OPENFLYWHEEL_URL"), cfg.URL, "http://127.0.0.1:8080")
}

func defaultAPIToken() string {
	cfg := loadPersistedConfig("")
	return firstNonEmpty(
		firstNonEmptyEnv("OPENFLYWHEEL_API_TOKEN", "OPENFLYWHEEL_PAT", "OPENFLYWHEEL_API_KEY"),
		cfg.APIToken,
		cfg.AgentKey,
	)
}

func defaultAgentKey() string {
	cfg := loadPersistedConfig("")
	return firstNonEmpty(
		os.Getenv("OPENFLYWHEEL_API_KEY"),
		cfg.AgentKey,
		"<OPENFLYWHEEL_API_KEY>",
	)
}

// --- Arg & HTTP helpers ---

func splitArgs(args []string, valueFlags map[string]bool) (positionals []string, flagArgs []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flagArgs = append(flagArgs, arg)
			name := strings.TrimLeft(arg, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				continue
			}
			if valueFlags[name] && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	return positionals, flagArgs
}

type httpStatusError struct {
	method string
	status int
	path   string
	body   string
}

func (e *httpStatusError) Error() string {
	m := e.method
	if m == "" {
		m = http.MethodGet
	}
	return fmt.Sprintf("%s %s failed (%d): %s", m, e.path, e.status, e.body)
}

func newConfig(baseURL, token string) cliConfig {
	return cliConfig{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		client:  &http.Client{Timeout: 60 * time.Second},
	}
}

func (c cliConfig) doJSON(method, path string, reqBody any, extraHeaders map[string]string, dst any) ([]byte, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &httpStatusError{
			method: method,
			status: resp.StatusCode,
			path:   path,
			body:   strings.TrimSpace(string(body)),
		}
	}
	if dst != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, dst); err != nil {
			return nil, err
		}
	}
	return body, nil
}

func (c cliConfig) getJSON(path string, dst any) ([]byte, error) {
	return c.doJSON(http.MethodGet, path, nil, nil, dst)
}

func (c cliConfig) postJSON(path string, reqBody any, extraHeaders map[string]string, dst any) ([]byte, error) {
	return c.doJSON(http.MethodPost, path, reqBody, extraHeaders, dst)
}

// --- signals & pull ---

func runSignals(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("signals", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAPIToken(), "Personal API Bearer token (barena_pat_*)")
	agentID := fs.String("agent", "", "Filter by agent_id")
	asJSON := fs.Bool("json", false, "Emit raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg := newConfig(*baseURL, *token)
	path := "/v1/signals"
	if strings.TrimSpace(*agentID) != "" {
		path += "?agent_id=" + url.QueryEscape(strings.TrimSpace(*agentID))
	}
	var payload signalsPayload
	raw, err := cfg.getJSON(path, &payload)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = stdout.Write(append(raw, '\n'))
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSEV\tSTAGE\tTRACES\tTITLE\tSIGNATURE")
	for _, s := range payload.Signals {
		stage := s.Stage
		if s.Regressed {
			stage = "REGRESSED"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\n", s.ID, strings.ToUpper(s.Severity), stage, s.AffectedTraces, s.Title, s.Signature)
	}
	return tw.Flush()
}

func runPull(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAPIToken(), "Personal API Bearer token (barena_pat_*)")
	asJSON := fs.Bool("json", false, "Emit structured JSON")
	positionals, flagArgs := splitArgs(args, map[string]bool{"url": true, "token": true})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	var targetID string
	if len(positionals) > 0 {
		targetID = strings.TrimSpace(positionals[0])
	}
	if targetID == "" {
		return fmt.Errorf("usage: openflywheel-cli pull <sig-...|trace_id>")
	}
	cfg := newConfig(*baseURL, *token)

	if strings.HasPrefix(targetID, "sig-") {
		var found *signalItem
		var direct signalItem
		_, err := cfg.getJSON("/v1/signals/"+url.PathEscape(targetID), &direct)
		if err == nil && direct.ID != "" {
			found = &direct
		} else if statusErr, ok := err.(*httpStatusError); ok && statusErr.status == http.StatusNotFound {
			var sp signalsPayload
			if _, listErr := cfg.getJSON("/v1/signals", &sp); listErr != nil {
				return listErr
			}
			for i := range sp.Signals {
				if sp.Signals[i].ID == targetID {
					found = &sp.Signals[i]
					break
				}
			}
		} else if err != nil {
			return err
		}
		if found == nil {
			return fmt.Errorf("signal %q not found", targetID)
		}
		var trace tracePayload
		if found.LatestTraceID != "" {
			_, _ = cfg.getJSON("/v1/traces/"+url.PathEscape(found.LatestTraceID), &trace)
		}
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(map[string]any{"signal": found, "latest_trace": trace})
		}
		fmt.Fprintf(stdout, "# OpenFlywheel Failure Signal: %s\n\n", found.ID)
		fmt.Fprintf(stdout, "- **Title**: %s\n", found.Title)
		fmt.Fprintf(stdout, "- **Severity / Detector**: `%s` (`%s`)\n", strings.ToUpper(found.Severity), found.DetectorID)
		fmt.Fprintf(stdout, "- **Target Agent**: %s (`%s`)\n", found.AgentName, found.AgentID)
		if found.ToolName != "" {
			fmt.Fprintf(stdout, "- **Tool / Exit Code**: `%s` (exit_code=`%s`)\n", found.ToolName, found.ExitCode)
		}
		fmt.Fprintf(stdout, "- **Impact**: %d Trace(s), %d occurrences (stage: `%s`, regressed=%v)\n", found.AffectedTraces, found.OccurrenceCount, found.Stage, found.Regressed)
		fmt.Fprintf(stdout, "- **Signature**: `%s`\n", found.Signature)
		fmt.Fprintf(stdout, "- **Latest Trace / Span**: `%s` / `%s`\n\n", found.LatestTraceID, found.SampleSpanID)
		if found.SampleInput != "" {
			fmt.Fprintf(stdout, "## Trigger Input\n```\n%s\n```\n\n", found.SampleInput)
		}
		if found.SampleError != "" {
			fmt.Fprintf(stdout, "## Hard Failure Output\n```\n%s\n```\n\n", found.SampleError)
		}
		if len(trace.Spans) > 0 {
			fmt.Fprintf(stdout, "## Failing Spans in Trace %s\n", found.LatestTraceID)
			for _, spSpan := range trace.Spans {
				if spSpan.StatusCode == 2 {
					fmt.Fprintf(stdout, "- `%s` (%s): %s\n", spSpan.SpanID, spSpan.Name, strings.TrimSpace(spSpan.Output+spSpan.StatusMessage))
				}
			}
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "## Task for Coding Agent\n%s\n", found.RecommendedObjective)
		return nil
	}

	var trace tracePayload
	raw, err := cfg.getJSON("/v1/traces/"+url.PathEscape(targetID), &trace)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = stdout.Write(append(raw, '\n'))
		return err
	}
	fmt.Fprintf(stdout, "# OpenFlywheel Trace %s\n\n", trace.Summary.TraceID)
	fmt.Fprintf(stdout, "- **Service**: %s (`%s`)\n", trace.Summary.ServiceName, trace.Summary.AgentID)
	fmt.Fprintf(stdout, "- **Spans / Errors / Duration**: %d spans, %d errors, %d ms\n\n", trace.Summary.SpanCount, trace.Summary.ErrorCount, trace.Summary.DurationMS)
	for _, sp := range trace.Spans {
		fmt.Fprintf(stdout, "- [%d] `%s` (%s)\n", sp.StatusCode, sp.Name, sp.SpanID)
	}
	return nil
}

// --- init ---

func runInit(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAgentKey(), "Agent API token")
	pat := fs.String("pat", firstNonEmptyEnv("OPENFLYWHEEL_API_TOKEN", "OPENFLYWHEEL_PAT"), "Personal API Token (barena_pat_*)")
	agentName := fs.String("agent", "my-agent", "Target Agent display name")
	shell := fs.String("shell", "sh", "Target shell (sh|powershell)")
	install := fs.Bool("install", false, "Install config and local hooks for Claude Code / Codex")
	target := fs.String("target", "all", "Install target (codex|claude|all)")
	homeDir := fs.String("home", defaultHomeDir(), "Home directory for --install")
	dryRun := fs.Bool("dry-run", false, "Preview --install changes without writing files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	u := strings.TrimRight(strings.TrimSpace(*baseURL), "/")

	if !*install {
		if *shell == "powershell" {
			fmt.Fprintf(stdout, "$env:OPENFLYWHEEL_URL = %s\n", quotePS(u))
			fmt.Fprintf(stdout, "$env:OPENFLYWHEEL_API_KEY = %s\n", quotePS(*token))
			fmt.Fprintf(stdout, "$env:OTEL_EXPORTER_OTLP_ENDPOINT = %s\n", quotePS(u+"/v1/otlp/v1/traces"))
			fmt.Fprintf(stdout, "$env:OTEL_EXPORTER_OTLP_HEADERS = ('Authorization=Bearer ' + $env:OPENFLYWHEEL_API_KEY)\n")
			fmt.Fprintf(stdout, "$env:OTEL_SERVICE_NAME = %s\n", quotePS(*agentName))
			return nil
		}
		fmt.Fprintf(stdout, "export OPENFLYWHEEL_URL=%s\n", quoteSH(u))
		fmt.Fprintf(stdout, "export OPENFLYWHEEL_API_KEY=%s\n", quoteSH(*token))
		fmt.Fprintf(stdout, "export OTEL_EXPORTER_OTLP_ENDPOINT=%s\n", quoteSH(u+"/v1/otlp/v1/traces"))
		fmt.Fprintf(stdout, "export OTEL_EXPORTER_OTLP_HEADERS=%s\n", quoteSH("Authorization=Bearer "+*token))
		fmt.Fprintf(stdout, "export OTEL_SERVICE_NAME=%s\n", quoteSH(*agentName))
		return nil
	}

	tgt := strings.ToLower(strings.TrimSpace(*target))
	if tgt != "codex" && tgt != "claude" && tgt != "all" {
		return fmt.Errorf("invalid --target %q (must be codex, claude, or all)", *target)
	}
	home := strings.TrimSpace(*homeDir)
	if home == "" {
		return errors.New("could not determine home directory; pass --home DIR")
	}

	existing := loadPersistedConfig(home)
	cfg := existing
	cfg.URL = u
	if t := strings.TrimSpace(*token); t != "" && t != "<OPENFLYWHEEL_API_KEY>" {
		cfg.AgentKey = t
	}
	if p := strings.TrimSpace(*pat); p != "" {
		cfg.APIToken = p
	}
	if a := strings.TrimSpace(*agentName); a != "" {
		cfg.AgentName = a
	}

	cfgPath := configFilePath(home)
	claudePath := filepath.Join(home, ".claude", "settings.json")
	codexPath := filepath.Join(home, ".codex", "plugins", "tracing", "credentials.json")

	if !*dryRun {
		if _, err := savePersistedConfig(home, cfg); err != nil {
			return fmt.Errorf("write config: %w", err)
		}
		if tgt == "claude" || tgt == "all" {
			if err := mergeClaudeHooks(claudePath, u, cfg.AgentKey); err != nil {
				return fmt.Errorf("install claude hooks: %w", err)
			}
		}
		if tgt == "codex" || tgt == "all" {
			if err := installCodexPlugin(home, stdout); err != nil {
				return fmt.Errorf("install codex plugin: %w", err)
			}
			if err := writeCodexCredentials(codexPath, u, cfg.AgentKey); err != nil {
				return fmt.Errorf("install codex credentials: %w", err)
			}
		}
	}

	prefix := "Installed"
	if *dryRun {
		prefix = "[dry-run] Would install"
	}
	fmt.Fprintf(stdout, "OpenFlywheel %s (%s):\n", prefix, tgt)
	fmt.Fprintf(stdout, "  - Config: %s (url=%s)\n", cfgPath, u)
	if tgt == "claude" || tgt == "all" {
		fmt.Fprintf(stdout, "  - Claude Code hooks (Stop, SessionEnd): %s\n", claudePath)
	}
	if tgt == "codex" || tgt == "all" {
		fmt.Fprintf(stdout, "  - Codex tracing credentials: %s\n", codexPath)
	}
	fmt.Fprintln(stdout, "")
	fmt.Fprintln(stdout, "Next step: run `openflywheel-cli signals` to inspect detected failures.")
	return nil
}

func mergeClaudeHooks(settingsPath, baseURL, apiKey string) error {
	settings := map[string]any{}
	if raw, err := os.ReadFile(settingsPath); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &settings); err != nil {
			return fmt.Errorf("parse existing %s: %w", settingsPath, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}

	hooksMap, ok := settings["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	tapDir := filepath.Join(cwd, "tap")
	if _, err := os.Stat(filepath.Join(tapDir, "catena_tap", "cli.py")); err != nil {
		return errors.New("run init --install from the OpenFlywheel source checkout (tap is required)")
	}
	cmdParts := []string{"PYTHONPATH=" + quoteSH(tapDir) + ":\"${PYTHONPATH:-}\"", "OPENFLYWHEEL_URL=" + quoteSH(baseURL)}
	if apiKey != "" {
		cmdParts = append(cmdParts, "OPENFLYWHEEL_API_KEY="+quoteSH(apiKey))
	}
	cmdParts = append(cmdParts, "python3 -m catena_tap.cli trace hook claude")
	hookCmd := strings.Join(cmdParts, " ")

	upsertHookEvent(hooksMap, "Stop", hookCmd, "Uploading Claude Code trace to OpenFlywheel")
	upsertHookEvent(hooksMap, "SessionEnd", hookCmd, "Finalizing Claude Code trace in OpenFlywheel")
	settings["hooks"] = hooksMap

	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(settingsPath, data, 0o600)
}

func upsertHookEvent(hooksMap map[string]any, eventName, command, statusMessage string) {
	entry := map[string]any{
		"hooks": []any{
			map[string]any{
				"type":          "command",
				"command":       command,
				"timeout":       30,
				"statusMessage": statusMessage,
			},
		},
	}

	existing, _ := hooksMap[eventName].([]any)
	updated := false
	for i, item := range existing {
		if isOpenFlywheelHookEntry(item) {
			existing[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		existing = append(existing, entry)
	}
	hooksMap[eventName] = existing
}

func isOpenFlywheelHookEntry(item any) bool {
	m, ok := item.(map[string]any)
	if !ok {
		return false
	}
	inner, ok := m["hooks"].([]any)
	if !ok {
		return false
	}
	for _, h := range inner {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		if cmd, ok := hm["command"].(string); ok && strings.Contains(cmd, "catena_tap.cli trace hook claude") {
			return true
		}
	}
	return false
}

// The source checkout already contains the built plugin; keep one authoritative bundle.
func installCodexPlugin(home string, stdout io.Writer) error {
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	source := filepath.Join(cwd, "tap", "codex")
	if _, err := os.Stat(filepath.Join(source, ".agents", "plugins", "marketplace.json")); err != nil {
		return errors.New("run init --install from the OpenFlywheel source checkout (tap/codex is required)")
	}
	for _, args := range [][]string{{"plugin", "marketplace", "add", source}, {"plugin", "add", "tracing@catena-runtime"}} {
		cmd := exec.Command("codex", args...)
		cmd.Env = append(os.Environ(), "CODEX_HOME="+filepath.Join(home, ".codex"))
		output, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("codex %s: %s", strings.Join(args[:2], " "), output)
		}
		fmt.Fprint(stdout, string(output))
	}
	return nil
}

func writeCodexCredentials(credPath, baseURL, apiKey string) error {
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		return err
	}
	payload := map[string]string{
		"url":     baseURL,
		"api_key": apiKey,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(credPath, data, 0o600)
}

// --- draft-case ---

func runDraftCase(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("draft-case", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAPIToken(), "Personal API Bearer token (barena_pat_*)")
	harness := fs.String("harness", "", "Target harness (codex|claude-code|dsh)")
	asJSON := fs.Bool("json", false, "Emit raw JSON")
	positionals, flagArgs := splitArgs(args, map[string]bool{"url": true, "token": true, "harness": true})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(positionals) == 0 || strings.TrimSpace(positionals[0]) == "" {
		return fmt.Errorf("usage: openflywheel-cli draft-case <sig-id> [--harness codex|claude-code|dsh] [--json]")
	}
	sigID := strings.TrimSpace(positionals[0])
	reqBody := map[string]any{}
	if h := strings.TrimSpace(*harness); h != "" {
		reqBody["harness"] = h
	}

	cfg := newConfig(*baseURL, *token)
	var resp draftCaseResponse
	raw, err := cfg.postJSON("/v1/signals/"+url.PathEscape(sigID)+"/draft-case", reqBody, nil, &resp)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = stdout.Write(append(raw, '\n'))
		return err
	}
	renderDraftCase(stdout, resp)
	return nil
}

func renderDraftCase(w io.Writer, resp draftCaseResponse) {
	fmt.Fprintf(w, "# Drafted Harbor Cases for Signal %s (harness: %s)\n\n", resp.SignalID, resp.Harness)
	for _, draft := range []caseDraft{resp.Train, resp.Validation} {
		if draft.CaseID == "" {
			continue
		}
		fmt.Fprintf(w, "## [%s] %s — %s\n", strings.ToUpper(draft.Role), draft.CaseID, draft.Title)
		if draft.VerifierSummary != "" {
			fmt.Fprintf(w, "Verifier Checks: %s\n\n", draft.VerifierSummary)
		}
		fmt.Fprintf(w, "### instruction.md\n```markdown\n%s\n```\n\n", strings.TrimRight(draft.InstructionMD, "\n"))
		fmt.Fprintf(w, "### environment/Dockerfile\n```dockerfile\n%s\n```\n\n", strings.TrimRight(draft.Dockerfile, "\n"))
		fmt.Fprintf(w, "### tests/test.sh\n```bash\n%s\n```\n\n", strings.TrimRight(draft.TestSH, "\n"))
	}
}

// --- evolve ---

func runEvolve(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evolve", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAPIToken(), "Personal API Bearer token (barena_pat_*)")
	dir := fs.String("dir", ".", "Local project directory containing baseline agent files")
	harness := fs.String("harness", "", "Target harness (codex|claude-code|dsh)")
	strategy := fs.String("strategy", "gepa-pareto", "Optimization strategy")
	rounds := fs.Int("rounds", 3, "Maximum optimization rounds")
	yes := fs.Bool("yes", false, "Skip interactive confirmation prompt")
	wait := fs.Bool("wait", false, "Wait for flywheel run to finish and print Pareto Scorecard")
	asJSON := fs.Bool("json", false, "Emit structured JSON")
	positionals, flagArgs := splitArgs(args, map[string]bool{
		"url": true, "token": true, "dir": true, "harness": true, "strategy": true, "rounds": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(positionals) == 0 || strings.TrimSpace(positionals[0]) == "" {
		return fmt.Errorf("usage: openflywheel-cli evolve <sig-id> [--dir .] [--harness H] [--strategy gepa-pareto] [--rounds 3] [--yes] [--wait] [--json]")
	}
	sigID := strings.TrimSpace(positionals[0])
	cfg := newConfig(*baseURL, *token)

	// 1. Draft train & validation cases
	draftReq := map[string]any{}
	if h := strings.TrimSpace(*harness); h != "" {
		draftReq["harness"] = h
	}
	var draftResp draftCaseResponse
	if _, err := cfg.postJSON("/v1/signals/"+url.PathEscape(sigID)+"/draft-case", draftReq, nil, &draftResp); err != nil {
		return err
	}

	previewOut := stdout
	if *asJSON {
		previewOut = stderr
	}
	if !*asJSON || !*yes {
		fmt.Fprintf(previewOut, "Drafted repro cases for %s (harness=%s):\n", sigID, draftResp.Harness)
		fmt.Fprintf(previewOut, "  - Train:      %s — %s\n", draftResp.Train.CaseID, draftResp.Train.Title)
		if draftResp.Train.VerifierSummary != "" {
			fmt.Fprintf(previewOut, "    Verifier:   %s\n", draftResp.Train.VerifierSummary)
		}
		fmt.Fprintf(previewOut, "  - Validation: %s — %s\n", draftResp.Validation.CaseID, draftResp.Validation.Title)
		if draftResp.Validation.VerifierSummary != "" {
			fmt.Fprintf(previewOut, "    Verifier:   %s\n", draftResp.Validation.VerifierSummary)
		}
	}

	// 2. Confirm
	if !*yes {
		fmt.Fprintf(previewOut, "Confirm cases and start %s evolution (%d rounds)? [y/N]: ", *strategy, *rounds)
		reader := bufio.NewReader(stdin)
		line, _ := reader.ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			return errors.New("evolution cancelled by user")
		}
	}

	var confirmResp confirmCasesResponse
	if _, err := cfg.postJSON("/v1/cases/confirm", map[string]any{
		"cases": []caseDraft{draftResp.Train, draftResp.Validation},
	}, nil, &confirmResp); err != nil {
		return err
	}

	// 3. Read local baseline files
	resolvedHarness := firstNonEmpty(draftResp.Harness, *harness, "codex")
	baseline, err := readLocalBaseline(*dir, resolvedHarness)
	if err != nil {
		return fmt.Errorf("read local baseline: %w", err)
	}

	// 4. Trigger evolve
	evolveReq := map[string]any{
		"train_case_id":       draftResp.Train.CaseID,
		"validation_case_id":  draftResp.Validation.CaseID,
		"regression_case_ids": confirmResp.RegressionCaseIDs,
		"baseline":            baseline,
		"strategy":            *strategy,
		"max_rounds":          *rounds,
	}
	var evolveResp evolveResponse
	if _, err := cfg.postJSON("/v1/signals/"+url.PathEscape(sigID)+"/evolve", evolveReq, nil, &evolveResp); err != nil {
		return err
	}

	if !*wait {
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(map[string]any{
				"flywheel": evolveResp,
				"confirm":  confirmResp,
				"harness":  resolvedHarness,
			})
		}
		fmt.Fprintf(stdout, "Flywheel started: %s (state=%s)\n", evolveResp.ID, evolveResp.State)
		fmt.Fprintf(stdout, "Track progress:   openflywheel-cli status %s\n", evolveResp.ID)
		return nil
	}

	// 5. Poll until awaiting_review or failed
	var fw flywheelStatus
	for {
		if _, err := cfg.getJSON("/v1/flywheels/"+url.PathEscape(evolveResp.ID), &fw); err != nil {
			return err
		}
		if fw.State == "awaiting_review" || fw.State == "completed" || fw.State == "failed" || fw.State == "cancelled" {
			break
		}
		time.Sleep(evolvePollInterval)
	}
	if fw.State == "failed" || fw.State == "cancelled" {
		if fw.Error != "" {
			return fmt.Errorf("flywheel %s %s: %s", fw.ID, fw.State, fw.Error)
		}
		return fmt.Errorf("flywheel %s ended in state %s", fw.ID, fw.State)
	}

	var job analysisJobRecord
	if fw.ImprovementJobID != "" {
		if _, err := cfg.getJSON("/v1/analysis-jobs/"+url.PathEscape(fw.ImprovementJobID), &job); err != nil {
			return err
		}
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{
			"flywheel":        fw,
			"improvement_job": job,
			"harness":         resolvedHarness,
		})
	}

	printParetoScorecard(stdout, fw, job, resolvedHarness)
	return nil
}

func printParetoScorecard(w io.Writer, fw flywheelStatus, job analysisJobRecord, harness string) {
	fmt.Fprintln(w, "")
	fmt.Fprintf(w, "=== Pareto Scorecard (%s) ===\n", fw.ID)
	fmt.Fprintf(w, "State:           %s\n", fw.State)
	fmt.Fprintf(w, "Improvement Job: %s\n", fw.ImprovementJobID)

	art := findCandidateArtifact(job.Artifacts)
	if art == nil {
		fmt.Fprintln(w, "Candidate:       (no improvement_candidate artifact found)")
		return
	}
	var prov artifactProvenance
	_ = json.Unmarshal(art.Provenance, &prov)
	if prov.Harness != "" {
		harness = prov.Harness
	}
	fmt.Fprintf(w, "Artifact:        %s (harness=%s)\n", art.ID, harness)

	// Train / case pass/fail & historical regressions
	if prov.RegressionSummary != nil {
		rs := prov.RegressionSummary
		trainStatus := "FAIL"
		if rs.CandidatePassesTrain {
			trainStatus = "PASS"
		}
		fmt.Fprintf(w, "Train Case:      %s\n", trainStatus)
		fmt.Fprintf(w, "Comparison Cases: %d/%d passed\n", rs.PassedCases, rs.TotalCases)
		fmt.Fprintf(w, "Regressions:     %d/%d\n", rs.RegressedCases, rs.TotalCases)
	} else if len(prov.Compare) > 0 {
		passed := 0
		regressed := 0
		for _, pair := range prov.Compare {
			bPass := trialPassed(pair.Baseline)
			cPass := trialPassed(pair.Candidate)
			if cPass {
				passed++
			}
			if bPass && !cPass {
				regressed++
			}
		}
		fmt.Fprintf(w, "Comparison Cases: %d/%d passed\n", passed, len(prov.Compare))
		fmt.Fprintf(w, "Regressions:     %d/%d\n", regressed, len(prov.Compare))
	}

	// Token delta
	if delta, ok := computeTokenDelta(prov); ok {
		fmt.Fprintf(w, "Token Delta:     %+.0f\n", delta)
	} else {
		fmt.Fprintln(w, "Token Delta:     n/a")
	}

	if len(prov.Compare) > 0 {
		fmt.Fprintln(w, "")
		tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "CASE\tBASELINE\tCANDIDATE")
		for _, pair := range prov.Compare {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", pair.CaseID, passFailLabel(trialPassed(pair.Baseline)), passFailLabel(trialPassed(pair.Candidate)))
		}
		_ = tw.Flush()
	}

	fmt.Fprintln(w, "")
	fmt.Fprintf(w, "Next step: openflywheel-cli apply %s --adopt\n", fw.ImprovementJobID)
}

func trialPassed(t evalTrial) bool {
	if !t.Valid || len(t.Rewards) == 0 {
		return false
	}
	for _, r := range t.Rewards {
		if r < 0.5 {
			return false
		}
	}
	return true
}

func passFailLabel(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

func computeTokenDelta(prov artifactProvenance) (float64, bool) {
	if prov.TokenDelta != nil {
		return *prov.TokenDelta, true
	}
	var baseSum, candSum float64
	found := false
	for _, pair := range prov.Compare {
		bt, bok := trialTokens(pair.Baseline)
		ct, cok := trialTokens(pair.Candidate)
		if !bok || !cok {
			return 0, false
		}
		baseSum += bt
		candSum += ct
		found = true
	}
	if !found {
		return 0, false
	}
	return candSum - baseSum, true
}

func trialTokens(t evalTrial) (float64, bool) {
	if t.InputTokens != nil && t.OutputTokens != nil {
		return *t.InputTokens + *t.OutputTokens, true
	}
	if t.TotalTokens > 0 {
		return t.TotalTokens, true
	}
	if v, ok := t.Metrics["total_tokens"]; ok {
		return v, true
	}
	if v, ok := t.Metrics["tokens"]; ok {
		return v, true
	}
	return 0, false
}

// --- status ---

func runStatus(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAPIToken(), "Personal API Bearer token (barena_pat_*)")
	asJSON := fs.Bool("json", false, "Emit raw JSON")
	positionals, flagArgs := splitArgs(args, map[string]bool{"url": true, "token": true})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(positionals) == 0 || strings.TrimSpace(positionals[0]) == "" {
		return fmt.Errorf("usage: openflywheel-cli status <flywheel-id> [--json]")
	}
	fwID := strings.TrimSpace(positionals[0])
	cfg := newConfig(*baseURL, *token)
	var fw flywheelStatus
	raw, err := cfg.getJSON("/v1/flywheels/"+url.PathEscape(fwID), &fw)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err = stdout.Write(append(raw, '\n'))
		return err
	}
	fmt.Fprintf(stdout, "Flywheel:        %s\n", fw.ID)
	fmt.Fprintf(stdout, "State:           %s\n", fw.State)
	if fw.AnalysisJobID != "" {
		fmt.Fprintf(stdout, "Analysis Job:    %s\n", fw.AnalysisJobID)
	}
	if fw.ImprovementJobID != "" {
		fmt.Fprintf(stdout, "Improvement Job: %s\n", fw.ImprovementJobID)
	}
	if fw.Error != "" {
		fmt.Fprintf(stdout, "Error:           %s\n", fw.Error)
	}
	return nil
}

// --- apply ---

func runApply(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAPIToken(), "Personal API Bearer token (barena_pat_*)")
	dir := fs.String("dir", ".", "Target directory to write candidate files")
	adopt := fs.Bool("adopt", false, "Submit an adopt review before delivering")
	reason := fs.String("reason", "", "Adoption reason (used with --adopt)")
	createPR := fs.Bool("pr", false, "Create a git branch, commit, and open a PR via gh")
	asJSON := fs.Bool("json", false, "Emit structured JSON")
	positionals, flagArgs := splitArgs(args, map[string]bool{
		"url": true, "token": true, "dir": true, "reason": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(positionals) == 0 || strings.TrimSpace(positionals[0]) == "" {
		return fmt.Errorf("usage: openflywheel-cli apply <job-id> [--dir .] [--adopt] [--reason R] [--pr] [--json]")
	}
	jobID := strings.TrimSpace(positionals[0])
	cfg := newConfig(*baseURL, *token)

	// 1. Fetch job & locate improvement_candidate artifact
	var job analysisJobRecord
	if _, err := cfg.getJSON("/v1/analysis-jobs/"+url.PathEscape(jobID), &job); err != nil {
		return err
	}
	art := findCandidateArtifact(job.Artifacts)
	if art == nil {
		return fmt.Errorf("job %q has no improvement_candidate artifact", jobID)
	}

	// 2. Optional adopt review
	if *adopt {
		r := strings.TrimSpace(*reason)
		if r == "" {
			r = "Adopted via openflywheel-cli"
		}
		if _, err := cfg.postJSON("/v1/analysis-jobs/"+url.PathEscape(jobID)+"/reviews", map[string]any{
			"artifact_id": art.ID,
			"decision":    "adopt",
			"reason":      r,
		}, nil, nil); err != nil {
			return err
		}
	}

	// 3. Deliver candidate
	var deliv deliveryResponse
	if _, err := cfg.postJSON("/v1/analysis-jobs/"+url.PathEscape(jobID)+"/deliveries", map[string]any{
		"artifact_id": art.ID,
		"version":     "candidate",
	}, nil, &deliv); err != nil {
		return err
	}
	if len(deliv.Artifact.Files) == 0 {
		return fmt.Errorf("delivery for job %q returned no candidate files", jobID)
	}

	// 4. Validate all paths first before touching disk
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	sortedPaths := make([]string, 0, len(deliv.Artifact.Files))
	for rel := range deliv.Artifact.Files {
		if _, err := safeJoin(absDir, rel); err != nil {
			return fmt.Errorf("unsafe candidate file path %q: %w", rel, err)
		}
		sortedPaths = append(sortedPaths, rel)
	}
	sort.Strings(sortedPaths)

	// Capture the complete pre-apply state before changing any target file.
	activePath, err := safeJoin(absDir, ".openflywheel/active-version.json")
	if err != nil {
		return err
	}
	if _, err := os.Stat(activePath); err == nil {
		return errors.New("an active version already exists; rollback before applying another candidate")
	} else if !os.IsNotExist(err) {
		return err
	}
	baselineBackup := map[string]string{}
	for _, rel := range sortedPaths {
		fullPath, _ := safeJoin(absDir, rel)
		existing, err := os.ReadFile(fullPath)
		if err == nil {
			baselineBackup[rel] = string(existing)
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	harness := firstNonEmpty(deliv.Delivery.Harness, deliv.Artifact.Harness, inferHarnessFromFiles(deliv.Artifact.Files))
	versionID := firstNonEmpty(deliv.Delivery.VersionID, deliv.Artifact.ID)
	sha256 := firstNonEmpty(deliv.Delivery.ContentSHA256, deliv.Artifact.ContentSHA256)

	record := activeVersionRecord{
		VersionID:     versionID,
		ContentSHA256: sha256,
		JobID:         jobID,
		ArtifactID:    art.ID,
		Harness:       harness,
		AppliedAt:     time.Now().UTC().Format(time.RFC3339),
		AppliedFiles:  sortedPaths,
		BaselineFiles: baselineBackup,
	}
	if err := os.MkdirAll(filepath.Dir(activePath), 0o700); err != nil {
		return err
	}
	recBytes, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	recBytes = append(recBytes, '\n')
	if err := os.WriteFile(activePath, recBytes, 0o600); err != nil {
		return err
	}

	// Persist recovery information first; a failed write can then be rolled back.
	for _, rel := range sortedPaths {
		fullPath, _ := safeJoin(absDir, rel)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(fullPath, []byte(deliv.Artifact.Files[rel]), 0o644); err != nil {
			return err
		}
	}

	prURL := ""
	var prErr error
	if *createPR {
		prURL, prErr = createEvolutionPR(absDir, jobID, versionID, sortedPaths)
		if prErr != nil && !*asJSON {
			fmt.Fprintf(stderr, "Warning: could not automatically open PR (%v).\n", prErr)
			fmt.Fprintf(stderr, "Files were applied locally. Commit and open a PR manually from %s.\n", absDir)
		}
	}

	if *asJSON {
		out := map[string]any{
			"active_version": record,
			"applied_files":  sortedPaths,
		}
		if prURL != "" {
			out["pr_url"] = prURL
		}
		if prErr != nil {
			out["pr_error"] = prErr.Error()
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}

	fmt.Fprintf(stdout, "Applied version %s (harness=%s, sha256=%s):\n", record.VersionID, record.Harness, record.ContentSHA256)
	for _, rel := range sortedPaths {
		fmt.Fprintf(stdout, "  - %s\n", rel)
	}
	fmt.Fprintf(stdout, "Recorded active version: %s\n", activePath)
	if prURL != "" {
		fmt.Fprintf(stdout, "Pull request created: %s\n", prURL)
	}
	return nil
}

func createEvolutionPR(dir, jobID, versionID string, files []string) (string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", errors.New("git is not installed or not in PATH")
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return "", errors.New("gh (GitHub CLI) is not installed or not in PATH")
	}
	shortID := shortIdentifier(firstNonEmpty(jobID, versionID))
	branch := "codex/evolve-" + shortID

	runCmd := func(name string, cmdArgs ...string) (string, error) {
		c := exec.Command(name, cmdArgs...)
		c.Dir = dir
		out, err := c.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	if out, err := runCmd("git", "diff", "--cached", "--name-only"); err != nil || out != "" {
		return "", errors.New("commit or unstage existing staged changes before creating an evolution PR")
	}
	if out, err := runCmd("git", "checkout", "-b", branch); err != nil {
		return "", fmt.Errorf("git checkout -b %s: %s", branch, out)
	}
	addArgs := append([]string{"add", "--"}, files...)
	if out, err := runCmd("git", addArgs...); err != nil {
		return "", fmt.Errorf("git add: %s", out)
	}
	commitMsg := fmt.Sprintf("openflywheel: apply evolved candidate %s (job %s)", versionID, jobID)
	if out, err := runCmd("git", "commit", "-m", commitMsg); err != nil {
		return "", fmt.Errorf("git commit: %s", out)
	}
	if out, err := runCmd("git", "push", "--set-upstream", "origin", branch); err != nil {
		return "", fmt.Errorf("git push: %s", out)
	}
	prTitle := fmt.Sprintf("OpenFlywheel: apply evolved candidate %s", shortID)
	prBody := fmt.Sprintf("Applied OpenFlywheel candidate `%s` from analysis job `%s`.", versionID, jobID)
	out, err := runCmd("gh", "pr", "create", "--title", prTitle, "--body", prBody)
	if err != nil {
		return "", fmt.Errorf("gh pr create: %s", out)
	}
	return out, nil
}

func shortIdentifier(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	clean := b.String()
	if len(clean) > 8 {
		return clean[len(clean)-8:]
	}
	if clean == "" {
		return "candidate"
	}
	return clean
}

// --- rollback ---

func runRollback(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	baseURL := fs.String("url", defaultURL(), "OpenFlywheel server URL")
	token := fs.String("token", defaultAPIToken(), "Personal API Bearer token (barena_pat_*)")
	dir := fs.String("dir", ".", "Target directory to restore baseline files")
	asJSON := fs.Bool("json", false, "Emit structured JSON")
	positionals, flagArgs := splitArgs(args, map[string]bool{"url": true, "token": true, "dir": true})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}

	activePath, err := safeJoin(absDir, ".openflywheel/active-version.json")
	if err != nil {
		return err
	}
	var active activeVersionRecord
	hasActive := false
	if raw, err := os.ReadFile(activePath); err == nil {
		if err := json.Unmarshal(raw, &active); err != nil {
			return fmt.Errorf("invalid active-version backup: %w", err)
		}
		hasActive = true
		for _, rel := range active.AppliedFiles {
			if _, err := safeJoin(absDir, rel); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	jobID := ""
	if len(positionals) > 0 {
		jobID = strings.TrimSpace(positionals[0])
	}
	if jobID == "" && hasActive {
		jobID = active.JobID
	}

	if hasActive && jobID != active.JobID {
		return errors.New("requested job does not match the active version; refusing to overwrite its backup")
	}
	var restoreFiles map[string]string
	source := ""
	if hasActive {
		restoreFiles = active.BaselineFiles
		if restoreFiles == nil {
			restoreFiles = map[string]string{}
		}
		source = "local-backup"
	}

	// Try server baseline delivery first if jobID is explicitly given (or available with server)
	if !hasActive && jobID != "" && strings.TrimSpace(*baseURL) != "" {
		cfg := newConfig(*baseURL, *token)
		artID := active.ArtifactID
		if artID == "" || (hasActive && active.JobID != jobID) {
			var job analysisJobRecord
			if _, err := cfg.getJSON("/v1/analysis-jobs/"+url.PathEscape(jobID), &job); err == nil {
				if art := findCandidateArtifact(job.Artifacts); art != nil {
					artID = art.ID
				}
			}
		}
		if artID != "" {
			var deliv deliveryResponse
			if _, err := cfg.postJSON("/v1/analysis-jobs/"+url.PathEscape(jobID)+"/deliveries", map[string]any{
				"artifact_id": artID,
				"version":     "baseline",
			}, nil, &deliv); err == nil && len(deliv.Artifact.Files) > 0 {
				restoreFiles = deliv.Artifact.Files
				source = "server"
			}
		}
	}

	if restoreFiles == nil && hasActive && len(active.BaselineFiles) > 0 {
		restoreFiles = active.BaselineFiles
		source = "local-backup"
	}

	if restoreFiles == nil && !(hasActive && len(active.AppliedFiles) > 0) {
		return errors.New("no baseline files available from server or .openflywheel/active-version.json")
	}

	// Validate paths before writing
	restoredPaths := make([]string, 0, len(restoreFiles))
	for rel := range restoreFiles {
		if _, err := safeJoin(absDir, rel); err != nil {
			return fmt.Errorf("unsafe baseline file path %q: %w", rel, err)
		}
		restoredPaths = append(restoredPaths, rel)
	}
	sort.Strings(restoredPaths)

	for _, rel := range restoredPaths {
		fullPath, _ := safeJoin(absDir, rel)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(fullPath, []byte(restoreFiles[rel]), 0o644); err != nil {
			return err
		}
	}

	// Remove files that were newly added by apply and not present in baseline
	var removedPaths []string
	if hasActive {
		for _, applied := range active.AppliedFiles {
			if _, inBaseline := restoreFiles[applied]; inBaseline {
				continue
			}
			fullPath, err := safeJoin(absDir, applied)
			if err != nil {
				return err
			}
			if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
				return err
			}
			removedPaths = append(removedPaths, applied)
		}
		if err := os.Remove(activePath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	if source == "" {
		source = "local-backup"
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{
			"source":         source,
			"job_id":         jobID,
			"restored_files": restoredPaths,
			"removed_files":  removedPaths,
		})
	}

	fmt.Fprintf(stdout, "Rolled back baseline (source=%s):\n", source)
	for _, rel := range restoredPaths {
		fmt.Fprintf(stdout, "  - restored %s\n", rel)
	}
	for _, rel := range removedPaths {
		fmt.Fprintf(stdout, "  - removed  %s\n", rel)
	}
	return nil
}

// --- Local baseline & safe path helpers ---

func findCandidateArtifact(artifacts []artifactRecord) *artifactRecord {
	for i := range artifacts {
		if artifacts[i].Type == "improvement_candidate" || artifacts[i].Type == "rsi_candidate" {
			return &artifacts[i]
		}
	}
	return nil
}

func inferHarnessFromFiles(files map[string]string) string {
	for p := range files {
		clean := filepath.ToSlash(p)
		if clean == "dsh-system-prompt.json" || clean == "dsh-harness-policy.json" || strings.HasPrefix(clean, ".dsh/") {
			return "dsh"
		}
		if clean == "CLAUDE.md" || strings.HasPrefix(clean, ".claude/") {
			return "claude-code"
		}
	}
	return "codex"
}

func readLocalBaseline(dir, harness string) (map[string]string, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}

	var readErr error
	readIfExists := func(rel string) {
		if readErr != nil {
			return
		}
		path, err := safeJoin(absDir, rel)
		if err != nil {
			readErr = err
			return
		}
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			readErr = err
			return
		}
		if len(bytes.TrimSpace(data)) > 0 {
			files[rel] = string(data)
		}
	}

	readSkills := func(prefix string) {
		pattern := filepath.Join(absDir, filepath.FromSlash(prefix), "*", "SKILL.md")
		matches, _ := filepath.Glob(pattern)
		for _, m := range matches {
			skillName := filepath.Base(filepath.Dir(m))
			if skillName == "harness-improvement" || skillName == "trace-analysis" {
				continue
			}
			rel, err := filepath.Rel(absDir, m)
			if err != nil {
				continue
			}
			readIfExists(filepath.ToSlash(rel))
		}
	}

	switch harness {
	case "claude-code":
		readIfExists("CLAUDE.md")
		readSkills(".claude/skills")
		if len(files) == 0 {
			files["CLAUDE.md"] = "# Claude Code Instructions\n\nFollow repository conventions and verify changes before finishing.\n"
		}
	case "dsh":
		readIfExists("dsh-system-prompt.json")
		readIfExists("dsh-harness-policy.json")
		readSkills(".agents/skills")
		if pluginMatches, _ := filepath.Glob(filepath.Join(absDir, ".dsh", "plugins", "*.mjs")); len(pluginMatches) > 0 {
			for _, m := range pluginMatches {
				rel, err := filepath.Rel(absDir, m)
				if err == nil {
					readIfExists(filepath.ToSlash(rel))
				}
			}
		}
		if _, ok := files["dsh-system-prompt.json"]; !ok {
			files["dsh-system-prompt.json"] = `{"personaPrefix":"You are a helpful shell assistant."}`
		}
	default:
		readIfExists("AGENTS.md")
		readSkills(".agents/skills")
		if len(files) == 0 {
			files["AGENTS.md"] = "# Agent Instructions\n\nFollow repository conventions and verify changes before finishing.\n"
		}
	}
	if readErr != nil {
		return nil, readErr
	}
	return files, nil
}

func safeJoin(baseDir, relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", errors.New("empty path")
	}
	if strings.Contains(relPath, "\\") {
		return "", errors.New("backslash not allowed in relative path")
	}
	if filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") {
		return "", errors.New("absolute path not allowed")
	}
	clean := filepath.Clean(filepath.FromSlash(relPath))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("path traversal not allowed")
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(absBase, clean)
	relCheck, err := filepath.Rel(absBase, joined)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes target directory")
	}
	current := absBase
	for _, component := range strings.Split(clean, string(filepath.Separator)) {
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("symlinks are not allowed in target file paths")
		}
	}
	return joined, nil
}

func quoteSH(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quotePS(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
