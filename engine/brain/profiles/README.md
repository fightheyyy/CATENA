# Shared Agent definitions

Each JSON document defines one shared workflow Agent's system instructions,
Skills, tools and output schema. Provider model and credentials are selected
from the authenticated tenant's connection. Session Context is restored by
owner and session identity. Rebuild the Brain image after editing definitions.

The published MIT-licensed DSH packages own Agent Loop, native Session storage,
Skill registry and Skill invocation. Superduck OMA's capacity/claim/session
boundaries informed the worker design. The runtime imports no OMA source.

To enable isolated execution for an operator-trusted definition, add a tool
named `shell` with an object input schema containing the required string
`command`. Configure `OPEN_SANDBOX_DOMAIN`, `OPEN_SANDBOX_API_KEY` and optionally
`OPEN_SANDBOX_PROTOCOL` and `OPENFLYWHEEL_TOOL_IMAGE` on the Brain Worker.
The official OpenSandbox SDK creates the sandbox at the first shell call,
reuses it within the turn and destroys it at the end. Sandboxes deny external
network access. Model credentials stay in Go.
