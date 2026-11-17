package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const engineTurnRequestSchema = "catena.analysis_request.v2"
const engineMaxResponseBytes = 2 * 1024 * 1024

var safeRuntimeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type EngineConfig struct {
	URL, Token                   string
	ProbeTimeout, RequestTimeout time.Duration
	Client                       *http.Client
}
type EngineManifest struct {
	Schema    string   `json:"schema"`
	Status    string   `json:"status"`
	Pipelines []string `json:"pipelines"`
	Detail    string   `json:"detail"`
}
type EngineClient struct {
	config EngineConfig
	base   string
}

func NewEngineClient(c EngineConfig) (*EngineClient, error) {
	if c.URL == "" {
		return nil, nil
	}
	if strings.TrimSpace(c.Token) == "" {
		return nil, errors.New("private Engine token is required")
	}
	u, e := url.Parse(c.URL)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid private Engine URL")
	}
	client := http.Client{}
	if c.Client != nil {
		client = *c.Client
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Client = &client
	if c.ProbeTimeout <= 0 {
		c.ProbeTimeout = 3 * time.Second
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = 20 * time.Minute
	}
	return &EngineClient{c, strings.TrimRight(c.URL, "/")}, nil
}
func (m *EngineClient) Probe(ctx context.Context) EngineManifest {
	out := EngineManifest{Schema: "catena.engine_manifest.v2", Status: "not_configured", Pipelines: []string{}}
	if m == nil {
		return out
	}
	ctx, c := context.WithTimeout(ctx, m.config.ProbeTimeout)
	defer c()
	status, e := m.call(ctx, "", http.MethodGet, "/v2/manifest", nil, &out)
	if e != nil || status != 200 {
		out.Status = "blocked"
	}
	return out
}
func (m *EngineClient) call(ctx context.Context, owner, method, path string, input, output any) (int, error) {
	if m == nil {
		return 0, errors.New("Engine not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, m.config.RequestTimeout)
	defer cancel()
	var body io.Reader
	if input != nil {
		raw, e := json.Marshal(input)
		if e != nil {
			return 0, e
		}
		body = bytes.NewReader(raw)
	}
	req, e := http.NewRequestWithContext(ctx, method, m.base+path, body)
	if e != nil {
		return 0, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+m.config.Token)
	req.Header.Set("X-OpenFlywheel-Owner", owner)
	r, e := m.config.Client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("%w: Engine unreachable", errAnalysisTemporary)
	}
	defer r.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(r.Body, engineMaxResponseBytes+1))
	if e != nil || len(raw) > engineMaxResponseBytes {
		return r.StatusCode, errors.New("invalid Engine response size")
	}
	if r.StatusCode == 429 || r.StatusCode >= 500 {
		return r.StatusCode, fmt.Errorf("%w: Engine HTTP %d", errAnalysisTemporary, r.StatusCode)
	}
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		return r.StatusCode, fmt.Errorf("Engine rejected HTTP %d; interrupted or invalid execution requires review", r.StatusCode)
	}
	if output != nil {
		if e = json.Unmarshal(raw, output); e != nil {
			return r.StatusCode, errors.New("invalid Engine JSON")
		}
	}
	return r.StatusCode, nil
}

func (m *EngineClient) cancelExecution(owner, id string) {
	ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
	defer c()
	_, _ = m.call(ctx, owner, http.MethodDelete, "/v2/executions/"+id, nil, nil)
}

func (m *EngineClient) execute(ctx context.Context, owner, id string, payload any, path string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, m.config.RequestTimeout)
	defer cancel()
	type receipt struct {
		RequestID string          `json:"request_id"`
		State     string          `json:"state"`
		Output    json.RawMessage `json:"output"`
	}
	var out receipt
	status, err := m.call(ctx, owner, http.MethodPost, path, payload, &out)
	for err == nil && status == 202 {
		select {
		case <-ctx.Done():
			m.cancelExecution(owner, id)
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
		status, err = m.call(ctx, owner, http.MethodGet, "/v2/executions/"+id, nil, &out)
	}
	if err != nil {
		if ctx.Err() != nil {
			m.cancelExecution(owner, id)
		}
		return nil, err
	}
	if out.RequestID != id || out.State != "completed" {
		return nil, errors.New("invalid or failed Engine receipt")
	}
	return out.Output, nil
}
