/**
 * lavish-bridge: review agent-written HTML in the user's browser with Lavish
 * (`lavish-axi`) and get the feedback back into this pi session.
 *
 * Lavish queues a browser "Send to Agent" until something runs
 * `lavish-axi poll <file>`. That poll blocks, so the agent cannot run it
 * without being stuck in one tool call. This extension runs the poll in the
 * background instead and sends each batch of feedback as a user message.
 *
 * Tools: `lavish_open` opens a file and starts the watch; `lavish_stop` ends it.
 * Replies go through `lavish-axi reply` (see the tau-lavish skill).
 */

import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import * as path from "node:path";
import { blockedCommand, createWatcher, lavish, portInSpec, reviewUrl, runPoll, type StopReason } from "./core.ts";

const DEFAULT_PORTS = "8400-8409";
const MAX_POLL_FAILURES = 3;

const STOP_NOTES: Record<StopReason, string> = {
	ended: "the review session ended",
	disconnected: "the browser tab closed",
	failing: "lavish-axi poll kept failing",
};

const WATCHER_KEY = "__lavishWatcher";
const g = globalThis as unknown as Record<string, ReturnType<typeof createWatcher> | undefined>;

function reply(text: string, isError = false) {
	return { content: [{ type: "text" as const, text }], details: {}, ...(isError && { isError }) };
}

export default function (pi: ExtensionAPI) {
	let ctx: ExtensionContext | undefined;

	const watcher = createWatcher({
		run: runPoll,
		sleep: (ms) => new Promise((r) => setTimeout(r, ms)),
		maxFailures: MAX_POLL_FAILURES,
		onFeedback(file, text, ended) {
			const tail = ended
				? "The user ended the review with this feedback. Apply it, then tell the user in chat. Do not reopen the session."
				: `Apply it to the file, then run \`lavish-axi reply ${file} --agent-reply "<short note>"\`. The bridge keeps polling for more.`;
			pi.sendUserMessage(`[lavish-bridge] Browser feedback on ${file}:\n\n${text}\n\n${tail}`, { deliverAs: "followUp" });
		},
		onStop(file, reason) {
			if (ctx?.hasUI) ctx.ui.notify(`Lavish watch stopped for ${file}: ${STOP_NOTES[reason]}.`, "info");
		},
	});

	// A reloaded extension must not leave the old instance's polls running.
	g[WATCHER_KEY]?.stopAll();
	g[WATCHER_KEY] = watcher;

	pi.on("session_start", async (_e, c) => {
		ctx = c;
	});
	pi.on("tool_call", async (event) => {
		if (event.toolName !== "bash") return;
		const reason = blockedCommand((event.input as { command: string }).command);
		if (reason) return { block: true, reason };
	});
	pi.on("session_shutdown", async () => {
		watcher.stopAll();
		g[WATCHER_KEY] = undefined;
		ctx = undefined;
	});

	pi.registerTool({
		name: "lavish_open",
		label: "Lavish: open a file for browser review",
		description:
			"Open an HTML file in Lavish so the user can annotate it in their browser, and start watching for their feedback. " +
			"Returns the URL to give the user. Their feedback then arrives as a user message starting with [lavish-bridge]. " +
			"Do NOT run `lavish-axi poll` yourself; this tool owns the poll. Run `lavish-axi playbook slides` (or `design`) before writing the HTML. " +
			"Call it again to resume watching after the browser tab was closed.",
		parameters: Type.Object({
			file: Type.String({ description: "Path to the HTML file." }),
			reopen: Type.Optional(
				Type.Boolean({ description: "Reopen a session the user already ended. Only when the user asks for more review." }),
			),
		}),
		async execute(_id: string, params: { file: string; reopen?: boolean }) {
			const file = path.resolve(params.file);
			const r = await lavish([file, "--no-open", ...(params.reopen ? ["--reopen"] : [])]);
			if (!r.ok || /^error:/m.test(r.out)) {
				return reply(`Could not open ${file}:\n${r.out}`, true);
			}
			if (/status:\s*ended/.test(r.out)) {
				return reply(`The user ended the session for ${file}. Do not reopen it unless they ask for more review (then pass reopen: true).`);
			}
			const link = reviewUrl(r.out);
			if (!link) return reply(`Opened ${file}, but Lavish printed no URL:\n${r.out}`, true);

			const started = watcher.start(file);
			const ports = process.env["TAU_PORTS"] ?? DEFAULT_PORTS;
			const reach = portInSpec(link.port, ports)
				? ""
				: `\nWARNING: port ${link.port} is not in TAU_PORTS (${ports}), so the user's browser cannot reach it. ` +
					`Stop with lavish_stop, set LAVISH_AXI_PORT to a port in that range, and open the file again.`;
			return reply(
				`Tell the user to open ${link.url}\n` +
					`${started ? "Watching" : "Already watching"} ${file} for feedback. Feedback arrives as a [lavish-bridge] message. ` +
					`Do not run lavish-axi poll. End your turn after you tell the user.${reach}`,
			);
		},
	});

	pi.registerTool({
		name: "lavish_stop",
		label: "Lavish: stop watching",
		description:
			"Stop watching for Lavish feedback and shut the Lavish server down. Use when the user says the review is done, or before you finish work that used lavish_open.",
		parameters: Type.Object({}),
		async execute() {
			const files = watcher.list();
			watcher.stopAll();
			const r = await lavish(["stop"]);
			return reply(`Stopped ${files.length} watch(es)${files.length ? `: ${files.join(", ")}` : ""}.\n${r.out}`.trim());
		},
	});

	pi.registerCommand("lavish-stop", {
		description: "Stop watching Lavish review sessions and shut the Lavish server down",
		handler: async (_args, c) => {
			const files = watcher.list();
			watcher.stopAll();
			const r = await lavish(["stop"]);
			if (c.hasUI) c.ui.notify(`Stopped ${files.length} watch(es). ${r.out.split("\n")[0] ?? ""}`.trim(), "info");
		},
	});

	pi.registerCommand("lavish-status", {
		description: "Show the files Lavish is watching",
		handler: async (_args, c) => {
			const files = watcher.list();
			if (c.hasUI) c.ui.notify(files.length ? files.join("\n") : "no Lavish watches", "info");
		},
	});
}
