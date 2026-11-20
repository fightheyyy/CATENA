package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

func TestInitInstallAndConfigPersistence(t *testing.T) {
	t.Chdir("../../..")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\ntest -d \"$CODEX_HOME\" || exit 1\nprintf '%s\\n' \"$*\" >> \"$CODEX_HOME/install.log\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENFLYWHEEL_URL", "")
	t.Setenv("OPENFLYWHEEL_API_TOKEN", "")
	t.Setenv("OPENFLYWHEEL_PAT", "")
	t.Setenv("OPENFLYWHEEL_API_KEY", "")

	// Pre-populate ~/.claude/settings.json with existing user settings & hooks
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	existingSettings := `{
  "theme": "dark",
  "permissions": {"allow": ["Read"]},
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "echo user-custom-hook"}]}
    ]
  }
}`
	claudePath := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(claudePath, []byte(existingSettings), 0o600); err != nil {
		t.Fatal(err)
	}

	// Dry-run should not write config.json or codex credentials
	var out, errBuf bytes.Buffer
	if err := run([]string{
		"init", "--install", "--target", "all", "--home", home, "--dry-run",
		"--url", "https://flywheel.local", "--token", "catena_agent_abc", "--pat", "barena_pat_xyz",
	}, &out, &errBuf); err != nil {
		t.Fatalf("init --dry-run failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".openflywheel", "config.json")); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not create config.json")
	}

	// Real install
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer barena_pat_xyz" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"available": true,
			"signals": []map[string]any{
				{"id": "sig-cfg123", "severity": "high", "stage": "open", "affected_traces": 3, "title": "Config fallback works", "signature": "err"},
			},
		})
	}))
	defer srv.Close()

	out.Reset()
	if err := run([]string{
		"init", "--install", "--target", "all", "--home", home,
		"--url", srv.URL, "--token", "catena_agent_abc", "--pat", "barena_pat_xyz", "--agent", "dev-codex",
	}, &out, &errBuf); err != nil {
		t.Fatalf("init --install failed: %v", err)
	}
	if !strings.Contains(out.String(), "openflywheel-cli signals") {
		t.Fatalf("expected next step in init output, got:\n%s", out.String())
	}

	// Verify config.json permissions & contents
	cfgPath := filepath.Join(home, ".openflywheel", "config.json")
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("config.json missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected config.json mode 0600, got %o", perm)
	}
	var saved persistedConfig
	rawCfg, _ := os.ReadFile(cfgPath)
	if err := json.Unmarshal(rawCfg, &saved); err != nil {
		t.Fatalf("invalid config.json: %v", err)
	}
	if saved.URL != srv.URL || saved.APIToken != "barena_pat_xyz" || saved.AgentKey != "catena_agent_abc" || saved.AgentName != "dev-codex" {
		t.Fatalf("unexpected persisted config: %+v", saved)
	}

	// Verify Claude settings.json preserved existing settings & hook and merged Stop + SessionEnd
	rawClaude, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("read claude settings: %v", err)
	}
	var claudeObj map[string]any
	if err := json.Unmarshal(rawClaude, &claudeObj); err != nil {
		t.Fatalf("parse claude settings: %v", err)
	}
	if claudeObj["theme"] != "dark" {
		t.Fatalf("existing claude setting 'theme' was lost: %v", claudeObj)
	}
	hooksMap := claudeObj["hooks"].(map[string]any)
	stopHooks := hooksMap["Stop"].([]any)
	if len(stopHooks) != 2 {
		t.Fatalf("expected 2 Stop hook groups (user + openflywheel), got %d", len(stopHooks))
	}
	sessionEndHooks := hooksMap["SessionEnd"].([]any)
	if len(sessionEndHooks) != 1 {
		t.Fatalf("expected 1 SessionEnd hook group, got %d", len(sessionEndHooks))
	}

	// Re-running init --install should be idempotent (still 2 Stop hooks, not 3)
	if err := run([]string{
		"init", "--install", "--target", "claude", "--home", home,
		"--url", srv.URL, "--token", "catena_agent_abc",
	}, &out, &errBuf); err != nil {
		t.Fatalf("second init --install failed: %v", err)
	}
	rawClaude, _ = os.ReadFile(claudePath)
	_ = json.Unmarshal(rawClaude, &claudeObj)
	if len(claudeObj["hooks"].(map[string]any)["Stop"].([]any)) != 2 {
		t.Fatalf("expected idempotent Stop hooks count=2")
	}

	// Verify Codex credentials.json
	codexPath := filepath.Join(home, ".codex", "plugins", "tracing", "credentials.json")
	codexInfo, err := os.Stat(codexPath)
	if err != nil {
		t.Fatalf("codex credentials.json missing: %v", err)
	}
	if perm := codexInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected codex credentials.json mode 0600, got %o", perm)
	}
	var creds map[string]string
	rawCreds, _ := os.ReadFile(codexPath)
	if err := json.Unmarshal(rawCreds, &creds); err != nil {
		t.Fatalf("invalid credentials.json: %v", err)
	}
	if creds["url"] != srv.URL || creds["api_key"] != "catena_agent_abc" {
		t.Fatalf("unexpected codex credentials: %+v", creds)
	}

	// Verify `signals` falls back to ~/.openflywheel/config.json when --url and --token are omitted
	out.Reset()
	if err := run([]string{"signals"}, &out, &errBuf); err != nil {
		t.Fatalf("signals with persisted config failed: %v", err)
	}
	if !strings.Contains(out.String(), "sig-cfg123") {
		t.Fatalf("expected sig-cfg123 from persisted config, got:\n%s", out.String())
	}
}

