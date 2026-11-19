package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestPostgresStudioDefinitionsIsolationRevisionAndSnapshot(t *testing.T) {
	store, _ := isolatedQueuePostgres(t)
	server := &HTTPServer{store: store}
	call := func(owner, method string, d AgentDefinition, status int) AgentDefinition {
		t.Helper()
		raw, _ := json.Marshal(d)
		req := httptest.NewRequest(method, "/v1/agent-definitions", bytes.NewReader(raw))
		req.SetPathValue("definition_id", d.ID)
		req = req.WithContext(context.WithValue(req.Context(), flywheelPrincipalKey{}, &User{ID: owner}))
		rec := httptest.NewRecorder()
		server.agentDefinitions(rec, req)
		if rec.Code != status {
			t.Fatalf("%s: status %d: %s", method, rec.Code, rec.Body.String())
		}
		var result AgentDefinition
		if status < 300 {
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	d := call("alice", "POST", AgentDefinition{Name: "Investigator", SystemPrompt: "first prompt", Workflow: "investigate", Tools: []string{"get_trace"}, Skills: []DefinitionSkill{{Name: "format-analysis", Content: "Check format"}}}, 201)
	if d.ID == "" || d.Revision != 1 {
		t.Fatal("identity or revision missing", d)
	}
	req := httptest.NewRequest("GET", "/", nil)
	snapshot, err := store.readAgentDefinition(req, "alice", d.ID)
	if err != nil {
		t.Fatal(err)
	}
	job := seedQueueJob(t, store)
	job.AgentDefinition = snapshot
	if err := store.UpdateAnalysisJob(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if _, err := store.readAgentDefinition(req, "bob", d.ID); err == nil {
		t.Fatal("foreign definition readable")
	}
	call("bob", "PUT", d, 409)
	updated := d
	updated.SystemPrompt = "second prompt"
	updated = call("alice", "PUT", updated, 200)
	if updated.Revision != 2 {
		t.Fatal("revision did not advance")
	}
	call("alice", "PUT", d, 409)
	stored, err := store.GetAnalysisJob(context.Background(), job.ID)
	if err != nil || !bytes.Equal(compactJSON(stored.AgentDefinition), compactJSON(snapshot)) {
		t.Fatal("job definition snapshot not retained", err)
	}
	var original AgentDefinition
	if json.Unmarshal(snapshot, &original) != nil || original.Revision != 1 || original.SystemPrompt != "first prompt" {
		t.Fatal("snapshot changed")
	}
	if !definitionAllows(snapshot, "get_trace") || definitionAllows(snapshot, "list_traces") || definitionAllows(snapshot, "shell") {
		t.Fatal("tool permissions not enforced")
	}
	updated.Skills[0].Name = "trace-analysis"
	call("alice", "PUT", updated, 400)
}
