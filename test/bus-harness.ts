import { execFileSync, spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import * as fs from "node:fs";
import * as path from "node:path";
import type { TestContext } from "node:test";
import { setInterval as every } from "node:timers/promises";
import { SessionManager } from "@earendil-works/pi-coding-agent";
import { recordOf } from "../pi-config/agent/extensions/bus/core.ts";
import type { BusRecord, Entry } from "../pi-config/agent/extensions/bus/core.ts";

const REPO = path.resolve(import.meta.dirname, "..");
const HOST = { path: process.env["PATH"] ?? "", isKeeping: process.env["KEEP_BUS_E2E"] !== undefined };

export const HAS_TOOLS = ["pi", "tmux"].every((bin) => spawnSync("which", [bin]).status === 0);

/**
 * A container's worth of Pi for one test: its own tmux server, HOME and Pi agent directory, with the bus,
 * the efforts extension it imports, and a puppet model that does what each prompt's `>>` lines say.
 */
export class Harness {
	readonly root = fs.mkdtempSync("/tmp/bus-");
	readonly server = `bus-${randomUUID().slice(0, 8)}`;
	readonly agentDir = path.join(this.root, "agent");
	readonly home = path.join(this.root, "home");
	readonly work = path.join(this.root, "work");

	constructor(t: TestContext) {
		for (const dir of [this.home, this.work, path.join(this.agentDir, "extensions")]) {
			fs.mkdirSync(dir, { recursive: true });
		}
		for (const ext of ["bus", "efforts"]) {
			fs.symlinkSync(path.join(REPO, "pi-config/agent/extensions", ext), path.join(this.agentDir, "extensions", ext));
		}
		fs.symlinkSync(path.join(REPO, "test/bus-puppet.ts"), path.join(this.agentDir, "extensions/bus-puppet.ts"));
		t.after(() => {
			this.stop();
			if (!HOST.isKeeping) {
				fs.rmSync(this.root, { recursive: true, force: true });
			}
		});
	}

	private env(): NodeJS.ProcessEnv {
		return { PATH: HOST.path, HOME: this.home, PI_CODING_AGENT_DIR: this.agentDir, PI_OFFLINE: "1", TERM: "xterm-256color", LANG: "en_US.UTF-8" };
	}

	tmux(...args: readonly string[]): string {
		return execFileSync("tmux", ["-L", this.server, "-f", "/dev/null", ...args], { env: this.env(), encoding: "utf8" });
	}

	hasSession(name: string): boolean {
		return spawnSync("tmux", ["-L", this.server, "has-session", "-t", `=${name}`], { env: this.env() }).status === 0;
	}

	sessions(): string[] {
		const out = spawnSync("tmux", ["-L", this.server, "list-sessions", "-F", "#S"], { env: this.env(), encoding: "utf8" });
		return out.status === 0 ? out.stdout.trim().split("\n") : [];
	}

	transcript(name: string): string {
		return path.join(this.root, `${name}.jsonl`);
	}

	/** Start Pi on the transcript `name` in a tmux session of that name, with a first prompt or none. */
	pi(name: string, prompt: string | null): void {
		const piArgs = ["pi", "--session", this.transcript(name), "--model", "puppet/puppet", ...(prompt === null ? [] : [prompt])];
		this.tmux("new-session", "-d", "-s", name, "-x", "160", "-y", "50", "-c", this.work, "--", ...piArgs);
	}

	stop(): void {
		spawnSync("tmux", ["-L", this.server, "kill-server"], { env: this.env() });
	}

	/** End every process, and the files that do not outlive the container, as `tau restart` does. */
	restartContainer(): void {
		this.stop();
		fs.rmSync(path.join(this.home, ".cache"), { recursive: true, force: true });
	}

	sockets(): string[] {
		const dir = path.join(this.home, ".cache/tau-bus");
		return fs.existsSync(dir) ? fs.readdirSync(dir) : [];
	}

	subagentFiles(): string[] {
		const dir = path.join(this.agentDir, "subagents");
		return fs.existsSync(dir) ? fs.readdirSync(dir).map((f) => path.join(dir, f)) : [];
	}
}

export function entries(file: string): Entry[] {
	return fs.existsSync(file) ? SessionManager.open(file).getBranch() : [];
}

export function records(file: string): BusRecord[] {
	return entries(file).flatMap((e) => recordOf(e) ?? []);
}

export type Told = Extract<BusRecord, { kind: "told" }>;

export function told(file: string): Told[] {
	return records(file).filter((r): r is Told => r.kind === "told");
}

export function customTexts(file: string): string[] {
	return entries(file).flatMap((e) => (e.type === "custom_message" && typeof e.content === "string" ? [e.content] : []));
}

export function assistantTexts(file: string): string[] {
	return entries(file).flatMap((e) =>
		e.type === "message" && e.message.role === "assistant" ? e.message.content.flatMap((c) => (c.type === "text" ? [c.text] : [])) : [],
	);
}

export function isRunningTool(file: string): boolean {
	const last = entries(file).findLast((e) => e.type === "message");
	return last?.type === "message" && last.message.role === "assistant" && last.message.content.some((c) => c.type === "toolCall");
}

export function timeOf(file: string, kind: BusRecord["kind"]): number {
	const entry = entries(file).find((e) => recordOf(e)?.kind === kind);
	return entry ? Date.parse(entry.timestamp) : Number.NaN;
}

/** Poll a condition across processes until it holds, for up to 30 seconds. */
export async function until<T>(what: string, probe: () => T | undefined | false): Promise<T> {
	for await (const deadline of every(200, Date.now() + 30_000)) {
		const value = probe();
		if (value !== undefined && value !== false) {
			return value;
		}
		if (Date.now() > deadline) {
			break;
		}
	}
	throw new Error(`timed out waiting for ${what}`);
}

export type SpawnPromptParams = { readonly task: string; readonly persistent?: boolean; readonly next?: string };

/** A first prompt that spawns a subagent called child on a task, then follows `next`, or ends the turn. */
export function spawnPrompt({ task, persistent = false, next = ">> say spawned" }: SpawnPromptParams): string {
	return `>> tool agent_spawn ${JSON.stringify({ label: "child", task, persistent })}\n${next}`;
}
