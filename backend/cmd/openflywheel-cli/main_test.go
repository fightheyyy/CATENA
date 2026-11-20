package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenFlywheelCLISignalsPullAndInit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/signals":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"available": true,
				"signals": []map[string]any{
					{
						"id":                    "sig-1234567890ab",
						"detector_id":           "tool_retry_loop",
						"severity":              "critical",
						"title":                 "工具 shell 连续退出异常 exit_code=127 (2 次)",
						"signature":             "zsh: command not found: rg",
						"agent_id":              "agent-codex",
						"agent_name":            "我的 Codex",
						"tool_name":             "shell",
						"exit_code":             "127",
						"occurrence_count":      4,
						"affected_traces":       2,
						"latest_trace_id":       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
						"sample_span_id":        "span-shell-02",
						"sample_input":          "rg handleCommand .",
						"sample_error":          "zsh: command not found: rg (exit_code=127)",
						"stage":                 "regressed",
						"regressed":             true,
						"recommended_objective": "添加缺失 rg 回退策略并验证",
					},
				},
			})
		case "/v1/signals/sig-direct999":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                    "sig-direct999",
				"detector_id":           "nonzero_command_exit",
				"severity":              "high",
				"title":                 "命令工具 exec 非零退出 (exit_code=1)",
				"signature":             "exit_code=1",
				"agent_id":              "agent-codex",
				"agent_name":            "Codex",
				"tool_name":             "exec",
				"exit_code":             "1",
				"occurrence_count":      2,
				"affected_traces":       1,
				"latest_trace_id":       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				"sample_span_id":        "span-shell-02",
				"sample_input":          "pytest -q",
				"sample_error":          "Process exited with code 1",
				"stage":                 "open",
				"regressed":             false,
				"recommended_objective": "Fix exit_code=1 in exec",
			})
		case "/v1/traces/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"summary": map[string]any{"trace_id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "span_count": 2, "error_count": 1},
				"spans": []map[string]any{
					{"span_id": "span-shell-02", "name": "tool.shell", "status_code": 2, "output": "zsh: command not found: rg"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var out, errBuf bytes.Buffer
	if err := run([]string{"signals", "--url", srv.URL, "--token", "test-secret"}, &out, &errBuf); err != nil {
		t.Fatalf("signals command failed: %v", err)
	}
	if !strings.Contains(out.String(), "sig-1234567890ab") || !strings.Contains(out.String(), "REGRESSED") {
		t.Fatalf("unexpected signals output:\n%s", out.String())
	}

	out.Reset()
	if err := run([]string{"pull", "sig-direct999", "--url", srv.URL, "--token", "test-secret"}, &out, &errBuf); err != nil {
		t.Fatalf("direct pull command failed: %v", err)
	}
	if !strings.Contains(out.String(), "# OpenFlywheel Failure Signal: sig-direct999") || !strings.Contains(out.String(), "pytest -q") {
		t.Fatalf("unexpected direct pull markdown output:\n%s", out.String())
	}

	out.Reset()
	if err := run([]string{"pull", "sig-1234567890ab", "--url", srv.URL, "--token", "test-secret"}, &out, &errBuf); err != nil {
		t.Fatalf("pull fallback command failed: %v", err)
	}
	if !strings.Contains(out.String(), "# OpenFlywheel Failure Signal: sig-1234567890ab") || !strings.Contains(out.String(), "rg handleCommand .") {
		t.Fatalf("unexpected pull markdown output:\n%s", out.String())
	}

	out.Reset()
	if err := run([]string{"init", "--url", "https://flywheel.test", "--token", "tok'1", "--agent", "O'Brien", "--shell", "sh"}, &out, &errBuf); err != nil {
		t.Fatalf("init command failed: %v", err)
	}
	if !strings.Contains(out.String(), `export OPENFLYWHEEL_API_KEY='tok'\''1'`) || !strings.Contains(out.String(), `/v1/otlp/v1/traces`) {
		t.Fatalf("unexpected init output:\n%s", out.String())
	}
}
