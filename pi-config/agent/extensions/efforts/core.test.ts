import assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { execFileSync } from "node:child_process";
import { describe, it } from "node:test";
import {
	assignedLog,
	chainFor,
	checkEntry,
	checkEventRefs,
	checkSupersedes,
	citedCommits,
	citedStates,
	commitState,
	decidedEvent,
	effortName,
	findLog,
	guardBash,
	guardPath,
	LogReminder,
	lostCommits,
	parseIdentity,
	resolveLog,
	REWRITES_HISTORY,
	standingDecisions,
	TAXONOMY,
	viewLog,
	writeChoice,
} from "./core.ts";

const HOME = "/home/pi";
const entry = {
	phase: "infra",
	decision: "The service runs in one region",
	rejected: "two regions with failover",
	reason: "the SLA allows 4h of downtime and failover doubles the cost",
	evidence: "svc:infra/main.tf:4",
	result: "plan applied",
	supersedes: [] as string[],
};
const at = new Date("2026-12-10T09:00:00Z");

describe("chainFor", () => {
	const main = { name: "main", created: 100 };
	it("is the session alone at the top", () => assert.equal(chainFor(main, undefined), "main@100"));
	it("puts a subagent before the chain it inherited", () => assert.equal(chainFor({ name: "sa-1", created: 200 }, "main@100"), "sa-1@200,main@100"));
	it("drops malformed links and repeats", () => assert.equal(chainFor(main, "main@100,x,../y@1,@3,sa@z"), "main@100"));
	it("is empty outside tmux with nothing inherited", () => assert.equal(chainFor(undefined, undefined), ""));
	it("keeps sixteen links at most", () => {
		const long = Array.from({ length: 40 }, (_, i) => `s${i}@${i}`).join(",");
		assert.equal(chainFor(main, long).split(",").length, 16);
	});
	it("reads an identity", () => assert.deepEqual(parseIdentity("sa-1@200"), { name: "sa-1", created: 200 }));
});

describe("assignedLog and resolveLog", () => {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "effort-"));
	const state = (log: string, created: number) => JSON.stringify({ log, created });
	fs.writeFileSync(path.join(dir, "main"), state("2026-12-10-new-service.jsonl", 100));
	fs.writeFileSync(path.join(dir, "sa-9"), state("2026-12-10-docs.jsonl", 900));
	fs.writeFileSync(path.join(dir, "odd"), state("../../etc/passwd", 5));
	fs.writeFileSync(path.join(dir, "text"), "2026-12-10-new-service.jsonl\n");
	it("reads the session's log", () => assert.equal(assignedLog(dir, { name: "main", created: 100 }), "2026-12-10-new-service.jsonl"));
	it("refuses a later session of the same name, or one renamed to it", () => assert.equal(assignedLog(dir, { name: "main", created: 101 }), undefined));
	it("is nothing for a session with no effort", () => assert.equal(assignedLog(dir, { name: "other", created: 1 }), undefined));
	it("refuses a state file that names no log", () => assert.equal(assignedLog(dir, { name: "odd", created: 5 }), undefined));
	it("refuses a state file that is not JSON", () => assert.equal(assignedLog(dir, { name: "text", created: 0 }), undefined));
	it("gives a subagent its spawner's effort", () => assert.equal(resolveLog(dir, "sa-1@200,main@100"), "2026-12-10-new-service.jsonl"));
	it("prefers the nearest assignment", () => assert.equal(resolveLog(dir, "sa-9@900,main@100"), "2026-12-10-docs.jsonl"));
	it("gives nothing when the spawner is gone", () => assert.equal(resolveLog(dir, "sa-1@200,main@99"), undefined));
	it("names the effort", () => assert.equal(effortName("2026-12-10-new-service.jsonl"), "new-service"));
});

