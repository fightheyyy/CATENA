package control

import "testing"

func TestFlywheelBaselineRetainsSkillsAndRejectsUntrustedPaths(t *testing.T) {
	prompt := `{"personaPrefix":"Return the raw value."}`
	for _, files := range []map[string]string{
		{"dsh-system-prompt.json": prompt},
		{"dsh-system-prompt.json": prompt, ".agents/skills/format-output/SKILL.md": "Return raw values."},
	} {
		if !validDSHBaseline(files) {
			t.Fatal("Valid DSH configuration rejected", files)
		}
	}
	for _, files := range []map[string]string{
		{"AGENTS.md": "retired runtime"},
		{"dsh-system-prompt.json": `{"personaPrefix":"{{untrusted}}"}`},
		{"dsh-system-prompt.json": prompt, ".agents/skills/../SKILL.md": "escape"},
		{"dsh-system-prompt.json": prompt, "host/private": "unrelated"},
	} {
		if validDSHBaseline(files) {
			t.Fatal("Invalid DSH configuration accepted", files)
		}
	}
}
