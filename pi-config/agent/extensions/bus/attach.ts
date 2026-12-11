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

export type Attachment = {
	readonly transcript: Transcript;
	readonly worker: Worker;
	readonly asker: Asker;
	readonly detach: () => Promise<void>;
};
type AttachParams = {
	readonly pi: ExtensionAPI;
	readonly ctx: ExtensionContext;
	readonly config: BusConfig;
	/** Makes the attachment visible to Pi's event handlers. attach starts work only after it returns. */
	readonly publish: (attachment: Attachment | null) => void;
};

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

export async function attach({ pi, ctx, config, publish }: AttachParams): Promise<void> {
	const file = ctx.sessionManager.getSessionFile();
	const socket = file === undefined ? null : await claimSocket(config, file);
	if (file === undefined || socket === null) {
		ctx.ui.notify("This session is off the bus: it has no saved transcript, or another Pi has it open.", "warning");
		publish(null);
		return;
	}
	const sides = sidesOf({ pi, ctx, config, file });
	const { start, detach } = await run({ socket, ctx, ...sides });
	publish({ ...sides, detach });
	start();
}

type Sides = Pick<Attachment, "transcript" | "worker" | "asker">;

function sidesOf({ pi, ctx, config, file }: Omit<AttachParams, "publish"> & { readonly file: string }): Sides {
	const self = { file, label: labelOf(pi, file) };
	const transcript = new Transcript({ pi, ctx });
	return { transcript, worker: new Worker({ pi, ctx, transcript, self }), asker: new Asker({ ctx, transcript, self, config }) };
}

type RunParams = { readonly socket: string; readonly worker: Worker; readonly asker: Asker; readonly ctx: ExtensionContext };

type Lifecycle = { readonly start: () => void; readonly detach: () => Promise<void> };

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