describe("writeChoice, the /effort command", () => {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "effort-"));
	const logs = fs.mkdtempSync(path.join(os.tmpdir(), "efforts-"));
	fs.writeFileSync(path.join(logs, "2026-12-10-new-service.jsonl"), "");
	const main = { name: "main", created: 100 };
	it("finds an effort's log by name", () => {
		assert.equal(findLog(logs, "new-service"), "2026-12-10-new-service.jsonl");
		assert.equal(findLog(logs, "ghost"), undefined);
		assert.equal(findLog(logs, "../x"), undefined);
	});
	it("sets the session's effort", () => {
		writeChoice(dir, main, "2026-12-10-new-service.jsonl");
		assert.equal(resolveLog(dir, "main@100"), "2026-12-10-new-service.jsonl");
		assert.deepEqual(JSON.parse(fs.readFileSync(path.join(dir, "main"), "utf8")), { log: "2026-12-10-new-service.jsonl", created: 100 });
	});
	it("turns it off, and the session's subagents with it", () => {
		writeChoice(dir, { name: "sa-1", created: 200 }, "");
		assert.equal(resolveLog(dir, "sa-1@200,main@100"), undefined);
		assert.equal(resolveLog(dir, "sa-2@300,sa-1@200,main@100"), undefined);
		assert.equal(resolveLog(dir, "main@100"), "2026-12-10-new-service.jsonl");
	});
	it("leaves no temporary file behind", () => assert.deepEqual(fs.readdirSync(dir).sort(), ["main", "sa-1"]));
});

describe("LogReminder", () => {
	const turns = (r: LogReminder, n: number) => Array.from({ length: n }, () => r.turnEnded()).filter(Boolean).length;
	it("reminds after twenty model calls with a change and no log line", () => {
		const r = new LogReminder();
		r.tool("edit", { path: "a.go" });
		assert.equal(turns(r, 19), 0);
		assert.equal(r.turnEnded(), true);
	});
	it("does not remind when nothing changed", () => {
		const r = new LogReminder();
		r.tool("bash", { command: "git log --oneline" });
		r.tool("read", { path: "a.go" });
		assert.equal(turns(r, 60), 0);
	});
	it("starts over at a log line", () => {
		const r = new LogReminder();
		r.tool("bash", { command: "make test" });
		turns(r, 15);
		r.tool("effort_log", {});
		r.tool("write", { path: "b.go" });
		assert.equal(turns(r, 19), 0);
		assert.equal(r.turnEnded(), true);
	});
	it("reminds once per stretch", () => {
		const r = new LogReminder();
		r.tool("write", { path: "b.go" });
		assert.equal(turns(r, 100), 1);
	});
});

