/**
 * Efforts: keep the log of the effort the user assigned to this session.
 *
 * The user, never the agent, assigns a session to an effort (`tau new
 * --effort`, `tau efforts activate`). A session started from this one, such
 * as a subagent, works on the same effort: this extension puts this session
 * at the front of TAU_EFFORT_FROM in Pi's own environment, every command Pi
 * runs inherits it, and tmux copies it into any session one of them starts.
 *
 * When an effort applies, the system prompt names it and its log, the footer
 * shows it, effort_log appends to the log, and a reminder follows a long
 * stretch of work with no log line. The guard keeps the log append-only and
 * TAU_EFFORT_FROM out of the agent's hands. The tau-efforts skill says when
 * to log.
 */

import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { isToolCallEventType, type ExtensionAPI, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import {
	chainFor,
	checkEntry,
	ensureTmuxCarriesChain,
	findLog,
	LOG_FILE,
	effortName,
	effortsDir,
	type EntryInput,
	guardBash,
	guardPath,
	LogReminder,
	REMIND_EVERY,
	resolveLog,
	checkEventRefs,
	decidedEvent,
	type ReadFilter,
	readLog,
	shortId,
	stateDir,
	tmuxIdentity,
	writeChoice,
} from "./core.ts";

const HOME = os.homedir();
const STATUS_KEY = "effort";
const STATUS_POLL_MS = 2000;

const own = tmuxIdentity();
const chain = chainFor(own, process.env.TAU_EFFORT_FROM);
process.env.TAU_EFFORT_FROM = chain;
ensureTmuxCarriesChain();

/** The log of the effort that applies to this session, read fresh: the user may change it at any time. */
function currentLog(): string | undefined {
	return chain ? resolveLog(stateDir(HOME), chain) : undefined;
}

function reply(text: string, isError = false) {
	return { content: [{ type: "text" as const, text }], details: {}, ...(isError && { isError }) };
}

const NO_EFFORT =
	"No effort applies to this session. Only the user assigns one, with /effort in Pi, `tau efforts activate EFFORT SESSION` or `tau new --effort`. Do not log, and do not ask to.";

export default function (pi: ExtensionAPI) {
	let shown: string | undefined;
	let timer: ReturnType<typeof setInterval> | undefined;
	const reminder = new LogReminder();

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

	/** The names of the efforts in ~/efforts, newest first. */
	const effortNames = (): string[] => {
		try {
			return fs
				.readdirSync(effortsDir(HOME))
				.filter((f) => LOG_FILE.test(f))
				.sort()
				.reverse()
				.map(effortName);
		} catch {
			return [];
		}
	};

	pi.registerCommand("effort", {
		description: "Show, set or turn off the effort this session works on: /effort, /effort NAME, /effort off",
		getArgumentCompletions: (prefix: string) => {
			const items = ["off", ...effortNames()].filter((n) => n.startsWith(prefix)).map((n) => ({ value: n, label: n }));
			return items.length > 0 ? items : null;
		},
		handler: async (args: string, ctx: ExtensionContext) => {
			const arg = args.trim();
			if (!own) return ctx.ui.notify("/effort works only in a tau session.", "error");
			if (arg === "") {
				const file = currentLog();
				const current = file ? `This session works on ${effortName(file)}.` : "This session works on no effort.";
				const names = effortNames();
				return ctx.ui.notify(`${current} Efforts: ${names.length ? names.join(", ") : "none yet; tau efforts new NAME starts one"}.`, "info");
			}
			let log = "";
			if (arg !== "off") {
				const found = findLog(effortsDir(HOME), arg);
				if (!found) return ctx.ui.notify(`No effort ${arg}. tau efforts new ${arg} starts one.`, "error");
				log = found;
			}
			try {
				writeChoice(stateDir(HOME), own, log);
			} catch (e) {
				return ctx.ui.notify(`Cannot write ~/.effort: ${(e as Error).message}. tau restart gives the container the efforts mounts.`, "error");
			}
			showStatus(ctx);
			ctx.ui.notify(log ? `This session and the sessions it starts work on ${arg}.` : "This session and the sessions it starts work on no effort.", "info");
		},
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
				`\n\n# Effort\n\nThe user assigned this session to the effort \`${effortName(file)}\`. Its log is the effort's single source of truth. Read it with effort_read before you act on the effort, and record each decision with effort_log. The tau-efforts skill says how to treat what the user wrote in the log.\n`,
		};
	});

	pi.on("tool_call", async (event) => {
		reminder.tool(event.toolName, event.input);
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

	pi.on("turn_end", async () => {
		const file = currentLog();
		if (!reminder.turnEnded() || !file) return;
		pi.sendMessage(
			{
				customType: "effort-reminder",
				content: `${REMIND_EVERY} model calls have passed since the last line in the log of the effort ${effortName(file)}. If the work since then holds a decision the log lacks, log it with its evidence. A decision is something a later session needs to know, such as a fork chosen, a unit finished with its check, a pivot or revert, or a blocker. A routine step is not one, even when it was the last thing you did. If nothing qualifies, carry on without logging.`,
				display: true,
			},
			{ deliverAs: "steer" },
		);
	});

	pi.registerTool({
		name: "effort_read",
		label: "Read the effort log",
		description:
			"Read the log of the effort the user assigned to this session, one event per line, oldest first. " +
			"Agents write `decided` events with effort_log. The user writes `good`, `bad` and `neutral` annotations on one event, shown indented under that event, and comments on the whole effort. " +
			"An event is named by the first 8 characters of its id; cite one in evidence as event ID. With no filter, the tool returns the whole log. Filters combine.",
		parameters: Type.Object({
			type: Type.Optional(Type.Union([Type.Literal("decided"), Type.Literal("annotated"), Type.Literal("commented")], { description: "Only events of this type. annotated shows each annotation under the event it is about." })),
			session: Type.Optional(Type.String({ description: "Only the decisions of this tmux session, and the annotations on them." })),
			about: Type.Optional(Type.String({ description: "An event id: that event and the annotations on it." })),
			since: Type.Optional(Type.String({ description: "An event id: only the events written after it." })),
			last: Type.Optional(Type.Number({ description: "Only the last N events, each with its annotations." })),
		}),
		async execute(_id: string, params: ReadFilter) {
			const file = currentLog();
			if (!file) return reply(NO_EFFORT, true);
			const logPath = path.join(effortsDir(HOME), file);
			let log: string;
			try {
				log = fs.readFileSync(logPath, "utf8");
			} catch (e) {
				return reply(`Cannot read ${logPath}: ${(e as Error).message}`, true);
			}
			try {
				return reply(readLog(log, params));
			} catch (e) {
				return reply((e as Error).message, true);
			}
		},
	});

	pi.registerTool({
		name: "effort_log",
		label: "Log an effort decision",
		description:
			"Append one decision as a line in the log of the effort the user assigned to this session. Log a fork chosen, a unit finished with its check, a pivot or revert, and a blocker. " +
			"Record the decision only. A reason belongs in code, a test or a commit, and evidence points at it. To correct a decision, log a new one that names the old as event ID in evidence. " +
			"The tool refuses when no effort applies.",
		parameters: Type.Object({
			phase: Type.String({ description: "The workstream, one lowercase word or hyphenated words: infra, api-design." }),
			decision: Type.String({ description: "What was chosen or done, one line, at most 160 characters." }),
			evidence: Type.String({
				description:
					"The artifact that shows it, qualified so another session in another repo can open it: repo@sha, owner/repo#N, repo:path:line, a URL, or event ID of this log. Never a bare SHA or #N, a path on this machine, or prose.",
			}),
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
			const badRef = checkEventRefs(params.evidence, log);
			if (badRef) return reply(badRef, true);
			const session = tmuxIdentity()?.name ?? own?.name ?? "unknown";
			const event = decidedEvent(params, { session, sessionId: ctx.sessionManager.getSessionId() }, new Date());
			try {
				fs.appendFileSync(logPath, event + "\n");
			} catch (e) {
				return reply(`Cannot write ${logPath}: ${(e as Error).message}`, true);
			}
			return reply(`Logged to ${effortName(file)} as event ${shortId(JSON.parse(event).id)}.`);
		},
	});
}
