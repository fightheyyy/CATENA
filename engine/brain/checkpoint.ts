import { mkdir, readFile, readdir, stat, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { deflateSync, inflateSync } from "node:zlib";

const format = "dsh-jsonl.v1";
const maxRaw = 8 * 1024 * 1024;
const maxPacked = 1024 * 1024;
const sessionPath = /^--[A-Za-z0-9~._-]+--\/[A-Za-z0-9][A-Za-z0-9._-]{0,127}\/session(?:\.v[1-9][0-9]*)?\.jsonl$/;

function validatePath(path: string, id: string) {
  if (!sessionPath.test(path) || path.split("/")[1] !== id) throw new Error("Invalid DSH checkpoint path");
}

export async function restore(root: string, id: string, checkpoint: Record<string, unknown>) {
  if (!Object.keys(checkpoint).length) return;
  const { path, data } = checkpoint;
  if ((checkpoint.format !== format && checkpoint.format !== "oma-dsh-jsonl.v1") || typeof path !== "string" || typeof data !== "string" ||
      data.length > Math.ceil(maxPacked / 3) * 4) throw new Error("Invalid DSH checkpoint");
  validatePath(path, id);
  const packed = Buffer.from(data, "base64");
  if (packed.length > maxPacked || packed.toString("base64") !== data) throw new Error("Invalid DSH checkpoint encoding");
  const file = join(root, path);
  await mkdir(dirname(file), { recursive: true });
  await writeFile(file, inflateSync(packed, { maxOutputLength: maxRaw }), { flag: "wx", mode: 0o600 });
}

export async function capture(root: string, id: string, token: string) {
  const files = (await readdir(root, { recursive: true })).filter(path => path.endsWith(".jsonl"));
  if (files.length !== 1) throw new Error("Native DSH session log unavailable");
  const [path] = files;
  validatePath(path, id);
  const file = join(root, path);
  if ((await stat(file)).size > maxRaw) throw new Error("DSH checkpoint exceeds log size limit");
  const raw = await readFile(file);
  if (!raw.length || raw.at(-1) !== 10 || raw.includes(token)) throw new Error("Invalid DSH session log");
  const packed = deflateSync(raw);
  if (packed.length > maxPacked) throw new Error("DSH checkpoint exceeds transport limit");
  return { format, path, data: packed.toString("base64") };
}
