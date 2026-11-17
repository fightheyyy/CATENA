import { expect, test } from "bun:test";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { capture, restore } from "../checkpoint.ts";

test("copies native JSONL across sandboxes and rejects a different session's log", async () => {
  const root = await mkdtemp(join(tmpdir(), "oma-checkpoint-test-"));
  try {
    const id = "session-1";
    const path = "--workspace--/session-1/session.v4.jsonl";
    const original = join(root, "first", path);
    const data = '{"type":"session","id":"session-1"}\n';
    await mkdir(dirname(original), { recursive: true });
    await writeFile(original, data);
    const checkpoint = await capture(join(root, "first"), id, "turn-token");
    await expect(restore(join(root, "second"), "session-2", checkpoint)).rejects.toThrow("checkpoint path");
    await expect(restore(join(root, "second"), id, { ...checkpoint, path: "../../escape.jsonl" })).rejects.toThrow("checkpoint path");
    await restore(join(root, "second"), id, checkpoint);
    expect(await readFile(join(root, "second", path), "utf8")).toBe(data);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
