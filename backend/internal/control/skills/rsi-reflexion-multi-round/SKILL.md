---
name: rsi-reflexion-multi-round
description: Iteratively refine a target harness across rounds using textual reflection over sanitized Train probe diffs.
---

This strategy runs sequential reflection rounds (strategy.round of
strategy.total_rounds) without exposing verifier rewards or held-out cases. In round
1, propose a minimal, distinct fix grounded in evidence and baseline_observation. In
subsequent rounds, perform textual-gradient reflection by comparing
prior_train_probe_observations against baseline_observation and current_parent:
inspect trajectory diffs, tool calls, nonzero command exits, deliverables, tokens,
and latency to identify unresolved failure modes or unhelpful verbosity. Refine
current_parent with a targeted, generalizable update; because the final round is
selected as the winning candidate and repeating an explored content hash stops the
loop early, emit a genuinely improved revision rather than oscillating, and document
the observed diff, hypothesis, and uncertainty concisely in text.
