# OpenFlywheel architecture

Production Agent OTLP flows through authenticated Go ingress into the Collector, Kafka and ClickHouse. React queries the Go API for traces, investigations, datasets, experiments and approved versions.

PostgreSQL stores each optimization job and its lease, artifacts, reviews and delivery records. The Python Engine runs the deterministic workflow, retaining receipts and handling cancellation. A Harness Worker process runs each turn through the imported OMA Brain kernel and SessionRuntime using the shared workflow definition. The session mounts OMA's Skill provider and operator-installed Cordis plugins. OpenFlywheel supplies scoped trace and evaluation tools through its private capability gateway. When enabled, the shell tool provisions a turn-local OpenSandbox on its first call and reuses it for the rest of that turn. Native DSH JSONL session logs are encrypted in PostgreSQL and restored into the next Harness Worker process when the session resumes. Each successful job advances its session in the same transaction that records completion. The optimizer never receives the validator's configuration.

Harbor uses fresh Docker trial environments to execute pinned candidate and baseline configurations on the same tasks. DSH registers the SystemPrompt plugin through Cordis and applies the frozen persona configuration. The trusted Harbor verifier runs after the target and grades the collected artifact. Operators export an approved configuration and can restore its stored baseline.

See [the specification](../SPEC.md) and [deployment instructions](../deploy/catena-mvp1/README.md).