func TestDraftCaseEvolveStatusApplyAndRollback(t *testing.T) {
	oldInterval := evolvePollInterval
	evolvePollInterval = 5 * time.Millisecond
	t.Cleanup(func() { evolvePollInterval = oldInterval })

	var pollCount atomic.Int32
	var reviewedAdopt atomic.Bool
	var evolveReceivedBaseline map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer pat-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/signals/sig-abc12345/draft-case":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"signal_id": "sig-abc12345",
				"harness":   "codex",
				"train": map[string]any{
					"case_id":          "sig-abc12345-train",
					"harness":          "codex",
					"role":             "train",
					"source_signal_id": "sig-abc12345",
					"title":            "Fallback when rg is missing",
					"instruction_md":   "Search for handleCommand without failing if rg is absent.",
					"dockerfile":       "FROM ubuntu:24.04\nRUN apt-get update",
					"task_toml":        "[task]\nid = \"sig-abc12345-train\"",
					"test_sh":          "#!/bin/sh\necho 1 > /logs/verifier/reward.txt",
					"verifier_summary": "Checks /tmp/openflywheel-answer.txt contains handleCommand and zero exit 127",
				},
				"validation": map[string]any{
					"case_id":          "sig-abc12345-validation",
					"harness":          "codex",
					"role":             "validation",
					"source_signal_id": "sig-abc12345",
					"title":            "Held-out search without rg",
					"instruction_md":   "Search for parseConfig without failing if rg is absent.",
					"dockerfile":       "FROM ubuntu:24.04\nRUN apt-get update && echo v2",
					"task_toml":        "[task]\nid = \"sig-abc12345-validation\"",
					"test_sh":          "#!/bin/sh\necho 1 > /logs/verifier/reward.txt",
					"verifier_summary": "Checks /tmp/openflywheel-answer.txt contains parseConfig",
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/cases/confirm":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"cases": []map[string]any{
					{"id": "sig-abc12345-train", "sha256": "aaa", "harness": "codex", "role": "train"},
					{"id": "sig-abc12345-validation", "sha256": "bbb", "harness": "codex", "role": "validation"},
				},
				"regression_case_ids": []string{"sig-prev0001-validation"},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/signals/sig-abc12345/evolve":
			var body struct {
				Baseline map[string]string `json:"baseline"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			evolveReceivedBaseline = body.Baseline
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        "flywheel-9999",
				"state":     "accepted",
				"signal_id": "sig-abc12345",
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/flywheels/flywheel-9999":
			n := pollCount.Add(1)
			state := "running"
			if n >= 2 {
				state = "awaiting_review"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                 "flywheel-9999",
				"state":              state,
				"analysis_job_id":    "job-analyze-1",
				"improvement_job_id": "job-improve-42",
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/analysis-jobs/job-improve-42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job_id":   "job-improve-42",
				"state":    "completed",
				"pipeline": "improve",
				"artifacts": []map[string]any{
					{
						"id":                "art-cand-42",
						"job_id":            "job-improve-42",
						"type":              "improvement_candidate",
						"schema_version":    "catena.artifact.v1",
						"validation_status": "review_required",
						"payload":           map[string]any{"id": "ver-cand-42"},
						"provenance": map[string]any{
							"baseline_id": "ver-base-1",
							"harness":     "codex",
							"token_delta": -120,
							"regression_summary": map[string]any{
								"total_cases":            2,
								"held_out_cases":         1,
								"passed_cases":           2,
								"regressed_cases":        0,
								"zero_regressions":       true,
								"candidate_passes_train": true,
							},
							"compare": []map[string]any{
								{
									"case_id":   "sig-abc12345-validation",
									"baseline":  map[string]any{"id": "t1", "valid": true, "rewards": map[string]float64{"reward": 0}},
									"candidate": map[string]any{"id": "t2", "valid": true, "rewards": map[string]float64{"reward": 1}},
								},
								{
									"case_id":   "sig-prev0001-validation",
									"baseline":  map[string]any{"id": "t3", "valid": true, "rewards": map[string]float64{"reward": 1}},
									"candidate": map[string]any{"id": "t4", "valid": true, "rewards": map[string]float64{"reward": 1}},
								},
							},
						},
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/analysis-jobs/job-improve-42/reviews":
			var body struct {
				ArtifactID string `json:"artifact_id"`
				Decision   string `json:"decision"`
				Reason     string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.ArtifactID == "art-cand-42" && body.Decision == "adopt" && body.Reason != "" {
				reviewedAdopt.Store(true)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"job_id": "job-improve-42"})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/analysis-jobs/job-improve-42/deliveries":
			var body struct {
				ArtifactID string `json:"artifact_id"`
				Version    string `json:"version"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Version == "candidate" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"delivery": map[string]any{
						"job_id":         "job-improve-42",
						"artifact_id":    "art-cand-42",
						"version":        "candidate",
						"version_id":     "ver-cand-42",
						"content_sha256": "deadbeef42",
						"harness":        "codex",
					},
					"artifact": map[string]any{
						"id":             "ver-cand-42",
						"content_sha256": "deadbeef42",
						"files": map[string]string{
							"AGENTS.md": "# Improved AGENTS\nUse grep -rn when rg is missing.\n",
							".agents/skills/search-fallback/SKILL.md": "# Search Fallback Skill\n",
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"delivery": map[string]any{
					"job_id":         "job-improve-42",
					"artifact_id":    "art-cand-42",
					"version":        "baseline",
					"version_id":     "ver-base-1",
					"content_sha256": "base0001",
					"harness":        "codex",
				},
				"artifact": map[string]any{
					"id":             "ver-base-1",
					"content_sha256": "base0001",
					"files": map[string]string{
						"AGENTS.md": "# Original Baseline AGENTS\n",
					},
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. draft-case
	var out, errBuf bytes.Buffer
	if err := run([]string{"draft-case", "sig-abc12345", "--harness", "codex", "--url", srv.URL, "--token", "pat-1"}, &out, &errBuf); err != nil {
		t.Fatalf("draft-case failed: %v", err)
	}
	if !strings.Contains(out.String(), "sig-abc12345-train") || !strings.Contains(out.String(), "FROM ubuntu:24.04") || !strings.Contains(out.String(), "/logs/verifier/reward.txt") {
		t.Fatalf("unexpected draft-case output:\n%s", out.String())
	}

	// 2. evolve --yes --wait with local baseline dir
	workDir := t.TempDir()
	origAgents := "# Original Baseline AGENTS\n"
	if err := os.WriteFile(filepath.Join(workDir, "AGENTS.md"), []byte(origAgents), 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if err := run([]string{
		"evolve", "sig-abc12345", "--dir", workDir, "--harness", "codex",
		"--strategy", "gepa-pareto", "--rounds", "3", "--yes", "--wait",
		"--url", srv.URL, "--token", "pat-1",
	}, &out, &errBuf); err != nil {
		t.Fatalf("evolve --yes --wait failed: %v", err)
	}
	if evolveReceivedBaseline["AGENTS.md"] != origAgents {
		t.Fatalf("expected local AGENTS.md baseline to be sent, got %+v", evolveReceivedBaseline)
	}
	scorecard := out.String()
	if !strings.Contains(scorecard, "Pareto Scorecard") || !strings.Contains(scorecard, "Train Case:      PASS") || !strings.Contains(scorecard, "Regressions:     0/2") || !strings.Contains(scorecard, "Token Delta:     -120") {
		t.Fatalf("unexpected scorecard output:\n%s", scorecard)
	}

	// 3. status
	out.Reset()
	if err := run([]string{"status", "flywheel-9999", "--url", srv.URL, "--token", "pat-1"}, &out, &errBuf); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !strings.Contains(out.String(), "awaiting_review") || !strings.Contains(out.String(), "job-improve-42") {
		t.Fatalf("unexpected status output:\n%s", out.String())
	}

	// 4. apply --adopt
	out.Reset()
	if err := run([]string{
		"apply", "job-improve-42", "--dir", workDir, "--adopt", "--reason", "Zero regressions verified",
		"--url", srv.URL, "--token", "pat-1",
	}, &out, &errBuf); err != nil {
		t.Fatalf("apply --adopt failed: %v", err)
	}
	if !reviewedAdopt.Load() {
		t.Fatalf("expected adopt review to be submitted")
	}
	gotAgents, err := os.ReadFile(filepath.Join(workDir, "AGENTS.md"))
	if err != nil || !strings.Contains(string(gotAgents), "Use grep -rn") {
		t.Fatalf("AGENTS.md not updated: %q (err=%v)", string(gotAgents), err)
	}
	skillPath := filepath.Join(workDir, ".agents", "skills", "search-fallback", "SKILL.md")
	if _, err := os.Stat(skillPath); err != nil {
		t.Fatalf("expected new skill file to be written: %v", err)
	}
	activePath := filepath.Join(workDir, ".openflywheel", "active-version.json")
	activeInfo, err := os.Stat(activePath)
	if err != nil || activeInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected active-version.json with 0600, err=%v", err)
	}
	var activeRec activeVersionRecord
	rawActive, _ := os.ReadFile(activePath)
	if err := json.Unmarshal(rawActive, &activeRec); err != nil {
		t.Fatalf("invalid active-version.json: %v", err)
	}
	if activeRec.VersionID != "ver-cand-42" || activeRec.ContentSHA256 != "deadbeef42" || activeRec.BaselineFiles["AGENTS.md"] != origAgents {
		t.Fatalf("unexpected active-version.json: %+v", activeRec)
	}

	// 5. rollback via server baseline delivery
	out.Reset()
	if err := run([]string{"rollback", "job-improve-42", "--dir", workDir, "--url", srv.URL, "--token", "pat-1"}, &out, &errBuf); err != nil {
		t.Fatalf("rollback failed: %v", err)
	}
	restoredAgents, _ := os.ReadFile(filepath.Join(workDir, "AGENTS.md"))
	if string(restoredAgents) != origAgents {
		t.Fatalf("expected AGENTS.md restored to original baseline, got %q", string(restoredAgents))
	}
	if _, err := os.Stat(skillPath); !os.IsNotExist(err) {
		t.Fatalf("expected newly-added candidate skill file to be removed on rollback")
	}
	if _, err := os.Stat(activePath); !os.IsNotExist(err) {
		t.Fatalf("expected active-version.json to be removed on rollback")
	}
}

func TestApplyRejectsPathTraversalAndOfflineRollback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/analysis-jobs/job-bad":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job_id": "job-bad",
				"artifacts": []map[string]any{
					{"id": "art-bad", "type": "improvement_candidate"},
				},
			})
		case "/v1/analysis-jobs/job-bad/deliveries":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"delivery": map[string]any{"version_id": "v-bad", "content_sha256": "000"},
				"artifact": map[string]any{
					"id": "v-bad",
					"files": map[string]string{
						"../escape.txt": "pwned",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	workDir := t.TempDir()
	var out, errBuf bytes.Buffer
	err := run([]string{"apply", "job-bad", "--dir", workDir, "--url", srv.URL, "--token", "pat"}, &out, &errBuf)
	if err == nil || !strings.Contains(err.Error(), "unsafe candidate file path") {
		t.Fatalf("expected path traversal rejection, got err=%v", err)
	}

	// Test offline rollback using local active-version.json backup
	if err := os.WriteFile(filepath.Join(workDir, "CLAUDE.md"), []byte("candidate"), 0o644); err != nil {
		t.Fatal(err)
	}
	metaDir := filepath.Join(workDir, ".openflywheel")
	_ = os.MkdirAll(metaDir, 0o700)
	rec := activeVersionRecord{
		VersionID:     "v-local",
		ContentSHA256: "sha-local",
		JobID:         "job-offline",
		ArtifactID:    "art-offline",
		Harness:       "claude-code",
		AppliedFiles:  []string{"CLAUDE.md"},
		BaselineFiles: map[string]string{"CLAUDE.md": "original claude"},
	}
	raw, _ := json.Marshal(rec)
	_ = os.WriteFile(filepath.Join(metaDir, "active-version.json"), raw, 0o600)

	out.Reset()
	if err := run([]string{"rollback", "--dir", workDir, "--url", "http://127.0.0.1:1"}, &out, &errBuf); err != nil {
		t.Fatalf("offline rollback failed: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(workDir, "CLAUDE.md"))
	if string(got) != "original claude" {
		t.Fatalf("expected offline rollback to restore CLAUDE.md, got %q", string(got))
	}
}

func TestSafeJoinRejectsSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".agents")); err != nil {
		t.Fatal(err)
	}
	if _, err := safeJoin(root, ".agents/skills/foo/SKILL.md"); err == nil {
		t.Fatal("symlink escape accepted")
	}
}

func TestScorecardReadsNativeTokenCountsAndPreservesUnknown(t *testing.T) {
	var prov artifactProvenance
	if err := json.Unmarshal([]byte(`{"compare":[{"baseline":{"input_tokens":100,"output_tokens":20},"candidate":{"input_tokens":80,"output_tokens":10}}]}`), &prov); err != nil {
		t.Fatal(err)
	}
	delta, ok := computeTokenDelta(prov)
	if !ok || delta != -30 {
		t.Fatalf("native token delta = %v, %v", delta, ok)
	}
	prov.Compare[0].Candidate.InputTokens = nil
	if _, ok := computeTokenDelta(prov); ok {
		t.Fatal("missing token usage was treated as known")
	}
}

func TestLocalBaselineDoesNotFollowSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "private.txt")
	if err := os.WriteFile(secret, []byte("private fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if files, err := readLocalBaseline(root, "codex"); err == nil || files != nil {
		t.Fatal("baseline followed a symlink", err)
	}
}