describe("checkEntry", () => {
	const rows: { name: string; change: Partial<typeof entry>; error: RegExp | undefined }[] = [
		{ name: "a good entry", change: {}, error: undefined },
		{ name: "an empty evidence", change: { evidence: " " }, error: /evidence/ },
		{ name: "a decision that is prose", change: { decision: "x".repeat(161) }, error: /decision.*160/ },
		{ name: "a line break", change: { result: "ok\nmore" }, error: /one line/ },
		{ name: "a phase that is not a word", change: { phase: "Infra Work" }, error: /phase/ },
		{ name: "start, which is no longer reserved", change: { phase: "start" }, error: undefined },
		{ name: "a rejected option that is too long", change: { rejected: "x".repeat(161) }, error: /rejected.*160/ },
		{ name: "a reason that is too long", change: { reason: "x".repeat(201) }, error: /reason.*200/ },
		{ name: "no rejected option", change: { rejected: "N/A" }, error: /not a decision/ },
		{ name: "none rejected", change: { rejected: "none." }, error: /not a decision/ },
		{ name: "an empty reason", change: { reason: "" }, error: /reason is empty/ },
		{ name: "a rebase", change: { decision: "Rebased PR 3810 onto main" }, error: /how the work moved/ },
		{ name: "a push", change: { decision: "force-pushed the stack" }, error: /how the work moved/ },
		{ name: "a posted reply", change: { decision: "Posted reply to the review" }, error: /how the work moved/ },
		{ name: "a design that merges modules", change: { decision: "Merge the two clients into one module" }, error: undefined },
		{ name: "a design about push notifications", change: { decision: "Push notifications go through SNS" }, error: undefined },
		{ name: "a design about the commit log", change: { decision: "Commit log entries are immutable" }, error: undefined },
		{ name: "a design about post-processing", change: { decision: "Post-processing runs in the worker" }, error: undefined },
		{ name: "a design about restarts", change: { decision: "Restart policy is on-failure" }, error: undefined },
		{ name: "a commit with its repo and the place it changed", change: { evidence: "fabric@ce4efb1cd7 fabric:tools/ctx.py:40" }, error: undefined },
		{ name: "a commit alone", change: { evidence: "fabric@ce4efb1cd7" }, error: /a whole commit/ },
		{ name: "a PR alone", change: { evidence: "humanitylabs/fabric#3810" }, error: /a whole PR/ },
		{ name: "a PR and a commit alone", change: { evidence: "o/fabric#3810, fabric@ce4efb1cd7" }, error: /a whole/ },
		{ name: "a review comment", change: { evidence: "https://github.com/o/fabric/pull/3810#discussion_r4878471165" }, error: undefined },
		{ name: "a URL", change: { evidence: "https://github.com/o/svc/actions/runs/9" }, error: undefined },
		{ name: "a host path", change: { evidence: "github.com/o/svc" }, error: undefined },
		{ name: "a supersession written as evidence", change: { evidence: "supersedes event 3f9c2a1e" }, error: /in supersedes, not in evidence/ },
		{ name: "a replacement written as evidence", change: { evidence: "fabric:a.py:1, replaces event 3f9c2a1e" }, error: /in supersedes/ },
		{ name: "an event by its full id", change: { evidence: "event 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f" }, error: undefined },
		{ name: "several qualified artifacts", change: { evidence: "fabric@01389422fc, fabric:tools/ctx.py:40" }, error: undefined },
		{ name: "a bare commit", change: { evidence: "ce4efb1cd7" }, error: /ce4efb1cd7.*repo@sha/ },
		{ name: "a bare commit among others", change: { evidence: "fabric:a.py:1 01389422fc" }, error: /01389422fc/ },
		{ name: "a bare PR", change: { evidence: "PR #3810" }, error: /#3810.*owner\/repo#N/ },
		{ name: "a worktree path", change: { evidence: "/srv/shared/workspace/fabric/.treehouse/fabric-b2bb4e/4/fabric" }, error: /path on this machine/ },
		{ name: "a home path", change: { evidence: "~/notes/plan.md" }, error: /path on this machine/ },
		{ name: "a path with no repo", change: { evidence: "infra/main.tf:4" }, error: /infra\/main.tf:4.*repo:path/ },
	];
	for (const { name, change, error } of rows) {
		it(`${error ? "refuses" : "takes"} ${name}`, () => {
			const got = checkEntry({ ...entry, ...change });
			if (!error) return assert.equal(got, undefined);
			assert.match(got ?? "", error);
		});
	}
});

describe("decidedEvent", () => {
	const author = { session: "main", sessionId: "a1" };
	it("holds the envelope, the agent actor and every decided field, in order", () => {
		const event = JSON.parse(decidedEvent(entry, author, at, "3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f"));
		assert.deepEqual(Object.keys(event), [...TAXONOMY.envelope, ...TAXONOMY.events.decided.fields]);
		assert.deepEqual(Object.keys(event.actor), TAXONOMY.actors.agent);
		assert.deepEqual(event, {
			id: "3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f",
			ts: at.toISOString(),
			type: "decided",
			actor: { kind: "agent", session: "main", session_id: "a1" },
			...entry,
		});
	});
	it("is one line", () => assert.doesNotMatch(decidedEvent(entry, author, at), /\n/));
	it("gets a new UUID each time", () => {
		const id = () => JSON.parse(decidedEvent(entry, author, at)).id;
		const [a, b] = [id(), id()];
		assert.match(a, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
		assert.notEqual(a, b);
	});
});

describe("checkEventRefs", () => {
	const log = viewLog(["3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f", "3f9d0000-0b4d-4c1a-9e2f-7a6b5c4d3e2f"].map((id) => JSON.stringify({ id, type: "decided", actor: {} })).join("\n") + "\nnot json\n");
	const rows: { evidence: string; error: RegExp | undefined }[] = [
		{ evidence: "fabric@ce4efb1cd7", error: undefined },
		{ evidence: "event 3f9d0000-0b4d-4c1a-9e2f-7a6b5c4d3e2f, fabric@ce4efb1", error: undefined },
		{ evidence: "event deadbeef-0b4d-4c1a-9e2f-7a6b5c4d3e2f", error: /deadbeef.* names no event/ },
		{ evidence: "event 3f9c2a1e", error: /3f9c2a1e names no event.*full id/ },
		{ evidence: "event 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f, event 7", error: /event 7 names no event/ },
	];
	for (const { evidence, error } of rows) {
		it(`${error ? "refuses" : "takes"} ${evidence}`, () => {
			const got = checkEventRefs(evidence, log);
			if (!error) return assert.equal(got, undefined);
			assert.match(got ?? "", error);
		});
	}
});

/** A log of decided events and annotations, one per line, with ids a, b, c… */
function logOf(...events: Record<string, unknown>[]): string {
	return events.map((e) => JSON.stringify({ type: "decided", actor: { kind: "agent", session_id: "s1" }, phase: "infra", supersedes: [], ...e })).join("\n") + "\n";
}

describe("viewLog", () => {
	it("links each decision to the first that superseded it", () => {
		const view = viewLog(logOf({ id: "a" }, { id: "b", supersedes: ["a"] }, { id: "c", supersedes: ["a"] }));
		assert.deepEqual([...view.supersededBy], [["a", "b"]]);
		assert.deepEqual(standingDecisions(view).map((e) => e.id), ["b", "c"]);
	});
	it("lets only a decision supersede, and only an earlier decision", () => {
		const view = viewLog(logOf({ id: "a", supersedes: ["b"] }, { id: "b" }, { id: "n", type: "annotated", event: "b", supersedes: ["b"] }));
		assert.equal(view.supersededBy.size, 0);
	});
	it("reads a decision from before supersedes as replacing none", () => {
		const view = viewLog(JSON.stringify({ id: "a", type: "decided", phase: "infra" }) + "\nnot json\n");
		assert.deepEqual(standingDecisions(view).map((e) => e.id), ["a"]);
	});
});

describe("checkSupersedes", () => {
	const view = viewLog(logOf({ id: "a" }, { id: "b", supersedes: ["a"] }, { id: "d", phase: "api" }, { id: "n", type: "annotated", event: "b" }));
	const rows: { name: string; ids: string[]; error: RegExp | undefined }[] = [
		{ name: "none", ids: [], error: undefined },
		{ name: "a decision of the phase that holds", ids: ["b"], error: undefined },
		{ name: "an id the log does not hold", ids: ["z"], error: /z, which is no event of this log/ },
		{ name: "an id twice", ids: ["b", "b"], error: /b twice/ },
		{ name: "the user's annotation", ids: ["n"], error: /n is annotated, not decided/ },
		{ name: "a decision already superseded", ids: ["a"], error: /event a no longer holds: event b superseded it. Supersede event b/ },
		{ name: "a decision of another phase", ids: ["d"], error: /event d is in phase api/ },
	];
	for (const { name, ids, error } of rows) {
		it(`${error ? "refuses" : "takes"} ${name}`, () => {
			const got = checkSupersedes(ids, "infra", view);
			if (!error) return assert.equal(got, undefined);
			assert.match(got ?? "", error);
		});
	}
});

describe("citedCommits", () => {
	it("finds each repo@sha", () =>
		assert.deepEqual(citedCommits("fabric@ce4efb1, o/svc@01389422fc (github.com/o/x@abcdef0) svc:main.tf:4 me@example.com"), [
			{ repo: "fabric", sha: "ce4efb1" },
			{ repo: "o/svc", sha: "01389422fc" },
			{ repo: "github.com/o/x", sha: "abcdef0" },
		]));
});

describe("REWRITES_HISTORY", () => {
	const rows: { command: string; rewrites: boolean }[] = [
		{ command: "git revert --no-edit abc1234", rewrites: true },
		{ command: "git reset --hard HEAD~1", rewrites: true },
		{ command: "git -C svc rebase -i main", rewrites: true },
		{ command: "git commit --amend --no-edit", rewrites: true },
		{ command: "git push --force-with-lease origin x", rewrites: true },
		{ command: "git push -f", rewrites: true },
		{ command: "git branch -D topic", rewrites: true },
		{ command: "git commit -m 'reset the cache'", rewrites: false },
		{ command: "git push origin main", rewrites: false },
		{ command: "git log --oneline && echo revert", rewrites: false },
		{ command: "git fetch --prune", rewrites: false },
	];
	for (const { command, rewrites } of rows) it(`${rewrites ? "matches" : "skips"} ${command}`, () => assert.equal(REWRITES_HISTORY.test(command), rewrites));
});

describe("what became of a cited commit", () => {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "svc-"));
	const git = (...args: string[]) => execFileSync("git", ["-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", ...args], { encoding: "utf8" }).trim();
	git("init", "-q", "-b", "main");
	git("remote", "add", "origin", "https://github.com/o/svc.git");
	const commit = (msg: string) => {
		fs.writeFileSync(path.join(dir, msg), msg);
		git("add", msg);
		git("commit", "-q", "-m", msg);
		return git("rev-parse", "--short=10", "HEAD");
	};
	const base = commit("base");
	const kept = commit("kept");
	const reverted = commit("revert-me");
	const dropped = commit("drop-me");
	const decision = (id: string, sha: string, repo = "o/svc") => ({ id, type: "decided", phase: "infra", evidence: `${repo}@${sha}` });
	const decisions = [decision("k", kept), decision("r", reverted, "svc"), decision("d", dropped, "github.com/o/svc"), decision("x", kept, "other")];
	const before = citedStates(dir, decisions);
	git("reset", "-q", "--hard", reverted);
	git("revert", "--no-edit", reverted);
	const after = citedStates(dir, decisions);

	it("stands on a branch", () => assert.equal(commitState(dir, base), "standing"));
	it("is reverted", () => assert.equal(commitState(dir, reverted), "reverted"));
	it("is on no branch once reset away", () => assert.equal(commitState(dir, dropped), "off-branch"));
	it("is unknown to a clone without it", () => assert.equal(commitState(dir, "deadbeef00"), "unknown"));
	it("reads only commits of the repo at dir, by its directory or origin name", () =>
		assert.deepEqual(before.map((c) => `${c.event.id} ${c.state}`), ["k standing", "r standing", "d standing"]));
	it("names the commits a command reverted or dropped", () => assert.deepEqual(lostCommits(before, after).map((c) => `${c.event.id} ${c.state}`), ["r reverted", "d off-branch"]));
	it("reads nothing outside a repo", () => assert.deepEqual(citedStates(os.tmpdir(), decisions), []));
});

