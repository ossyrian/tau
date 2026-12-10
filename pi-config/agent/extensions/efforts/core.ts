/**
 * The rules of effort logs, as code. An effort's log is one JSON object per
 * line in ~/efforts/<date>-<name>.jsonl. The user assigns a session to an
 * effort with `tau efforts activate`; tau writes the log's file name to
 * ~/.effort/<session>, which the container mounts read-only. A subagent works
 * on the effort of the session that spawned it, named in TAU_EFFORT_FROM.
 *
 * Only node built-ins here, so the tests run on the host.
 */

import { execFileSync } from "node:child_process";
import * as fs from "node:fs";
import * as path from "node:path";

export const LOG_FILE = /^\d{4}-\d{2}-\d{2}-([a-z0-9]+(?:-[a-z0-9]+)*)\.jsonl$/;
const SESSION_NAME = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
const PHASE = /^[a-z][a-z0-9-]{0,23}$/;
const LIMITS = { decision: 160, evidence: 200, result: 80 } as const;
export const START_PHASE = "start";

export const effortsDir = (home: string) => path.join(home, "efforts");
export const stateDir = (home: string) => path.join(home, ".effort");

/** This pane's tmux session name, or undefined outside tmux. */
export function tmuxSession(): string | undefined {
	if (!process.env.TMUX) return undefined;
	try {
		const target = process.env.TMUX_PANE ? ["-t", process.env.TMUX_PANE] : [];
		return execFileSync("tmux", ["display-message", "-p", ...target, "#S"], { encoding: "utf8", timeout: 1000, stdio: ["ignore", "pipe", "ignore"] }).trim() || undefined;
	} catch {
		return undefined;
	}
}

/** The session whose effort applies: the spawner's for a subagent, else this session. */
export function effortSource(env: Record<string, string | undefined>, tmuxSession: string | undefined): string | undefined {
	return env.TAU_EFFORT_FROM || tmuxSession;
}

/** The log file the user assigned to session, or undefined. */
export function assignedLog(dir: string, session: string): string | undefined {
	if (!SESSION_NAME.test(session)) return undefined;
	let file: string;
	try {
		file = fs.readFileSync(path.join(dir, session), "utf8").trim();
	} catch {
		return undefined;
	}
	return LOG_FILE.test(file) ? file : undefined;
}

export function effortName(file: string): string {
	return LOG_FILE.exec(file)?.[1] ?? file;
}

export type EntryInput = { phase: string; decision: string; evidence: string; result: string };

/** Why entry cannot be logged, or undefined when it can. */
export function checkEntry(entry: EntryInput): string | undefined {
	for (const [field, value] of Object.entries(entry)) {
		if (/[\r\n\t]/.test(value)) return `${field} must be one line.`;
		if (!value.trim()) return `${field} is empty.`;
	}
	if (entry.phase === START_PHASE) return "The start phase is reserved. effort_log writes start lines itself.";
	if (!PHASE.test(entry.phase)) return "phase must be one lowercase word or hyphenated words, up to 24 characters, such as infra or api-design.";
	for (const [field, max] of Object.entries(LIMITS)) {
		const value = entry[field as keyof typeof LIMITS];
		if (value.length > max) {
			return `${field} is ${value.length} characters, and the limit is ${max}. Log the decision only. Put the reason in code, a test or a commit, and point evidence at it.`;
		}
	}
	return undefined;
}

type Row = { ts: string; session: string; session_id: string; phase: string; decision: string; evidence: string; result: string };

function parseRows(log: string): Row[] {
	const rows: Row[] = [];
	for (const line of log.split("\n")) {
		if (!line.trim()) continue;
		try {
			rows.push(JSON.parse(line) as Row);
		} catch {
			// a line that is not an entry is shown as such by tau; it holds no session
		}
	}
	return rows;
}

/**
 * The lines to append for entry. When the log's last rows were written by
 * another run, a start row comes first: it names this run and the times of
 * the rows it did not write. A run is a Pi session id; a tmux session name
 * can be used again.
 */
export function rowsFor(log: string, entry: EntryInput, run: { session: string; sessionId: string; now: Date }): string[] {
	const rows = parseRows(log);
	const row = (e: EntryInput): Row => ({ ts: run.now.toISOString(), session: run.session, session_id: run.sessionId, ...e });
	let firstOthers = rows.length;
	while (firstOthers > 0 && rows[firstOthers - 1].session_id !== run.sessionId) firstOthers--;
	const out: Row[] = [];
	if (firstOthers < rows.length) {
		const others = rows.slice(firstOthers);
		out.push(
			row({
				phase: START_PHASE,
				decision: "picked up the log",
				evidence: `session ${run.session} (${run.sessionId})`,
				result: `rows ${others[0].ts} to ${others[others.length - 1].ts} by other sessions`,
			}),
		);
	}
	out.push(row(entry));
	return out.map((r) => JSON.stringify(r));
}

const APPEND_ONLY = "Effort logs are append-only and written only through effort_log, which stamps the time and session.";

function mentionsLogs(text: string, home: string): boolean {
	return [`${home}/efforts`, "~/efforts", "$HOME/efforts", "${HOME}/efforts"].some((p) => text.includes(p)) || /(^|\s)cd\s+[^;&|]*efforts\b/.test(text);
}

/** Why a bash command may not run, or undefined. Reading a log is fine; changing one is not. */
export function guardBash(command: string, home: string): string | undefined {
	if (!mentionsLogs(command, home)) return undefined;
	if (/(^|[^<0-9&])>{1,2}|\b(sed|perl)\s+(-\w*\s+)*-i|\b(rm|mv|cp|truncate|tee|dd|install|ln)\b/.test(command)) {
		return `${APPEND_ONLY} Read a log with cat or jq; record a decision with effort_log.`;
	}
	return undefined;
}

/** Why the write or edit tool may not touch target, or undefined. */
export function guardPath(target: string, home: string): string | undefined {
	const resolved = path.resolve(target.replace(/^~(?=\/|$)/, home));
	if (resolved === effortsDir(home) || resolved.startsWith(effortsDir(home) + path.sep)) return APPEND_ONLY;
	return undefined;
}
