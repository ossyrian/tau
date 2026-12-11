import * as fs from "node:fs/promises";
import * as path from "node:path";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { tmuxIdentity } from "../efforts/core.ts";
import { Asker } from "./asker.ts";
import type { BusConfig } from "./config.ts";
import { socketPath } from "./launch.ts";
import { call, serve } from "./rpc.ts";
import { Transcript } from "./transcript.ts";
import { Worker } from "./worker.ts";

const TICK_MS = 1000;

/** A session on the bus. Call start only once the session's event handlers can see it: starting begins runs that settle. */
export type Attachment = {
	readonly transcript: Transcript;
	readonly worker: Worker;
	readonly asker: Asker;
	readonly start: () => void;
	readonly detach: () => Promise<void>;
};
type AttachParams = { readonly pi: ExtensionAPI; readonly ctx: ExtensionContext; readonly config: BusConfig };

async function isListening(socket: string): Promise<boolean> {
	const res = await call({ socket, method: "session/describe", params: {} });
	return res.kind === "ok";
}

async function claimSocket(config: BusConfig, file: string): Promise<string | null> {
	await fs.mkdir(config.socketDir, { recursive: true, mode: 0o700 });
	await fs.chmod(config.socketDir, 0o700);
	const socket = socketPath(config.socketDir, file);
	if (await isListening(socket)) {
		return null;
	}
	await fs.rm(socket, { force: true });
	return socket;
}

function labelOf(pi: ExtensionAPI, file: string): string {
	return pi.getSessionName() ?? tmuxIdentity()?.name ?? path.basename(file, ".jsonl");
}

/** Put a session on the bus: listen on its socket, carry on with its tasks, and reconcile what it asked for every second. */
export async function attach({ pi, ctx, config }: AttachParams): Promise<Attachment | null> {
	const file = ctx.sessionManager.getSessionFile();
	const socket = file === undefined ? null : await claimSocket(config, file);
	if (file === undefined || socket === null) {
		ctx.ui.notify("This session is off the bus: it has no saved transcript, or another Pi has it open.", "warning");
		return null;
	}
	const self = { file, label: labelOf(pi, file) };
	const transcript = new Transcript({ pi, ctx });
	const worker = new Worker({ pi, ctx, transcript, self });
	const asker = new Asker({ ctx, transcript, self, config });
	return { transcript, worker, asker, ...(await run({ socket, worker, asker, ctx })) };
}

type RunParams = { readonly socket: string; readonly worker: Worker; readonly asker: Asker; readonly ctx: ExtensionContext };

type Lifecycle = Pick<Attachment, "start" | "detach">;

async function run({ socket, worker, asker, ctx }: RunParams): Promise<Lifecycle> {
	await asker.sweep();
	const server = await serve(socket, worker.handlers());
	const timer = setInterval(() => {
		void asker.reconcile();
	}, TICK_MS);
	const start = (): void => {
		worker.resumeOrStartNext();
		void asker.reconcile();
	};
	const detach = async (): Promise<void> => {
		clearInterval(timer);
		server.close();
		await fs.rm(socket, { force: true });
		ctx.ui.setStatus("bus", undefined);
	};
	return { start, detach };
}
