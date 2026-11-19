package control

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func decodeTestJSON(
	t *testing.T,
	client *http.Client,
	method string,
	target string,
	body io.Reader,
	destination any,
) {
	t.Helper()
	request, _ := http.NewRequest(method, target, body)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		responseBody, _ := io.ReadAll(response.Body)
		t.Fatalf("%s %s returned %d: %s", method, target, response.StatusCode, responseBody)
	}
	if err := json.NewDecoder(response.Body).Decode(destination); err != nil {
		t.Fatal(err)
	}
}

func bearerRequest(
	t *testing.T,
	method string,
	target string,
	token string,
	body io.Reader,
) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestSystemStatusExposesHarnessTelemetry(t *testing.T) {
	server := &HTTPServer{
		store:   NewMemoryStore(),
		sandbox: SandboxConfig{Token: "test-resident-brain-token-32-chars-minimum"},
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/system/status", nil)
	rec := httptest.NewRecorder()
	server.systemStatus(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Status  string `json:"status"`
		Harness struct {
			Mode          string         `json:"mode"`
			SandboxPolicy string         `json:"sandbox_policy"`
			BrainTurns    BrainTurnStats `json:"brain_turns"`
		} `json:"harness"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Status != "ready" || payload.Harness.Mode != "managed_resident_brain" || payload.Harness.SandboxPolicy != "lazy_turn_local_no_egress" {
		t.Fatalf("unexpected system status payload: %+v", payload)
	}
}
