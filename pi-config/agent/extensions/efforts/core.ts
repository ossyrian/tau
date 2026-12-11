/**
 * The rules of effort logs, as code. An effort's log is one event per line
 * in ~/efforts/<date>-<name>.jsonl; TAXONOMY says what an event holds. The user assigns a session to an
 * effort with tau or /effort, which write {"log", "created"} to
 * ~/.effort/<session>. created is when tmux made the session:
 * tmux keeps it through a rename and gives a new session of the same name a
 * new one, so name@created names one session for good.
 *
 * TAU_EFFORT_FROM is the chain of sessions a session takes its effort from,
 * nearest first, as name@created. subagent-sessions sets it on a subagent
 * only when the spawner shares its effort, so a subagent works on no effort
 * unless its spawner chose to share it.
 *
 * Only node built-ins here, so the tests run on the host.
 */

import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import * as fs from "node:fs";
import * as path from "node:path";

export const LOG_FILE = /^\d{4}-\d{2}-\d{2}-([a-z0-9]+(?:-[a-z0-9]+)*)\.jsonl$/;
const SESSION_NAME = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
const PHASE = /^[a-z][a-z0-9-]{0,23}$/;
const LIMITS = { decision: 160, rejected: 160, reason: 200, evidence: 200, result: 80 } as const;

/**
 * The fields of an effort log's events. Every event has the envelope's
 * fields, its actor's fields and every field of its type. A test in
 * internal/effort checks that tau uses the same fields.
 */
export const TAXONOMY = {
	envelope: ["id", "ts", "type", "actor"],
	actors: { agent: ["kind", "session", "session_id"], human: ["kind", "user"] },
	events: {
		decided: { actor: "agent", fields: ["phase", "decision", "rejected", "reason", "evidence", "result", "supersedes"] },
		annotated: { actor: "human", fields: ["event", "verdict", "comment"] },
		commented: { actor: "human", fields: ["comment"] },
	},
	verdicts: ["good", "bad", null],
} as const;

export const effortsDir = (home: string) => path.join(home, "efforts");
export const stateDir = (home: string) => path.join(home, ".effort");

export type Identity = { name: string; created: number };
const CHAIN_MAX = 16;

/** This pane's tmux session, or undefined outside tmux. */
export function tmuxIdentity(): Identity | undefined {
	if (!process.env["TMUX"]) return undefined;
	try {
		const pane = process.env["TMUX_PANE"];
		const target = pane ? ["-t", pane] : [];
		const out = execFileSync("tmux", ["display-message", "-p", ...target, "#S@#{session_created}"], { encoding: "utf8", timeout: 1000, stdio: ["ignore", "pipe", "ignore"] });
		return parseIdentity(out.trim());
	} catch {
		return undefined;
	}
}

export function parseIdentity(link: string): Identity | undefined {
	const m = /^(?<name>[^@,]+)@(?<created>\d+)$/.exec(link);
	const name = m?.groups?.["name"];
	if (name === undefined || !SESSION_NAME.test(name)) return undefined;
	return { name, created: Number(m?.groups?.["created"]) };
}

const formatIdentity = (id: Identity) => `${id.name}@${id.created}`;

/** The chain for this session: itself, then the chain it inherited. Malformed links are dropped. */
export function chainFor(own: Identity | undefined, inherited: string | undefined): string {
	const links = [own ? formatIdentity(own) : "", ...(inherited ?? "").split(",")].filter((l) => parseIdentity(l));
	return [...new Set(links)].slice(0, CHAIN_MAX).join(",");
}

/** The log file the user assigned to the session id names, or undefined. */
export function assignedLog(dir: string, id: Identity): string | undefined {
	return choiceFor(dir, id) || undefined;
}

/**
 * The choice the user made for the session id names: a log file, "" for no
 * effort, or undefined when no choice was made for that session.
 */
function choiceFor(dir: string, id: Identity): string | undefined {
	let state: { log?: unknown; created?: unknown };
	try {
		state = JSON.parse(fs.readFileSync(path.join(dir, id.name), "utf8"));
	} catch {
		return undefined;
	}
	if (state.created !== id.created || typeof state.log !== "string") return undefined;
	if (state.log !== "" && !LOG_FILE.test(state.log)) return undefined;
	return state.log;
}

/**
 * The log of the nearest choice in chain, or undefined. A choice of no effort
 * counts, so a session turned off, and every session started from it, works on
 * none.
 */
