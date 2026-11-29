import { expect, test } from "bun:test";
import { CommandEngine, type CommandRuntime, type FloatLabApi, type StackArchiveApi } from "../src";

const runtime: CommandRuntime = { cli: true, interactive: false, confirm: async () => true, editCompose: async () => undefined, present: async () => undefined };
const base = { listStacks: async () => [{ id: "stack-id", name: "demo", state: "Idle", primary_node: "node" }] } as unknown as FloatLabApi;

test("export resolves the stack and streams the selected compression into the file adapter", async () => {
  let saved = "";
  const api = { ...base, exportStackArchive: async (id, compression) => { expect(id).toBe("stack-id"); expect(compression).toBe("zstd"); return new Response("archive"); } } satisfies FloatLabApi & Partial<StackArchiveApi>;
  const result = await new CommandEngine(api, { ...runtime, writeArchive: async (path, stream) => { expect(path).toBe("demo.tar.zst"); saved = await new Response(stream).text(); } }).dispatch("export demo --file demo.tar.zst");
  expect(result.code).toBe(0);
  expect(saved).toBe("archive");
});

test("import uploads the lazy file and reports the destination operation", async () => {
  const file = new Blob(["archive"]);
  const api = { ...base, importStackArchive: async (body, name, pool, key) => { expect(body).toBe(file); expect(name).toBe("copy"); expect(pool).toBe("lan"); expect(key).toBeTruthy(); return { operation_id: "op", stack_id: "copy-id", status: "pending" }; } } satisfies FloatLabApi & Partial<StackArchiveApi>;
  const result = await new CommandEngine(api, { ...runtime, readArchive: async () => file }).dispatch("import --file demo.tar.bz2 --name copy --network-pool lan");
  expect(result.code).toBe(0);
  expect(result.result).toMatchObject({ kind: "operation", operationId: "op" });
});

test("archive commands reject missing adapters, invalid formats and cancelled interactive imports", async () => {
  const engine = new CommandEngine(base, runtime);
  expect((await engine.dispatch("export demo --file a.tar.gz")).code).toBe(2);
  expect((await engine.dispatch("export demo --file a.tar.gz --compression zip")).code).toBe(2);
  expect((await engine.dispatch("import --file a.tar.gz")).code).toBe(2);
  let read = false;
  const api = { ...base, importStackArchive: async () => { throw new Error("unexpected mutation"); } };
  const result = await new CommandEngine(api, { ...runtime, interactive: true, confirm: async () => false, readArchive: async () => { read = true; return new Blob(); } }).dispatch("import --file a.tar.gz --name copy");
  expect(result.result).toMatchObject({ kind: "text", text: "Import cancelled." });
  expect(read).toBe(false);
});
