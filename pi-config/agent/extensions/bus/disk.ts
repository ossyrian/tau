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

/** The sockets of the sessions on the bus. */
export async function socketsIn(dir: string): Promise<string[]> {
	try {
		const names = await fs.readdir(dir);
		return names.filter((n) => n.endsWith(".sock")).map((n) => path.join(dir, n));
	} catch (error) {
		if (isMissing(error)) {
			return [];
		}
		throw error;
	}
}
