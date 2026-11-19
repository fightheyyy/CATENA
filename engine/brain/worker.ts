import { runTurn, type TurnRequest } from "./runtime.ts";

const origin = process.env.OPENFLYWHEEL_CONTROL_URL!;
const token = process.env.OPENFLYWHEEL_BRAIN_TOKEN!;
const capacity = Number(process.env.OPENFLYWHEEL_BRAIN_CAPACITY ?? "4");
const worker = process.env.OPENFLYWHEEL_BRAIN_ID ?? "brain-" + crypto.randomUUID();
if (!origin || !token || token.length < 32 || !Number.isInteger(capacity) || capacity < 1 || capacity > 32)
  throw new Error("Configure control URL, Brain token and capacity (1..32)");
const headers = { authorization: "Bearer " + token, "content-type": "application/json" };
const active = new Set<Promise<void>>();
let draining = false;
const shutdown = () => { draining = true; };
process.on("SIGTERM", shutdown);
process.on("SIGINT", shutdown);
async function post(path: string, body: object) {
  return fetch(origin + "/internal/brain/" + path, {
    method: "POST", redirect: "error", headers, body: JSON.stringify(body),
    signal: AbortSignal.timeout(10000),
  });
}
interface Lease { turn_id: string; worker_id: string; fence: number }
async function execute(lease: Lease, request: TurnRequest) {
  const abort = new AbortController();
  let heartbeat = Promise.resolve();
  const timer = setInterval(() => {
    heartbeat = heartbeat.then(async () => {
      try {
        const response = await post("heartbeat", lease);
        if (!response.ok) abort.abort();
      } catch { abort.abort(); }
    });
  }, 3000);
  const deadline = setTimeout(() => abort.abort(), request.timeout * 1000);
  try {
    const result = await runTurn(request, abort.signal);
    abort.signal.throwIfAborted();
    const response = await post("complete", { lease, result });
    if (!response.ok) throw new Error("Completion rejected");
  } catch (error) {
    console.error("Brain turn failed", lease.turn_id, lease.fence, error instanceof Error ? error.message : "execution error");
    if (!abort.signal.aborted) await post("complete", { lease, failed: true }).catch(() => {});
  } finally {
    clearInterval(timer);
    clearTimeout(deadline);
    await heartbeat;
  }
}
console.log("Brain worker ready", worker, capacity);
while (!draining) {
  try {
    if (active.size < capacity) {
      const response = await post("claim", { worker_id: worker });
      if (response.status === 200) {
        const { lease, request } = await response.json();
        const task = execute(lease, request);
        active.add(task);
        task.finally(() => active.delete(task));
        continue;
      }
      if (response.status !== 204 && response.status !== 409) throw new Error("Claim unavailable");
    }
  } catch { console.error("Brain claim temporarily unavailable"); }
  await Bun.sleep(250);
}
await Promise.allSettled(active);
console.log("Brain worker drained", worker);
