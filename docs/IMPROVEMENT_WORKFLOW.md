# Trace investigation and DSH optimization

See [the workflow and API](../SPEC.md) for the user lifecycle and [deployment](../deploy/catena-mvp1/README.md) for operator configuration.

An investigation begins with a frozen, owner-scoped Trace selection. For a single Trace, the Engine reads up to eight spans via the same bounded, lease-checked query tools available to the analysis agent, which can query further pages. The report records the actual evidence read, verified citations, hypotheses, and uncertainty.

The operator registers and fingerprints runnable Harbor tasks. The reviewer links the failed Trace to the training reproduction and confirms a distinct held-out case to freeze a dataset. Harbor reruns the pinned baseline in a fresh task. The improvement agent proposes a literal DSH SystemPrompt setting based on the baseline observations. The Engine validates the proposal, probes it once, freezes it and reruns both versions against both cases. Only Harbor verifier results enter the scorecard.

Review records adoption or rejection. Exporting an adopted version or its baseline creates a delivery event. Applying either version is an operator action.
