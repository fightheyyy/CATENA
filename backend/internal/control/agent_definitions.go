package control

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

type DefinitionSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}
type AgentDefinition struct {
	ID           string            `json:"id"`
	Revision     int64             `json:"revision"`
	Name         string            `json:"name"`
	Description  string            `json:"description"`
	Model        string            `json:"model"`
	SystemPrompt string            `json:"system_prompt"`
	Skills       []DefinitionSkill `json:"skills"`
	Tools        []string          `json:"tools"`
	Workflow     string            `json:"workflow"`
}

var definitionSkillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func validAgentDefinition(d AgentDefinition) bool {
	if strings.TrimSpace(d.Name) == "" || len(d.Name) > 160 || len(d.Description) > 2000 || len(d.Model) > 200 ||
		strings.ContainsAny(d.Model, "\r\n") || len(d.SystemPrompt) > 16384 || len(d.Skills) > 16 || len(d.Tools) > 3 ||
		(d.Workflow != "investigate" && d.Workflow != "flywheel") {
		return false
	}
	seen := map[string]bool{}
	total := 0
	for _, skill := range d.Skills {
		if len(skill.Name) > 80 || !definitionSkillName.MatchString(skill.Name) || seen[skill.Name] || skill.Name == "trace-analysis" ||
			skill.Name == "harness-improvement" || strings.TrimSpace(skill.Content) == "" || len(skill.Content) > 32768 ||
			len(skill.Description) > 1000 {
			return false
		}
		seen[skill.Name] = true
		total += len(skill.Content)
	}
	seen = map[string]bool{}
	for _, tool := range d.Tools {
		if seen[tool] || (tool != "list_traces" && tool != "get_trace" && tool != "shell") {
			return false
		}
		seen[tool] = true
	}
	return total <= 128*1024
}
func (s *HTTPServer) agentDefinitions(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	store, ok := s.store.(*PostgresStore)
	if !ok {
		writeProblem(w, 503, "Agent Studio requires PostgreSQL")
		return
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	if r.Method == http.MethodGet {
		rows, err := store.db.QueryContext(r.Context(), "SELECT id,revision,document FROM agent_definitions WHERE owner_id=$1 ORDER BY updated_at DESC LIMIT 100", owner)
		if err != nil {
			writeProblem(w, 503, "Agent definitions unavailable")
			return
		}
		defer rows.Close()
		out := []AgentDefinition{}
		for rows.Next() {
			var id string
			var revision int64
			var raw []byte
			var d AgentDefinition
			if rows.Scan(&id, &revision, &raw) != nil || json.Unmarshal(raw, &d) != nil {
				writeProblem(w, 503, "Agent definition unreadable")
				return
			}
			d.ID, d.Revision = id, revision
			out = append(out, d)
		}
		if rows.Err() != nil {
			writeProblem(w, 503, "Agent definitions unavailable")
			return
		}
		writeJSON(w, 200, map[string]any{"agents": out})
		return
	}
	var d AgentDefinition
	if decodeJSON(w, r, &d) != nil || !validAgentDefinition(d) {
		writeProblem(w, 400, "Provide a name, supported workflow, valid Skills and allowed tools")
		return
	}
	d.Name = strings.TrimSpace(d.Name)
	if d.Skills == nil {
		d.Skills = []DefinitionSkill{}
	}
	if d.Tools == nil {
		d.Tools = []string{}
	}
	raw, _ := json.Marshal(d)
	id := r.PathValue("definition_id")
	if r.Method == http.MethodPost {
		id = newID("agent-definition")
		err := store.db.QueryRowContext(r.Context(), "INSERT INTO agent_definitions(owner_id,id,document) VALUES($1,$2,$3) RETURNING revision", owner, id, raw).Scan(&d.Revision)
		if err != nil {
			writeProblem(w, 503, "Agent definition could not be saved")
			return
		}
		d.ID = id
		writeJSON(w, 201, d)
		return
	}
	if d.ID != id || d.Revision < 1 {
		writeProblem(w, 400, "Agent identity and revision required")
		return
	}
	err := store.db.QueryRowContext(r.Context(), `UPDATE agent_definitions SET document=$4,revision=revision+1,updated_at=clock_timestamp()
 WHERE owner_id=$1 AND id=$2 AND revision=$3 RETURNING revision`, owner, id, d.Revision, raw).Scan(&d.Revision)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeProblem(w, 409, "Agent unavailable or changed; reload before saving")
		} else {
			writeProblem(w, 503, "Agent definition could not be saved")
		}
		return
	}
	writeJSON(w, 200, d)
}
func (s *PostgresStore) readAgentDefinition(r *http.Request, owner, id string) (json.RawMessage, error) {
	var raw []byte
	var d AgentDefinition
	var revision int64
	err := s.db.QueryRowContext(r.Context(), "SELECT document,revision FROM agent_definitions WHERE owner_id=$1 AND id=$2", owner, id).Scan(&raw, &revision)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	d.ID, d.Revision = id, revision
	return json.Marshal(d)
}
