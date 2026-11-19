import { ConnectionConfig, Sandbox } from "@alibaba-group/opensandbox";

// A turn owns its sandbox. Provision only after an approved shell invocation.
export class ToolSandbox {
  private instance?: Promise<Sandbox>;
  async execute(command: string, signal: AbortSignal) {
    signal.throwIfAborted();
    this.instance ??= Sandbox.create({
      connectionConfig: new ConnectionConfig({
        domain: process.env.OPEN_SANDBOX_DOMAIN!,
        apiKey: process.env.OPEN_SANDBOX_API_KEY!,
        protocol: process.env.OPEN_SANDBOX_PROTOCOL === "https" ? "https" : "http",
        useServerProxy: true,
        requestTimeoutSeconds: 90,
      }),
      image: process.env.OPENFLYWHEEL_TOOL_IMAGE ?? "ubuntu:24.04",
      timeoutSeconds: 900,
      signal,
      networkPolicy: { defaultAction: "deny" },
    });
    const sandbox = await this.instance;
    signal.throwIfAborted();
    let output = "";
    let truncated = false;
    const receive = (message: { text: string }) => {
      const remaining = 64 * 1024 - output.length;
      output += message.text.slice(0, remaining);
      truncated ||= message.text.length > remaining;
    };
    const result = await sandbox.commands.run(command, { timeoutSeconds: 120, workingDirectory: "/tmp" },
      { onStdout: receive, onStderr: receive, skipAccumulation: true }, signal);
    if (result.exitCode === undefined || result.exitCode === null) throw new Error("Tool outcome unknown");
    return JSON.stringify({ output, truncated, exit_code: result.exitCode });
  }
  async close() {
    if (!this.instance) return;
    const sandbox = await this.instance;
    try { await sandbox.kill(); } finally { await sandbox.close(); }
  }
}
