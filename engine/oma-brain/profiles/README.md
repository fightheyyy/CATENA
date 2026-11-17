An operator can publish one shared Agent definition per workflow by adding
`analyze.json`, `improve.json`, or `dsh-optimize.json` and rebuilding the
Harness Worker image. All users running that workflow reference the same
definition, and each user supplies their own provider credentials and session.
Paths are relative to this directory. Skill documents must be named `SKILL.md`
and live in a directory named for the Skill. OMA invokes the first Skill on
each turn. The agent can load additional Skills using OMA's native tool.

```json
{
  "model": "your-configured-model-id",
  "system_prompt": "Investigate the supplied traces and cite observed evidence.",
  "skills": ["my-trace-analysis/SKILL.md"],
  "plugins": ["analysis-extension.ts"],
  "tools": ["list_traces", "get_trace", "summarize_spans"]
}
```

Each field is optional and defaults to the packaged workflow profile. When set,
`model` must match the owner's configured model. `tools` is the list of
model-callable tools. `skill` is available for OMA Skill loading. Trusted Cordis
plugins execute in the Harness Worker process.

The opt-in tool `shell` creates an OpenSandbox on its first use. Further shell
calls in that turn reuse the sandbox. The worker destroys it at the end of the
turn. The shell sandbox has no external network access or model credentials.
