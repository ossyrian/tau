/**
 * Efforts: keep the log of the effort the user assigned to this session.
 *
 * The user, never the agent, assigns a session to an effort (`tau new
 * --effort`, `tau efforts activate`). When one applies, the system prompt
 * names it and its log, the footer shows it, and effort_log appends to the
 * log. The guard keeps the log append-only. The tau-efforts skill says when
 * to log.
 */

import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { isToolCallEventType, type ExtensionAPI, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { assignedLog, checkEntry, effortName, effortsDir, effortSource, type EntryInput, guardBash, guardPath, rowsFor, stateDir, tmuxSession } from "./core.ts";

const HOME = os.homedir();
const STATUS_KEY = "effort";
const STATUS_POLL_MS = 2000;

/** The log of the effort that applies to this session, read fresh: the user may change it at any time. */
function currentLog(): string | undefined {
	const source = effortSource(process.env, tmuxSession());
	return source ? assignedLog(stateDir(HOME), source) : undefined;
}

function reply(text: string, isError = false) {
	return { content: [{ type: "text" as const, text }], details: {}, ...(isError && { isError }) };
}

const NO_EFFORT =
	"No effort applies to this session. Only the user assigns one, with `tau efforts activate EFFORT SESSION` or `tau new --effort`. Do not log, and do not ask to.";

export default function (pi: ExtensionAPI) {
	let shown: string | undefined;
	let timer: ReturnType<typeof setInterval> | undefined;

	const showStatus = (ctx: ExtensionContext) => {
		const file = currentLog();
		if (file === shown) return;
		shown = file;
		const label = file ? effortName(file) : undefined;
		ctx.ui.setStatus(STATUS_KEY, label ? `◆ ${label}` : undefined);
		pi.events.emit("notify:status", { source: "tau-effort", state: label ? "active" : "cleared", label: label ?? "", icon: "◆", level: "info" });
	};

	pi.on("session_start", (_event, ctx) => {
		showStatus(ctx);
		if (timer) clearInterval(timer);
		timer = setInterval(() => showStatus(ctx), STATUS_POLL_MS);
		timer.unref?.();
	});

	pi.on("session_shutdown", () => {
		if (timer) clearInterval(timer);
		timer = undefined;
	});

	pi.on("before_agent_start", async (event) => {
		const file = currentLog();
		if (!file) return;
		return {
			systemPrompt:
				event.systemPrompt +
				`\n\n# Effort\n\nThe user assigned this session to the effort \`${effortName(file)}\`. Its log, ~/efforts/${file}, is the effort's single source of truth. Read it before you act on the effort. Record each decision with effort_log. The tau-efforts skill says when.\n`,
		};
	});

	pi.on("tool_call", async (event) => {
		if (isToolCallEventType("bash", event)) {
			const reason = guardBash(event.input.command, HOME);
			if (reason) return { block: true, reason };
		}
		if (event.toolName === "write" || event.toolName === "edit") {
			const target = (event.input as { path?: string }).path;
			const reason = target ? guardPath(target, HOME) : undefined;
			if (reason) return { block: true, reason };
		}
	});

	pi.registerTool({
		name: "effort_log",
		label: "Log an effort decision",
		description:
			"Append one decision as a line in the log of the effort the user assigned to this session. Log a fork chosen, a unit finished with its check, a pivot or revert, and a blocker. " +
			"Record the decision only. A reason belongs in code, a test or a commit, and evidence points at it. To correct a line, log a new line that supersedes it. " +
			"The tool refuses when no effort applies.",
		parameters: Type.Object({
			phase: Type.String({ description: "The workstream, one lowercase word or hyphenated words: infra, api-design." }),
			decision: Type.String({ description: "What was chosen or done, one line, at most 160 characters." }),
			evidence: Type.String({ description: "The artifact that shows it: a commit SHA, PR, file:line, test, run or path. Never prose." }),
			result: Type.String({ description: "The outcome, at most 80 characters: tests green, reverted, open." }),
		}),
		async execute(_id: string, params: EntryInput, _signal: unknown, _onUpdate: unknown, ctx: ExtensionContext) {
			const file = currentLog();
			if (!file) return reply(NO_EFFORT, true);
			const problem = checkEntry(params);
			if (problem) return reply(problem, true);
			const logPath = path.join(effortsDir(HOME), file);
			let log: string;
			try {
				log = fs.readFileSync(logPath, "utf8");
			} catch (e) {
				return reply(`Cannot read ${logPath}: ${(e as Error).message}`, true);
			}
			const session = tmuxSession() ?? "unknown";
			const rows = rowsFor(log, params, { session, sessionId: ctx.sessionManager.getSessionId(), now: new Date() });
			const prefix = log === "" || log.endsWith("\n") ? "" : "\n";
			fs.appendFileSync(logPath, prefix + rows.join("\n") + "\n");
			const lines = (log === "" ? 0 : log.replace(/\n$/, "").split("\n").length) + rows.length;
			const start = rows.length > 1 ? " Another session wrote last, so a start line came first." : "";
			return reply(`Logged to ${effortName(file)}, line ${lines}.${start}`);
		},
	});
}