export function resolveLog(dir: string, chain: string): string | undefined {
	for (const link of chain.split(",")) {
		const id = parseIdentity(link);
		const choice = id && choiceFor(dir, id);
		if (choice !== undefined) return choice || undefined;
	}
	return undefined;
}

/** The log file of the effort named name in dir, or undefined. */
export function findLog(dir: string, name: string): string | undefined {
	let files: string[];
	try {
		files = fs.readdirSync(dir);
	} catch {
		return undefined;
	}
	return files.find((f) => LOG_FILE.exec(f)?.[1] === name);
}

/**
 * Writes the user's choice for the session id names: a log file, or "" for no
 * effort. It renames a new file over the old one, so a reader never sees half
 * of it. Only the /effort command calls it; the guard keeps the agent's tools
 * away from the state directory.
 */
export function writeChoice(dir: string, id: Identity, log: string): void {
	fs.mkdirSync(dir, { recursive: true });
	const tmp = path.join(dir, `.session-${process.pid}-${Date.now()}`);
	fs.writeFileSync(tmp, JSON.stringify({ log, created: id.created }) + "\n", { mode: 0o644 });
	fs.renameSync(tmp, path.join(dir, id.name));
}

export function effortName(file: string): string {
	return LOG_FILE.exec(file)?.[1] ?? file;
}

export type EntryInput = { phase: string; decision: string; rejected: string; reason: string; evidence: string; result: string; supersedes: string[] };

/** A rejected option that names none. */
const NO_OPTION = /^\s*(none|nothing|n\/?a|-+|no (other )?(alternatives?|options?))\W*$/i;

/**
 * A decision that opens with a step of the work taken, in the past tense. Only
 * the past tense: "Push notifications go through SNS" is a design decision.
 * A tripwire for the common wording, not the rule; the tool description holds
 * the rule.
 */
const PROCESS_STEP = /^\s*(re-?based|(force-?)?pushed|committed|amended|cherry-picked|posted|restarted)\b/i;

/** Why entry cannot be logged, or undefined when it can. */
export function checkEntry(entry: EntryInput): string | undefined {
	const { phase, decision, rejected, reason, evidence, result } = entry;
	for (const [field, value] of Object.entries({ phase, decision, rejected, reason, evidence, result })) {
		if (/[\r\n\t]/.test(value)) return `${field} must be one line.`;
		if (!value.trim()) return `${field} is empty.`;
	}
	if (!PHASE.test(entry.phase)) return "phase must be one lowercase word or hyphenated words, up to 24 characters, such as infra or api-design.";
	for (const [field, max] of Object.entries(LIMITS)) {
		const value = entry[field as keyof typeof LIMITS];
		if (value.length > max) {
			return `${field} is ${value.length} characters, and the limit is ${max}. Say only what the user needs to agree with the decision or overturn it; the detail belongs where evidence points.`;
		}
	}
	if (NO_OPTION.test(rejected)) {
		return "rejected names no option, so this is not a decision. A decision chooses between options that were open. If none was, it is a step of the work, and it does not go in the log.";
	}
	if (PROCESS_STEP.test(decision)) {
		return "The decision records how the work moved: a rebase, push, commit, post or restart. The log holds decisions about the artifact the effort makes: the code, the design or the document. Log the choice in the artifact, or log nothing.";
	}
	return checkEvidence(entry.evidence);
}

export const QUALIFIED =
	"Evidence must resolve for a session that is not this one, in any repo. Qualify each artifact: a commit as repo@sha, a PR as owner/repo#N, a file as repo:path:line, a run or anything else as its URL, an event of this log as event ID.";

/**
 * Refuses an artifact that only resolves inside this session, evidence that
 * is only whole commits or PRs, and a supersession written as evidence.
 */
