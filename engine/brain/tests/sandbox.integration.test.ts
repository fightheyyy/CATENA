import { expect, test } from "bun:test";
import { ToolSandbox } from "../sandbox.ts";

test.skipIf(process.env.OPENFLYWHEEL_TEST_SANDBOX !== "1")(
  "real OpenSandbox lazily executes commands and reuses its turn-local filesystem",
  async () => {
    const sandbox = new ToolSandbox();
    try {
      const first = JSON.parse(await sandbox.execute(
        "printf flywheel-tool-ok > /tmp/openflywheel-proof; cat /tmp/openflywheel-proof",
        AbortSignal.timeout(180000),
      ));
      expect(first.exit_code).toBe(0);
      expect(first.output).toBe("flywheel-tool-ok");
      const second = JSON.parse(await sandbox.execute("cat /tmp/openflywheel-proof", AbortSignal.timeout(120000)));
      expect(second.output).toBe("flywheel-tool-ok");
    } finally {
      await sandbox.close();
    }
  }, 240000,
);
