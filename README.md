# CATENA

**Open-Source Agent Data Flywheel Platform**

Turn real agent failures into reviewed regression cases, compare harness changes in isolated experiments, and deliver approved versions with a baseline to roll back to.

**Observe → Analyze → Curate → Optimize → Evaluate → Review → Deliver → Observe**

- **Connections** connects the existing target Agent whose execution records you want to investigate, plus the model service used by CATENA's analysis Agents.
- **Agent Studio** creates the analysis Agent that performs investigations and proposes improvements. Choose a connected target Agent when starting an investigation.
- **Reports** identifies the analysis Agent and target Agent alongside findings, proposed changes and evaluation results.


1. Register an Agent and send OTLP traces using its connection key.
2. Investigate failures with the DSH Brain. Each finding links to inspected Trace/Span evidence and records uncertainty.
3. Pair the source trace with an operator-registered Harbor reproduction. Confirm expected behavior and freeze it alongside a distinct validation case.
4. Enter the DSH baseline persona and start an experiment. The improvement agent proposes a change to the DSH SystemPrompt plugin configuration. Harbor runs the frozen baseline and candidate on both cases and preserves verifier results and artifacts.
5. Review the scorecard. Adopt or reject the candidate. Export the approved configuration or its baseline, then apply it through your own deployment process.

Go and PostgreSQL own authorization, versions, audit records and leased jobs. The Collector, Kafka and ClickHouse handle OTLP storage and querying. The Python Engine coordinates OMA analysis and optimization in OpenSandbox and runs independent Harbor evaluations. DSH executes the target harness composition in disposable Harbor task containers.

[Deployment and migration](deploy/catena-mvp1/README.md) · [Workflow and API](SPEC.md) · [Development](CONTRIBUTING.md) · [Trace capture](tap/README.md) · [Acceptance](docs/ACCEPTANCE.md)

Apache-2.0. See [LICENSE](LICENSE.md) and [NOTICE](NOTICE).


The resident Brain Worker runs DSH outside tool sandboxes. PostgreSQL owns
Session/Turn claims, independent execution fencing and native Context checkpoints.
Start the complete stack using the evaluation Compose overlay. The minimal
automated entry point is `POST /v1/flywheels`. See [the API](SPEC.md),
[architecture](docs/ARCHITECTURE.md) and [deployment](deploy/catena-mvp1/README.md).