describe("guards", () => {
	const bash: { command: string; blocked: boolean }[] = [
		{ command: "cat ~/efforts/2026-12-10-svc.jsonl", blocked: false },
		{ command: "tail -n 5 /home/pi/efforts/2026-12-10-svc.jsonl | jq .", blocked: false },
		{ command: "echo '{}' >> ~/efforts/2026-12-10-svc.jsonl", blocked: true },
		{ command: "sed -i 1d ~/efforts/2026-12-10-svc.jsonl", blocked: true },
		{ command: "rm $HOME/efforts/2026-12-10-svc.jsonl", blocked: true },
		{ command: "cd ~/efforts && mv a.jsonl b.jsonl", blocked: true },
		{ command: "echo hi > /tmp/x", blocked: false },
		{ command: "TAU_EFFORT_FROM=main@1 tmux new-session -d", blocked: true },
		{ command: "env -u TAU_EFFORT_FROM pi", blocked: true },
		{ command: "cat ~/.effort/main", blocked: false },
		{ command: "echo '{}' > ~/.effort/main", blocked: true },
		{ command: "rm /home/pi/.effort/main", blocked: true },
		{ command: "tmux send-keys -t sa-1 '/effort svc' Enter", blocked: true },
		{ command: "tmux send-keys -t sa-1 'run the tests' Enter", blocked: false },
	];
	for (const { command, blocked } of bash) {
		it(`${blocked ? "blocks" : "allows"} ${command}`, () => {
			const reason = guardBash(command, HOME);
			assert.equal(reason !== undefined, blocked);
			if (blocked) assert.match(reason ?? "", /effort_log|Only the user|\/effort/);
		});
	}
	it("blocks writing or editing a log", () => assert.match(guardPath("~/efforts/x.jsonl", HOME) ?? "", /append-only/));
	it("blocks writing the effort state", () => assert.match(guardPath("~/.effort/main", HOME) ?? "", /\/effort/));
	it("allows other paths", () => assert.equal(guardPath("/workspace/repo/a.go", HOME), undefined));
});
