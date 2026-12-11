import * as fs from "node:fs/promises";
import * as path from "node:path";
import { SessionManager } from "@earendil-works/pi-coding-agent";
import { workerTasks } from "./core.ts";
import type { WorkerTask } from "./core.ts";

function isMissing(error: unknown): boolean {
	return error instanceof Error && "code" in error && error.code === "ENOENT";
}

/** A task as the worker's transcript on disk has it, for a worker that is not answering. */
export async function transcriptTask(file: string, taskId: string): Promise<WorkerTask | null> {
	try {
		await fs.access(file);
	} catch (error) {
		if (isMissing(error)) {
			return null;
		}
		throw error;
	}
	return workerTasks(SessionManager.open(file).getBranch()).find((t) => t.received.taskId === taskId) ?? null;
}

async function namesIn(dir: string): Promise<string[]> {
	try {
		return await fs.readdir(dir);
	} catch (error) {
		if (isMissing(error)) {
			return [];
		}
		throw error;
	}
}

/** The sockets of the sessions on the bus. */
export async function socketsIn(dir: string): Promise<string[]> {
	const names = await namesIn(dir);
	return names.filter((n) => n.endsWith(".sock")).map((n) => path.join(dir, n));
}

/** How long a subagent's transcript stays after its last activity: 30 days. */
export const RETENTION_MS = 30 * 24 * 60 * 60 * 1000;

/**
 * Delete the transcripts of subagents idle for longer than RETENTION_MS, and return their names. Pi writes
 * to a transcript on every step, so its modified time is the subagent's last activity. A task whose
 * transcript is gone still ends: the asker starts a fresh subagent and gives it the task again.
 */
export async function sweepSubagents(dir: string, now: number): Promise<string[]> {
	const names = await namesIn(dir);
	const transcripts = names.filter((n) => n.endsWith(".jsonl"));
	const stats = await Promise.all(
		transcripts.map(async (name) => {
			const stat = await fs.stat(path.join(dir, name));
			return { name, mtime: stat.mtimeMs };
		}),
	);
	const expired = stats.filter((s) => now - s.mtime > RETENTION_MS).map((s) => s.name);
	await Promise.all(expired.map(async (name) => fs.rm(path.join(dir, name), { force: true })));
	return expired;
}
