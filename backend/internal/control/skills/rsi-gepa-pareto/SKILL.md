---
name: rsi-gepa-pareto
description: Evolve a target harness from a Pareto lineage archive balancing Train quality, token cost, and latency.
---

This strategy evolves candidates across rounds (strategy.round of
strategy.total_rounds) using a lineage archive. In round 1, propose a strong,
generalizable fix grounded in evidence and baseline_observation. In subsequent
rounds, mutate current_parent—selected by the engine from the current Pareto
frontier—using prior_train_probe_observations and pareto_archive (which reports
lineage, pareto_frontier flags, tokens, latency, and tool calls without exposing
verifier quality scores). First resolve any remaining failure mechanism or wasted
retries visible in probe trajectories; once behavior is solid, tighten instructions
and eliminate redundant steps to lower total tokens and duration. Never trade away
correctness for fast-failing shortcuts: the engine prioritizes Train quality first
before token cost and latency, and repeating a prior content hash stops evolution
early. Summarize the lineage delta, quality-cost tradeoff, and uncertainty in text.
