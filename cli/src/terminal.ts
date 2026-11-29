import { confirm, input, password, select } from "@inquirer/prompts";
import { createPrompt, isDownKey, isEnterKey, isTabKey, isUpKey, useKeypress, useState } from "@inquirer/core";
import { chmod, mkdtemp, open, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { completeFiles } from "./completion";
import { applyCompletion, tokenize, type CommandResult, type CommandRuntime, type Completion } from "@floatlab/client";

export const format = (result: CommandResult): string => {
  if (result.kind === "binary") return new TextDecoder().decode(result.data);
  if (result.kind === "exec") return result.stdout + result.stderr;
  if (result.kind === "text") return result.text;
  if (result.kind === "error") return result.message;
  if (result.kind === "operation") return result.text ?? `${result.action}: ${result.state ?? "accepted"}`;
  if (result.kind === "logs") return result.lines.map((line) => `${line.ts} ${line.stream} ${line.msg}`).join("\n");
  const widths = result.columns.map((column, index) => Math.max(column.length, ...result.rows.map((row) => (row[index] ?? "").length)));
  const row = (values: string[]) => values.map((value, index) => value.padEnd(widths[index]!)).join("  ");
  return [row(result.columns), row(widths.map((width) => "-".repeat(width))), ...result.rows.map(row)].join("\n");
};

async function page(content: string): Promise<boolean> {
  try {
    const process = Bun.spawn(["less", "-R"], { stdin: "pipe", stdout: "inherit", stderr: "inherit" });
    await process.stdin.write(content); await process.stdin.end(); return (await process.exited) === 0;
  } catch { return false; }
}

export function composeEditor() {
  let temporary: { directory: string; file: string } | undefined;
  return {
    async edit(initial: string): Promise<string | undefined> {
      temporary ??= { directory: await mkdtemp(join(tmpdir(), "floatlab-")), file: "" }; temporary.file ||= join(temporary.directory, "compose.yaml");
      await writeFile(temporary.file, initial, { mode: 0o600 }); await chmod(temporary.file, 0o600);
      const editor = tokenize(process.env.VISUAL || process.env.EDITOR || "vi");
      const child = Bun.spawn([...editor, temporary.file], { stdin: "inherit", stdout: "inherit", stderr: "inherit" });
      return await child.exited === 0 ? readFile(temporary.file, "utf8") : undefined;
    },
    async cleanup() { if (temporary) await rm(temporary.directory, { recursive: true, force: true }); temporary = undefined; },
  };
}

export function terminalRuntime(interactive: boolean, signal?: AbortSignal): CommandRuntime {
  const editor = composeEditor();
  return {
    interactive,
    cli: true,
    completeFiles,
    signal,
    async writeChunk(chunk) { process.stdout.write(chunk); },
    confirm: (message) => confirm({ message, default: false }),
    ask: (message) => input({ message }),
    choose: (message, choices) => select({ message, choices: choices.map((choice) => ({ name: `${choice.value}${choice.description ? ` — ${choice.description}` : ""}`, value: choice.value })) }),
    readCompose: (path) => readFile(path, "utf8"),
    readBody: (path) => readFile(path),
    async readArchive(path) {
      const file = Bun.file(path);
      if (!await file.exists()) throw new Error(`Archive file not found: ${path}`);
      return file;
    },
    async writeArchive(path, stream) {
      const file = await open(path, "wx", 0o600);
      const reader = stream.getReader();
      try {
        while (true) {
          const chunk = await reader.read();
          if (chunk.done) break;
          await file.writeFile(chunk.value);
        }
        await file.sync();
        await file.close();
      } catch (error) {
        await reader.cancel().catch(() => undefined);
        await file.close().catch(() => undefined);
        await rm(path, { force: true });
        throw error;
      } finally { reader.releaseLock(); }
    },
    editCompose: editor.edit,
    cleanupCompose: editor.cleanup,
    async present(result) {
      if (result.kind === "binary") { process.stdout.write(result.data); return; }
      if (result.kind === "exec") { process.stdout.write(result.stdout); process.stderr.write(result.stderr); return; }
      if (result.kind === "text" && !result.text) return;
      const output = format(result);
      if (interactive && (result.kind === "logs" || result.kind === "table")) {
        if (!await page(output)) console.warn("less is unavailable; printing output.");
        else return;
      }
      (result.kind === "error" ? console.error : console.log)(output);
    },
  };
}

type CommandInputConfig = { complete(value: string): Promise<Completion[]>; history: string[] };
const commandPrompt = createPrompt<string, CommandInputConfig>((config, done) => {
  const [value, setValue] = useState(""); const [choices, setChoices] = useState<Completion[]>([]); const [selected, setSelected] = useState(0); const [historyIndex, setHistoryIndex] = useState(config.history.length);
  useKeypress(async (key, rl) => {
    const next = rl.line;
    const replaceLine = (line: string) => { rl.clearLine(0); rl.write(line); setValue(line); };
    if (isEnterKey(key)) { done(value.trim()); return; }
    if (isUpKey(key)) { if (choices.length) setSelected((selected + choices.length - 1) % choices.length); else { const index = Math.max(0, historyIndex - 1); setHistoryIndex(index); replaceLine(config.history[index] ?? ""); } return; }
    if (isDownKey(key)) { if (choices.length) setSelected((selected + 1) % choices.length); else { const index = Math.min(config.history.length, historyIndex + 1); setHistoryIndex(index); replaceLine(config.history[index] ?? ""); } return; }
    if (isTabKey(key) && choices[selected]) {
      const choice = choices[selected]!;
      const completed = applyCompletion(value, choice);
      replaceLine(completed); setChoices(await config.complete(completed)); setSelected(0); return;
    }
    setValue(next); const matches = await config.complete(next); setChoices(matches); setSelected(0);
  });
  const suggestion = choices.slice(0, 6).map((choice, index) => `${index === selected ? ">" : " "} ${choice.value}${choice.description ? ` — ${choice.description}` : ""}`).join("\n");
  return [`? lab ${value}`, suggestion || undefined];
});

export async function commandInput(complete: (value: string) => Promise<Completion[]>, history: string[], context?: Parameters<typeof commandPrompt>[1]): Promise<string | undefined> {
  const value = await commandPrompt({ complete, history }, context); return value || undefined;
}

export async function credentials(): Promise<{ username: string; password: string }> {
  return { username: await input({ message: "Username" }), password: await password({ message: "Password", mask: "*" }) };
}
