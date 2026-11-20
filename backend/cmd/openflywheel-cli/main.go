package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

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

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "openflywheel-cli: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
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
	case "-h", "--help", "help":
		printUsage(stdout)
		return nil
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown subcommand %q", cmd)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "OpenFlywheel CLI — Agent-native triage & context bridge")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  openflywheel-cli signals [--url URL] [--token PAT] [--agent AGENT_ID] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli pull <sig-...|trace_id> [--url URL] [--token PAT] [--json]")
	fmt.Fprintln(w, "  openflywheel-cli init --url URL --token AGENT_KEY [--agent NAME] [--shell sh|powershell]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Environment:")
	fmt.Fprintln(w, "  OPENFLYWHEEL_API_TOKEN  Personal API Token (barena_pat_*) for signals / pull")
	fmt.Fprintln(w, "  OPENFLYWHEEL_API_KEY    Agent connection key (catena_agent_*) for OTLP init")
}

func firstNonEmptyEnv(keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

func defaultEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

type httpStatusError struct {
	status int
	path   string
	body   string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("GET %s failed (%d): %s", e.path, e.status, e.body)
}

func newConfig(baseURL, token string) cliConfig {
	return cliConfig{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

func (c cliConfig) getJSON(path string, dst any) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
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
			status: resp.StatusCode,
			path:   path,
			body:   strings.TrimSpace(string(body)),
		}
	}
	if dst != nil {
		if err := json.Unmarshal(body, dst); err != nil {
			return nil, err
		}
	}
	return body, nil
}

func runSignals(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("signals", flag.ContinueOnError)
	baseURL := fs.String("url", defaultEnv("OPENFLYWHEEL_URL", "http://127.0.0.1:8080"), "OpenFlywheel server URL")
	token := fs.String("token", firstNonEmptyEnv("OPENFLYWHEEL_API_TOKEN", "OPENFLYWHEEL_PAT", "OPENFLYWHEEL_API_KEY"), "Personal API Bearer token (barena_pat_*)")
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
	baseURL := fs.String("url", defaultEnv("OPENFLYWHEEL_URL", "http://127.0.0.1:8080"), "OpenFlywheel server URL")
	token := fs.String("token", firstNonEmptyEnv("OPENFLYWHEEL_API_TOKEN", "OPENFLYWHEEL_PAT", "OPENFLYWHEEL_API_KEY"), "Personal API Bearer token (barena_pat_*)")
	asJSON := fs.Bool("json", false, "Emit structured JSON")
	var targetID string
	var flagArgs []string
	for _, arg := range args {
		if targetID == "" && !strings.HasPrefix(arg, "-") {
			targetID = strings.TrimSpace(arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
	}
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if targetID == "" && fs.NArg() > 0 {
		targetID = strings.TrimSpace(fs.Arg(0))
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
			if listErr := func() error { _, e := cfg.getJSON("/v1/signals", &sp); return e }(); listErr != nil {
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

func runInit(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	baseURL := fs.String("url", defaultEnv("OPENFLYWHEEL_URL", "http://127.0.0.1:8080"), "OpenFlywheel server URL")
	token := fs.String("token", defaultEnv("OPENFLYWHEEL_API_KEY", "<OPENFLYWHEEL_API_KEY>"), "Agent API token")
	agentName := fs.String("agent", "my-agent", "Target Agent display name")
	shell := fs.String("shell", "sh", "Target shell (sh|powershell)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	u := strings.TrimRight(strings.TrimSpace(*baseURL), "/")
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

func quoteSH(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quotePS(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
