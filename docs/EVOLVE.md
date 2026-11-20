# From a failure to a reviewed agent configuration

OpenFlywheel makes an instruction change measurable: capture a command failure, confirm a reproduction, search candidates on training evidence, then compare the frozen candidate with its baseline in fresh Harbor containers.

## Run it locally

1. Follow the [deployment guide](../deploy/catena-mvp1/README.md), including the evaluation overlay. Keep the workspace path identical on host and Engine for Harbor bind mounts. Give the Engine user write access to that workspace. Configure your model under Connections in the console.
2. Build the CLI from the repository root:

   ```sh
   go -C backend build -o ../.local/openflywheel-cli ./cmd/openflywheel-cli
   export PATH="$PWD/.local:$PATH"
   ```

3. Create an Agent connection key and a personal API token in the console. With Python 3.9+, Node 22+, and the target CLI installed, run from this checkout:

   ```sh
   openflywheel-cli init --install --target all \
     --url http://127.0.0.1:5570 \
     --token "$OPENFLYWHEEL_API_KEY" --pat "$OPENFLYWHEEL_API_TOKEN"
   ```

   Use `--target codex` or `--target claude` for one runtime. Use `--dry-run` to preview. The source checkout supplies the already-built Codex plugin and the dependency-free Python Tap. Keep the checkout available after installation. Existing Claude hook groups are preserved. Restart the target CLI.

4. Inspect evidence and review the proposed Case:

   ```sh
   openflywheel-cli signals
   openflywheel-cli pull <signal-id>
   openflywheel-cli draft-case <signal-id> --harness codex
   openflywheel-cli evolve <signal-id> --dir /path/to/repo \
     --strategy gepa-pareto --rounds 3 --wait
   ```

   Automatic drafting currently covers missing-ripgrep failures. Other signals require operator-authored Harbor Cases. For an existing confirmed Case pair, use the documented `/v1/signals/{id}/evolve` API with `train_case_id`, `validation_case_id`, and optional `regression_case_ids`. Never replay arbitrary commands from a Trace on your host. Review Dockerfile, task instructions, and verifier before confirming. `--yes` skips the interactive confirmation and should only be used after review.

5. Inspect the independent comparison. Adopt in the console, then apply with the CLI; alternatively `--adopt --reason` records your explicit decision:

   ```sh
   openflywheel-cli apply <improvement-job-id> --dir /path/to/repo \
     --adopt --reason "Reviewed independent comparison and token tradeoff"
   openflywheel-cli rollback --dir /path/to/repo
   ```

   `--pr` creates and pushes a branch, then opens a PR through `gh`; it needs a Git remote and authenticated GitHub CLI. Clear pre-existing staged changes first. Apply saves recovery metadata before changing files. Rollback uses the exact local pre-apply contents when available. A second apply is refused until the active version is rolled back. Keep `.openflywheel/` recovery metadata out of Git.

## What the results mean

- A valid trial means the runtime and verifier executed; a reward of zero still means the task failed its checks.
- Zero regressions means no measured reward decreased on the finite confirmed suite. Inspect absolute pass counts too: two failing versions are not a repaired bug.
- Train, independent validation, and historical Cases have distinct frozen task digests. Historical Cases are selected for the same owner and harness, capped at 14. A small suite cannot establish general reliability.
- The GEPA-inspired Pareto archive compares only candidates explored during the run. Quality improvement may cost more tokens. Unknown usage and dollar cost must remain unknown.
- Candidate selection uses training probes. Independent comparisons happen after the candidate is frozen; validation contents and rewards are withheld from the optimizer.
- `REGRESSED` means a matching Signal was seen again after adoption or resolution. It is not a statistical causal attribution, and the current implementation can mark recurrence before an operator actually installs a delivered version.
- The server refuses Adopt and candidate delivery when training fails or any comparison reward regresses. Rejection remains available.
- Adoption is an explicit operator decision. The web console cannot write files on another machine: local application needs the CLI.
- Hooks collect evidence. Executable Hook evolution and outbound notification integrations are outside this release.

## Native runtime differences

Codex uses a dedicated Responses provider configuration inside the evaluation container. Its API key is supplied through the process environment.

Claude Code uses the Anthropic Messages protocol. An OpenAI-compatible `/responses` gateway alone is insufficient: the gateway must also support `/v1/messages`, or use an Anthropic-compatible provider. The adapter uses streaming output so command results are retained, and counts final reported input/output usage without summing it twice. This includes reported cache input tokens.

Claude Code ships a bundled ripgrep. The missing-tool Case disables that built-in preference with `USE_BUILTIN_RIPGREP=0`, following [Claude Code troubleshooting](https://code.claude.com/docs/en/troubleshooting). A runtime that supplies another search implementation may still pass the baseline; that is not evidence of a fix. Always examine native command observations alongside verifier scores.

## Release acceptance

The dated [acceptance record](./evidence/evolve-release-20261121.json) separates the full Codex workflow from additional native CLI smoke tests. Its reproduction is controlled: a deliberately unconditional `rg --files` baseline is evaluated in a minimal workspace. It is an engineering acceptance exercise, not a production success-rate benchmark.

Raw model output, local credentials, and full native trial artifacts stay outside Git under `.local/evolve-release/`. Public evidence contains case hashes, measured results, and verification outcomes without provider keys or personal historical transcripts.

## Execution boundary

The evaluation overlay grants Docker access to a trusted self-hosted Engine. Keep Engine authentication, the Brain token, the Docker socket, and private model gateways off the public internet. Case confirmation authorizes operator-reviewed build and verifier code. Publishing this repository does not deploy an anonymous execution service.