function checkEvidence(evidence: string): string | undefined {
	if (/\b(supersed|replac)\w*\s+event\b/i.test(evidence)) {
		return "Name the decisions this one replaces in supersedes, not in evidence. Evidence is the artifact that shows this decision.";
	}
	const tokens = evidence.split(/[\s,;()]+/);
	for (const [i, token] of tokens.entries()) {
		if (token === "" || token.includes("://") || tokens[i - 1] === "event") continue;
		if (/^[0-9a-f]{7,40}$/i.test(token) && /\d/.test(token)) {
			return `${token} is a commit with no repo; write it as repo@sha. ${QUALIFIED}`;
		}
		if (/^#\d+$/.test(token)) return `${token} is a PR with no repo; write it as owner/repo#N. ${QUALIFIED}`;
		if (/^(\/|~|\$HOME|\$\{HOME\})/.test(token)) {
			return `${token} is a path on this machine. Another session cannot open it once the worktree or container is removed. Name the file as repo:path:line, or name the commit. ${QUALIFIED}`;
		}
		const [beforeRepoColon = ""] = token.split(":");
		const [firstPart = ""] = token.split("/");
		const host = firstPart.includes(".");
		if (beforeRepoColon.includes("/") && !host && !/[@#]/.test(token)) {
			return `${token} is a path with no repo; write it as repo:path:line. ${QUALIFIED}`;
		}
	}
	const artifacts = tokens.filter((t) => t !== "");
	const commit = (t: string) => /^[\w.-]+(\/[\w.-]+)*@[0-9a-f]{7,40}$/i.test(t);
	const pr = (t: string) => /^[\w.-]+(\/[\w.-]+)*#\d+$/.test(t);
	if (artifacts.every((t) => commit(t) || pr(t))) {
		const whole = artifacts.some(pr) ? "a whole PR" : "a whole commit";
		return `${evidence} names ${whole}, which holds more than this decision. Point at where the decision lives, so the user can open it and judge it: repo:path:line, or the URL of a diff line, review comment or doc section. A commit or PR may come along with it.`;
	}
	return undefined;
}

export type Author = { session: string; sessionId: string };

/** The decided event for entry, as one line of JSON, its fields in TAXONOMY's order. */
export function decidedEvent(entry: EntryInput, author: Author, now: Date, id: string = randomUUID()): string {
	return JSON.stringify({
		id,
		ts: now.toISOString(),
		type: "decided",
		actor: { kind: "agent", session: author.session, session_id: author.sessionId },
		phase: entry.phase,
		decision: entry.decision,
		rejected: entry.rejected,
		reason: entry.reason,
		evidence: entry.evidence,
		result: entry.result,
		supersedes: entry.supersedes,
	});
}

/** An event of a log, as far as the extension reads it. */
export type LogEvent = {
	id: string;
	type: string;
	actor?: { session_id?: string };
	phase?: string;
	evidence?: string;
	supersedes?: string[];
};

/** A log read for the questions effort_log and the checks ask of it. */
export type LogView = {
	byId: Map<string, LogEvent>;
	/** The id of each decision that no longer holds, to the first decision that superseded it. */
	supersededBy: Map<string, string>;
};

/** Reads a log's text. A line that is not an event with an id and a type is skipped. */
export function viewLog(text: string): LogView {
	const view: LogView = { byId: new Map(), supersededBy: new Map() };
	for (const line of text.split("\n")) {
		let event: LogEvent;
		try {
			event = JSON.parse(line);
		} catch {
			continue;
		}
		if (typeof event?.id !== "string" || typeof event.type !== "string") continue;
		view.byId.set(event.id, event);
		if (event.type !== "decided" || !Array.isArray(event.supersedes)) continue;
		for (const old of event.supersedes) {
			if (view.byId.get(old)?.type === "decided" && !view.supersededBy.has(old)) view.supersededBy.set(old, event.id);
		}
	}
	return view;
}

/** The decisions that still hold, in the log's order. */
export function standingDecisions(view: LogView): LogEvent[] {
	return [...view.byId.values()].filter((e) => e.type === "decided" && !view.supersededBy.has(e.id));
}

/**
 * Why a decision of phase cannot supersede the events ids names, or
 * undefined. Only a decision of the same phase that still holds can be
 * superseded, so each workstream has one chain of decisions, and the user's
 * own events always stand.
 */
export function checkSupersedes(ids: readonly string[], phase: string, view: LogView): string | undefined {
	for (const [i, id] of ids.entries()) {
		if (ids.indexOf(id) !== i) return `supersedes names event ${id} twice.`;
		const old = view.byId.get(id);
		if (!old) return `supersedes names ${id}, which is no event of this log. Copy the decision's full id from the log, such as 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f.`;
		if (old.type !== "decided") return `event ${id} is ${old.type}, not decided. Only a decision can be superseded; the user's annotations and comments stand.`;
		const by = view.supersededBy.get(id);
		if (by) return `event ${id} no longer holds: event ${by} superseded it. Supersede event ${by}, the decision that holds.`;
		if (old.phase !== phase) return `event ${id} is in phase ${old.phase}. A decision supersedes only decisions of its own phase: log this one in phase ${old.phase}, or leave event ${id} standing.`;
	}
	return undefined;
}

/** A commit evidence cites as repo@sha. */
export type CitedCommit = { repo: string; sha: string };

/** The commits evidence cites. */
export function citedCommits(evidence: string): CitedCommit[] {
	return [...evidence.matchAll(/(?:^|[\s,;(])(?<repo>[\w.-]+(?:\/[\w.-]+)*)@(?<sha>[0-9a-f]{7,40})\b/gi)].map((m) => ({ repo: m.groups?.["repo"] ?? "", sha: m.groups?.["sha"] ?? "" }));
}

function git(dir: string, args: string[]): string | undefined {
	try {
		return execFileSync("git", ["-C", dir, ...args], { encoding: "utf8", timeout: 5000, stdio: ["ignore", "pipe", "ignore"] }).trim();
	} catch {
		return undefined;
	}
}

/** The names a repo cited as repo@sha may go by when it is the repo at dir: its directory's and its origin's. */
export function repoNames(dir: string): string[] {
	const top = git(dir, ["rev-parse", "--show-toplevel"]);
	if (!top) return [];
	const origin = git(dir, ["remote", "get-url", "origin"]) ?? "";
	const fromOrigin = /(?<owner>[^/:]+)\/(?<name>[^/:]+?)(?:\.git)?$/.exec(origin)?.groups;
	const owner = fromOrigin?.["owner"];
	const name = fromOrigin?.["name"];
	return [...new Set([path.basename(top), ...(owner !== undefined && name !== undefined ? [name, `${owner}/${name}`] : [])])];
}

/** Whether a repo cited as repo, such as fabric, o/fabric or github.com/o/fabric, is one of names. */
function isRepo(repo: string, names: readonly string[]): boolean {
	const parts = repo.replace(/\.git$/, "").split("/");
	const [only] = parts;
	return names.includes(parts.slice(-2).join("/")) || (parts.length === 1 && only !== undefined && names.includes(only));
}

/**
 * What became of a commit of the repo at dir: it stands on a branch, a commit
 * on a branch reverts it, it is on no branch, or this clone does not have it.
 */
export type CommitState = "standing" | "reverted" | "off-branch" | "unknown";

export function commitState(dir: string, sha: string): CommitState {
	const full = git(dir, ["rev-parse", "--verify", "--quiet", `${sha}^{commit}`]);
	if (!full) return "unknown";
	const reverts = git(dir, ["log", "--all", `^${full}`, "--format=%H", "-F", `--grep=This reverts commit ${full}`]);
	if (reverts === undefined) return "unknown";
	if (reverts !== "") return "reverted";
	const branches = git(dir, ["branch", "--all", "--contains", full, "--format=%(refname)"]);
	if (branches === undefined) return "unknown";
	return branches === "" ? "off-branch" : "standing";
}

/** A commit of a decision that holds, and what became of it. */
export type CitedState = { event: LogEvent; sha: string; state: CommitState };

/** What became of each commit of the repo at dir that a decision that holds cites. */
export function citedStates(dir: string, decisions: readonly LogEvent[]): CitedState[] {
	const names = repoNames(dir);
	if (names.length === 0) return [];
	return decisions.flatMap((event) =>
		citedCommits(event.evidence ?? "")
			.filter((c) => isRepo(c.repo, names))
			.map((c) => ({ event, sha: c.sha, state: commitState(dir, c.sha) })),
	);
}

/** The cited commits that stood in before and no longer stand in after. */
export function lostCommits(before: readonly CitedState[], after: readonly CitedState[]): CitedState[] {
	const stood = new Set(before.filter((c) => c.state === "standing").map((c) => `${c.event.id} ${c.sha}`));
	return after.filter((c) => (c.state === "reverted" || c.state === "off-branch") && stood.has(`${c.event.id} ${c.sha}`));
}

/** A git command that can revert a commit or take it off every branch. */
export const REWRITES_HISTORY =
	/\bgit(\s+(-[Cc]\s+\S+|--?[\w-]+(=\S+)?))*\s+(revert|reset|rebase|filter-branch|filter-repo|commit\b[^;&|]*\s--amend|push\b[^;&|]*(\s-f\b|\s--force)|branch\b[^;&|]*\s-D)\b/;

/** What to tell the agent about a decision whose commit was reverted or is on no branch. */
export function lostCommitNote(c: Readonly<CitedState>): string {
	const state = c.state === "reverted" ? "reverted" : "on no branch";
	return `Commit ${c.sha}, which decision event ${c.event.id} (phase ${c.event.phase}) cites, is ${state}. If that decision no longer holds, or holds on another commit, log the decision that replaces it with event ${c.event.id} in supersedes.`;
}

/**
 * Why evidence names an event that is not in log, or undefined. An event is
 * named as "event ID", with its full id, so a grep for the id finds the event
 * and every line that names it.
 */
export function checkEventRefs(evidence: string, view: LogView): string | undefined {
	for (const m of evidence.matchAll(/\bevent\s+(?<ref>[^\s,;()]*)/g)) {
		const ref = m.groups?.["ref"] ?? "";
		if (!view.byId.has(ref)) return `event ${ref} names no event of this log. Copy the event's full id from the log, such as event 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f.`;
	}
	return undefined;
}

const APPEND_ONLY = "Effort logs are append-only and written only through effort_log, which stamps the time and session.";

function mentionsLogs(text: string, home: string): boolean {
	return [`${home}/efforts`, "~/efforts", "$HOME/efforts", "${HOME}/efforts"].some((p) => text.includes(p)) || /(^|\s)cd\s+[^;&|]*efforts\b/.test(text);
}

/** Why a bash command may not run, or undefined. Reading a log is fine; changing one is not. */
export function guardBash(command: string, home: string): string | undefined {
	if (command.includes("TAU_EFFORT_FROM")) {
		return "TAU_EFFORT_FROM is set by subagent-sessions: a subagent works on this session's effort when subagent_create or subagent_run gets effort: true. Only the user changes which effort a session works on.";
	}
	if (command.includes("send-keys") && command.includes("/effort")) return STATE_REASON;
	if (!CHANGES.test(command)) return undefined;
	if (mentionsState(command, home)) return STATE_REASON;
	if (mentionsLogs(command, home)) return `${APPEND_ONLY} Read a log with cat or jq; record a decision with effort_log.`;
	return undefined;
}

const CHANGES = /(^|[^<0-9&])>{1,2}|\b(sed|perl)\s+(-\w*\s+)*-i|\b(rm|mv|cp|truncate|tee|dd|install|ln|touch|chmod)\b/;
const STATE_REASON = "~/.effort holds the effort the user chose for each session. Only the user changes it, with /effort in Pi or with tau.";

function mentionsState(text: string, home: string): boolean {
	return [`${home}/.effort`, "~/.effort", "$HOME/.effort", "${HOME}/.effort"].some((p) => text.includes(p)) || /(^|\s)cd\s+[^;&|]*\.effort\b/.test(text);
}

/** How many model calls may pass without a log line before a reminder. */
export const REMIND_EVERY = 20;

const READ_ONLY = /^\s*(cat|less|head|tail|ls|tree|pwd|rg|grep|find|fd|wc|jq|stat|file|which|echo|git\s+(status|log|diff|show|branch|blame))\b/;

/**
 * Counts the model calls since the last log line and notes whether anything
 * changed since: a write, an edit, or a bash command that is not a read.
 */
export class LogReminder {
	private turns = 0;
	private changed = false;
	private readonly every: number;
	constructor(every = REMIND_EVERY) {
		this.every = every;
	}

	tool(name: string, input: unknown): void {
		if (name === "effort_log") {
			this.turns = 0;
			this.changed = false;
			return;
		}
		const command = (input as { command?: unknown } | undefined)?.command;
		if (name === "write" || name === "edit" || (name === "bash" && !(typeof command === "string" && READ_ONLY.test(command)))) {
			this.changed = true;
		}
	}

	/** Counts a model call; true when it is time to remind. */
	turnEnded(): boolean {
		this.turns++;
		if (this.turns < this.every || !this.changed) return false;
		this.turns = 0;
		this.changed = false;
		return true;
	}
}

/** Why the write or edit tool may not touch target, or undefined. */
export function guardPath(target: string, home: string): string | undefined {
	const resolved = path.resolve(target.replace(/^~(?=\/|$)/, home));
	const within = (dir: string) => resolved === dir || resolved.startsWith(dir + path.sep);
	if (within(effortsDir(home))) return APPEND_ONLY;
	if (within(stateDir(home))) return STATE_REASON;
	return undefined;
}
