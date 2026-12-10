/**
 * Process-level plumbing for Lavish (`lavish-axi`), a browser review layer for
 * agent-written HTML. The browser's "Send to Agent" queues feedback on the
 * Lavish server until something runs `lavish-axi poll <file>`. The watcher here
 * owns that poll so the feedback reaches pi without the agent sitting in a tool
 * call. Used by the extension (index.ts).
 */

import { execFile } from "node:child_process";

export const LAVISH = "lavish-axi";

/** What one `lavish-axi poll` process left behind. `code` is null when it was killed. */
export interface PollRun {
	stdout: string;
	code: number | null;
}

export type StopReason = "ended" | "disconnected" | "failing";

export type PollResult =
	| { kind: "feedback"; text: string; ended: boolean }
	| { kind: "ended" }
	| { kind: "disconnected" }
	| { kind: "waiting" }
	| { kind: "error"; reason: string };

const STATUS = /^\s*status:\s*(\S+)/m;

/** The feedback without Lavish's `next_step` and `dom_snapshot` lines, which tell the agent to poll. */
function stripTail(stdout: string): string {
	const i = stdout.search(/^next_step:/m);
	return (i === -1 ? stdout : stdout.slice(0, i)).trim();
}

export function parsePoll(run: PollRun): PollResult {
	const status = STATUS.exec(run.stdout)?.[1];
	switch (status) {
		case "feedback":
			return { kind: "feedback", text: stripTail(run.stdout), ended: /^\s*session_ended:\s*true/m.test(run.stdout) };
		case "ended":
			return { kind: "ended" };
		case "browser_disconnected":
			return { kind: "disconnected" };
		case "waiting":
			return { kind: "waiting" };
	}
	const code = /^code:\s*(\S+)/m.exec(run.stdout)?.[1];
	return { kind: "error", reason: code ?? `poll exited with code ${run.code}` };
}

/** Why a bash command must not run, or undefined when it may. */
export function blockedCommand(command: string): string | undefined {
	if (/\blavish-axi\s+poll\b/.test(command)) {
		return "Do not run lavish-axi poll: lavish_open owns the poll, and a second one fails with LISTENER_ACTIVE. Feedback arrives as a [lavish-bridge] message.";
	}
	if (/\blavish-axi\s+share\b/.test(command)) {
		return "lavish-axi share uploads the file to a third-party site. To give the user a copy, run lavish-axi export <file> and share_file the result.";
	}
	return undefined;
}

/** True when `port` is one of the ports or ranges in a `TAU_PORTS`-style spec ("5173,8400-8409"). */
export function portInSpec(port: number, spec: string): boolean {
	return spec.split(",").some((part) => {
		const m = /^\s*(\d+)(?:-(\d+))?\s*$/.exec(part);
		if (!m) return false;
		const lo = Number(m[1]);
		const hi = m[2] ? Number(m[2]) : lo;
		return port >= lo && port <= hi;
	});
}

/** The URL the user's browser needs: Lavish prints a hostname that only resolves where Tailscale runs. */
export function reviewUrl(openOutput: string): { url: string; port: number } | undefined {
	const raw = /^\s*url:\s*"?([^"\s]+)"?/m.exec(openOutput)?.[1];
	if (!raw) return undefined;
	try {
		const u = new URL(raw);
		return { url: `http://localhost:${u.port}${u.pathname}`, port: Number(u.port) };
	} catch {
		return undefined;
	}
}

export interface WatcherDeps {
	/** Run one poll for `file`; resolve once it exits or `signal` aborts. */
	run: (file: string, signal: AbortSignal) => Promise<PollRun>;
	onFeedback: (file: string, text: string, ended: boolean) => void;
	/** Called when a watch ends on its own. Not called for stop() and stopAll(). */
	onStop: (file: string, reason: StopReason) => void;
	sleep: (ms: number) => Promise<void>;
	/** Consecutive poll errors before the watch gives up. */
	maxFailures: number;
}

/** One poll loop per artifact file. Feedback is queued on the Lavish server, so a killed poll loses nothing. */
export function createWatcher(deps: WatcherDeps) {
	const watches = new Map<string, AbortController>();

	async function loop(file: string, ac: AbortController): Promise<StopReason | undefined> {
		let failures = 0;
		while (!ac.signal.aborted) {
			const result = parsePoll(await deps.run(file, ac.signal));
			if (ac.signal.aborted) return undefined;
			switch (result.kind) {
				case "feedback":
					failures = 0;
					deps.onFeedback(file, result.text, result.ended);
					if (result.ended) return "ended";
					break;
				case "waiting":
					failures = 0;
					break;
				case "ended":
					return "ended";
				case "disconnected":
					return "disconnected";
				case "error":
					if (++failures >= deps.maxFailures) return "failing";
					await deps.sleep(2000 * failures);
			}
		}
		return undefined;
	}

	return {
		/** Returns false when `file` is already watched. */
		start(file: string): boolean {
			if (watches.has(file)) return false;
			const ac = new AbortController();
			watches.set(file, ac);
			void loop(file, ac).then((reason) => {
				if (watches.get(file) === ac) watches.delete(file);
				if (reason) deps.onStop(file, reason);
			});
			return true;
		},
		stop(file: string): void {
			watches.get(file)?.abort();
			watches.delete(file);
		},
		stopAll(): void {
			for (const file of [...watches.keys()]) this.stop(file);
		},
		list(): string[] {
			return [...watches.keys()];
		},
	};
}

export function runPoll(file: string, signal: AbortSignal): Promise<PollRun> {
	return new Promise((resolve) => {
		execFile(LAVISH, ["poll", file, "--owner", "pi-bridge"], { signal, maxBuffer: 16 * 1024 * 1024 }, (err, stdout) => {
			const code = err ? (typeof err.code === "number" ? err.code : null) : 0;
			resolve({ stdout, code });
		});
	});
}

/** Run a `lavish-axi` command to completion. */
export function lavish(args: string[], timeoutMs = 30_000): Promise<{ ok: boolean; out: string }> {
	return new Promise((resolve) => {
		execFile(LAVISH, args, { timeout: timeoutMs }, (error, stdout, stderr) => {
			const detail = error ? `${stderr}${error.code === "ENOENT" ? `${LAVISH} is not installed` : ""}` : "";
			resolve({ ok: !error, out: `${stdout}${detail}`.trim() });
		});
	});
}
