import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import type { Agent } from "./core.ts";

async function tmux(args: readonly string[]): Promise<number> {
	const child = spawn("tmux", args, { stdio: "ignore" });
	const closed: unknown[] = await once(child, "close");
	const [code] = closed;
	return typeof code === "number" ? code : -1;
}

async function mustTmux(args: readonly string[]): Promise<void> {
	const code = await tmux(args);
	if (code !== 0) {
		throw new Error(`tmux ${args.slice(0, 4).join(" ")}: exit ${code}`);
	}
}

/** Each transcript's socket: short enough for the kernel's limit on a socket path. */
export function socketPath(dir: string, file: string): string {
	return path.join(dir, `${createHash("sha256").update(file).digest("hex").slice(0, 32)}.sock`);
}

/** A tmux-safe session name that tau lists as a subagent. */
export function tmuxName(label: string, suffix: string): string {
	const slug =
		label
			.toLowerCase()
			.replaceAll(/[^a-z0-9_-]+/gu, "-")
			.replaceAll(/^-+|-+$/gu, "") || "agent";
	return `sa-${slug}-${suffix}`;
}

export type LaunchParams = { readonly agent: Agent; readonly parentFile: string; readonly effortChain: string };

/** The tmux arguments that start an agent, or start it again from its transcript. They carry no credential. */
export function launchArgs({ agent, parentFile, effortChain }: LaunchParams): string[] {
	const { launch } = agent;
	const pi = ["pi", "--session", agent.file, "--no-approve", "--name", agent.label, "--model", launch.model];
	const tools = launch.tools === null ? [] : ["--tools", launch.tools];
	const skills = launch.skills.flatMap((s) => ["--skill", s]);
	const prompt = launch.systemPrompt === null ? [] : ["--append-system-prompt", launch.systemPrompt];
	const env = [`TAU_PARENT_SESSION=${parentFile}`, `TAU_EFFORT_FROM=${launch.effort ? effortChain : ""}`].flatMap((e) => ["-e", e]);
	return ["new-session", "-d", "-s", agent.tmuxSession, "-c", agent.cwd, ...env, "--", ...pi, ...tools, ...skills, ...prompt];
}

export async function hasTmuxSession(name: string): Promise<boolean> {
	return (await tmux(["has-session", "-t", `=${name}`])) === 0;
}

export async function killTmuxSession(name: string): Promise<void> {
	if (await hasTmuxSession(name)) {
		await mustTmux(["kill-session", "-t", `=${name}`]);
	}
}

/** Where a subagent keeps its transcript. */
export function agentFile(dir: string, tmuxSession: string): string {
	return path.join(dir, `${tmuxSession}.jsonl`);
}

/** Start the agent in a fresh tmux session, ending any it still has. */
export async function startAgent(params: LaunchParams): Promise<void> {
	await fs.mkdir(path.dirname(params.agent.file), { recursive: true });
	await killTmuxSession(params.agent.tmuxSession);
	await mustTmux(launchArgs(params));
}
