import { expect, test } from "bun:test";
import { mkdtemp, readFile, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { terminalRuntime } from "../src/terminal";

test("archive file adapter streams private files without overwriting existing data", async () => {
  const directory = await mkdtemp(join(tmpdir(), "floatlab-archive-"));
  const path = join(directory, "stack.tar.gz");
  const runtime = terminalRuntime(false);
  try {
    const bytes = new Uint8Array([0, 255, 1, 2]);
    const stream = () => new ReadableStream<Uint8Array>({ start(controller) { controller.enqueue(bytes.subarray(0, 2)); controller.enqueue(bytes.subarray(2)); controller.close(); } });
    await runtime.writeArchive!(path, stream());
    expect(new Uint8Array(await readFile(path))).toEqual(bytes);
    expect((await stat(path)).mode & 0o777).toBe(0o600);
    expect(new Uint8Array(await (await runtime.readArchive!(path)).arrayBuffer())).toEqual(bytes);
    await expect(runtime.writeArchive!(path, stream())).rejects.toThrow();
    expect(new Uint8Array(await readFile(path))).toEqual(bytes);
    await expect(runtime.readArchive!(join(directory, "missing"))).rejects.toThrow("not found");
  } finally { await rm(directory, { recursive: true, force: true }); }
});

test("failed archive downloads remove only their partial output", async () => {
  const directory = await mkdtemp(join(tmpdir(), "floatlab-archive-"));
  const path = join(directory, "stack.tar.zst");
  const existing = join(directory, "existing");
  await writeFile(existing, "keep");
  try {
    let reads = 0;
    const stream = new ReadableStream<Uint8Array>({ pull(controller) { if (reads++ === 0) controller.enqueue(new Uint8Array([1])); else controller.error(new Error("disconnected")); } });
    await expect(terminalRuntime(false).writeArchive!(path, stream)).rejects.toThrow("disconnected");
    await expect(stat(path)).rejects.toThrow();
    expect(await readFile(existing, "utf8")).toBe("keep");
  } finally { await rm(directory, { recursive: true, force: true }); }
});
