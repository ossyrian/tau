import assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { describe, it } from "node:test";
import { assignedLog, chainFor, checkEntry, effortName, findLog, guardBash, guardPath, checkEventRefs, decidedEvent, readLog, LogReminder, parseIdentity, resolveLog, shortId, TAXONOMY, writeChoice } from "./core.ts";

const HOME = "/home/pi";
const entry = { phase: "infra", decision: "one region", evidence: "svc:infra/main.tf:4", result: "applied" };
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
		{ name: "a commit with its repo", change: { evidence: "fabric@ce4efb1cd7" }, error: undefined },
		{ name: "a PR with its repo", change: { evidence: "humanitylabs/fabric#3810" }, error: undefined },
		{ name: "a URL", change: { evidence: "https://github.com/o/svc/actions/runs/9" }, error: undefined },
		{ name: "a host path", change: { evidence: "github.com/o/svc" }, error: undefined },
		{ name: "an event of the log it supersedes", change: { evidence: "supersedes event 3f9c2a1e" }, error: undefined },
		{ name: "an event by its full id", change: { evidence: "event 3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f" }, error: undefined },
		{ name: "several qualified artifacts", change: { evidence: "fabric@01389422fc, fabric:tools/ctx.py:40" }, error: undefined },
		{ name: "a bare commit", change: { evidence: "ce4efb1cd7" }, error: /ce4efb1cd7.*repo@sha/ },
		{ name: "a bare commit among others", change: { evidence: "fabric#3810 01389422fc" }, error: /01389422fc/ },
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
	it("names an event by its first 8 characters", () => assert.equal(shortId("3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f"), "3f9c2a1e"));
});

describe("checkEventRefs", () => {
	const log = ["3f9c2a1e-0b4d-4c1a-9e2f-7a6b5c4d3e2f", "3f9d0000-0b4d-4c1a-9e2f-7a6b5c4d3e2f"].map((id) => JSON.stringify({ id, type: "decided", actor: {} })).join("\n") + "\nnot json\n";
	const rows: { evidence: string; error: RegExp | undefined }[] = [
		{ evidence: "fabric@ce4efb1cd7", error: undefined },
		{ evidence: "supersedes event 3f9c2a1e", error: undefined },
		{ evidence: "event 3f9d0000-0b4d-4c1a-9e2f-7a6b5c4d3e2f, fabric@ce4efb1", error: undefined },
		{ evidence: "event 3f9c (supersedes)", error: undefined },
		{ evidence: "event deadbeef", error: /deadbeef names no event/ },
		{ evidence: "event 3f9", error: /3f9 names no event/ },
		{ evidence: "event 3f9", error: /at least its first 8/ },
		{ evidence: "event 3f9c2a1e, event 7", error: /event 7 names no event/ },
	];
	for (const { evidence, error } of rows) {
		it(`${error ? "refuses" : "takes"} ${evidence}`, () => {
			const got = checkEventRefs(evidence, log);
			if (!error) return assert.equal(got, undefined);
			assert.match(got ?? "", error);
		});
	}
	it("refuses a prefix that names two events", () => {
		const two = ["3f9caaaa", "3f9cbbbb"].map((id) => JSON.stringify({ id, type: "decided", actor: {} })).join("\n");
		assert.match(checkEventRefs("event 3f9c", two) ?? "", /names 2 events/);
	});
});

describe("readLog", () => {
	const agent = (session: string) => ({ kind: "agent", session, session_id: "x" });
	const human = { kind: "human", user: "reuben" };
	const d = (id: string, session: string, decision: string) => ({ id, ts: "2026-12-10T09:00:00.000Z", type: "decided", actor: agent(session), phase: "code", decision, evidence: "o/r#1", result: "ok" });
	const log = [
		d("aaaa1111-x", "main", "one region"),
		d("bbbb2222-x", "sa-1", "new repo"),
		{ id: "cccc3333-x", ts: "2026-12-10T10:00:00.000Z", type: "annotated", actor: human, event: "aaaa1111-x", verdict: "bad", comment: "" },
		{ id: "dddd4444-x", ts: "2026-12-10T10:01:00.000Z", type: "commented", actor: human, comment: "ship it" },
		{ id: "eeee5555-x", ts: "2026-12-10T10:02:00.000Z", type: "annotated", actor: human, event: "bbbb2222-x", verdict: null, comment: "why?" },
	]
		.map((e) => JSON.stringify(e))
		.concat(["not json", JSON.stringify({ ts: "old", decision: "untyped" })])
		.join("\n");
	const body = (filter: Parameters<typeof readLog>[1]) => readLog(log, filter).split("\n").slice(1);
	it("puts each annotation under its event, and counts the events", () => {
		const out = readLog(log, {});
		assert.match(out, /^5 events in the log; 3 shown\./);
		assert.deepEqual(body({}), [
			"aaaa1111 2026-12-10 09:00 decided by main [code]: one region | evidence: o/r#1 | result: ok",
			"  cccc3333 2026-12-10 10:00 bad from reuben on aaaa1111",
			"bbbb2222 2026-12-10 09:00 decided by sa-1 [code]: new repo | evidence: o/r#1 | result: ok",
			"  eeee5555 2026-12-10 10:02 neutral from reuben on bbbb2222: why?",
			"dddd4444 2026-12-10 10:01 comment from reuben on the effort: ship it",
		]);
	});
	it("gives a session's decisions and the annotations on them", () => assert.deepEqual(body({ session: "sa-1" }).map((l) => l.trim().slice(0, 8)), ["bbbb2222", "eeee5555"]));
	it("gives only annotations, each with its event", () => assert.deepEqual(body({ type: "annotated" }).map((l) => l.trim().slice(0, 8)), ["aaaa1111", "cccc3333", "bbbb2222", "eeee5555"]));
	it("gives one event and the annotations on it", () => assert.deepEqual(body({ about: "aaaa" }).map((l) => l.trim().slice(0, 8)), ["aaaa1111", "cccc3333"]));
	it("gives what came after an event, with the older event an annotation is about", () =>
		assert.deepEqual(body({ since: "cccc3333" }).map((l) => l.trim().slice(0, 8)), ["dddd4444", "bbbb2222", "eeee5555"]));
	it("gives the last N", () => assert.deepEqual(body({ last: 1 }).map((l) => l.trim().slice(0, 8)), ["dddd4444"]));
	it("refuses an id that names no event", () => assert.throws(() => readLog(log, { about: "ffff" }), /ffff names no event/));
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
