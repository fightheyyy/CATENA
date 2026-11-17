# OpenFlywheel

**Open-Source Agent Data Flywheel Platform**

Turn real agent failures into reviewed regression cases, compare harness changes in isolated experiments, and deliver approved versions with a baseline to roll back to.

**Observe → Analyze → Curate → Optimize → Evaluate → Review → Deliver → Observe**

1. Register an Agent and send OTLP traces using its connection key.
2. Investigate failures with the OMA Brain. Each finding links to inspected Trace/Span evidence and records uncertainty.
3. Pair the source trace with an operator-registered Harbor reproduction. Confirm expected behavior and freeze it alongside a distinct validation case.
4. Enter the DSH baseline persona and start an experiment. The improvement agent proposes a change to the DSH SystemPrompt plugin configuration. Harbor runs the frozen baseline and candidate on both cases and preserves verifier results and artifacts.
5. Review the scorecard. Adopt or reject the candidate. Export the approved configuration or its baseline, then apply it through your own deployment process.

Go and PostgreSQL own authorization, versions, audit records and leased jobs. The Collector, Kafka and ClickHouse handle OTLP storage and querying. The Python Engine coordinates OMA analysis and optimization in OpenSandbox and runs independent Harbor evaluations. DSH executes the target harness composition in disposable Harbor task containers.

[Deployment and migration](deploy/catena-mvp1/README.md) · [Workflow and API](SPEC.md) · [Development](CONTRIBUTING.md) · [Trace capture](tap/README.md) · [Acceptance](docs/ACCEPTANCE.md)

Apache-2.0. See [LICENSE](LICENSE.md) and [NOTICE](NOTICE).
