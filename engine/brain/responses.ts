import { LlmAdapter, ToolCallId, attributionHeaders, type GenerateOptions, type RequestMessage, type StreamChunk } from "@deepseek-ai/dsh-llm";

export function textOf(message: RequestMessage): string {
  return message.content.filter(block => block.type === "text").map(block => block.text).join("\n");
}

export class Responses extends LlmAdapter {
  inputTokens = 0;
  outputTokens = 0;

  constructor(
    private readonly request: { gateway: string; token: string },
    private readonly allowed: ReadonlySet<string>,
  ) {
    super();
  }

  async resolveModel(provider: string, model: string) {
    return { provider, id: model, name: model };
  }

  async *stream(call: GenerateOptions): AsyncIterable<StreamChunk> {
    const input: object[] = [];
    for (const message of call.messages) {
      const text = textOf(message);
      if (message.role === "tool") {
        input.push({ type: "function_call_output", call_id: message.toolCallId, output: text });
        continue;
      }
      if (text) input.push({
        type: "message", role: message.role,
        content: [{ type: message.role === "assistant" ? "output_text" : "input_text", text }],
      });
      if (message.role === "assistant") {
        for (const block of message.content) {
          if (block.type === "tool-call") input.push({
            type: "function_call", call_id: block.id, name: block.name, arguments: block.arguments,
          });
        }
      }
    }
    const tools = call.tools?.filter(tool => this.allowed.has(tool.name)).map(tool => ({
      type: "function", name: tool.name, description: tool.description, parameters: tool.parameters, strict: false,
    }));
    const response = await fetch(this.request.gateway + "/responses", {
      method: "POST", redirect: "error", signal: call.signal,
      headers: { ...attributionHeaders(), authorization: "Bearer " + this.request.token, "content-type": "application/json" },
      body: JSON.stringify({
        model: call.model, input, stream: false, store: false,
        max_output_tokens: call.maxTokens ?? 2048,
        ...(tools?.length ? { tools, parallel_tool_calls: false } : {}),
      }),
    });
    if (!response.ok) throw new Error("Responses gateway rejected the DSH model request (" + response.status + ")");
    const body = await response.json();
    if (body.status !== "completed" || !Array.isArray(body.output)) throw new Error("Incomplete DSH model response");

    let index = 0;
    let called = false;
    for (const item of body.output) {
      if (item.type === "function_call") {
        if (called || !tools?.some(tool => tool.name === item.name) || typeof item.arguments !== "string")
          throw new Error("Invalid DSH tool call");
        called = true;
        const id = ToolCallId(item.call_id);
        const block = { type: "tool-call" as const, id, name: item.name, arguments: item.arguments };
        yield { type: "block-start", index, blockType: block.type };
        yield { type: "tool-call-delta", index, id, name: block.name, argumentsDelta: block.arguments };
        yield { type: "block-end", index: index++, block };
      } else if (item.type === "message" && item.role === "assistant") {
        for (const part of item.content) {
          if (part.type === "refusal") throw new Error("Model refused the DSH turn");
          if (part.type !== "output_text" || !part.text) continue;
          const text = part.text;
          yield { type: "block-start", index, blockType: "text" };
          yield { type: "text-delta", index, text };
          yield { type: "block-end", index: index++, block: { type: "text", text } };
        }
      }
    }
    if (!index) throw new Error("Empty DSH model response");
    const { input_tokens: inputTokens, output_tokens: outputTokens } = body.usage ?? {};
    if (![inputTokens, outputTokens].every(value => Number.isSafeInteger(value) && value >= 0))
      throw new Error("Missing or invalid DSH model usage");
    this.inputTokens += inputTokens;
    this.outputTokens += outputTokens;
    yield { type: "usage", usage: { inputTokens, outputTokens } };
    yield { type: "finish", reason: { kind: called ? "tool-calls" : "stop" } };
  }
}
