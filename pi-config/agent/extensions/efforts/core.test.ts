import assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { describe, it } from "node:test";
import { assignedLog, checkEntry, effortName, effortSource, guardBash, guardPath, rowsFor } from "./core.ts";

const HOME = "/home/pi";
const entry = { phase: "infra", decision: "one region", evidence: "infra/main.tf:4", result: "applied" };
const at = new Date("2026-12-10T09:00:00Z");

describe("effortSource", () => {
	it("is the session itself", () => assert.equal(effortSource({}, "main"), "main"));
	it("is the spawner's session for a subagent", () => assert.equal(effortSource({ TAU_EFFORT_FROM: "main" }, "sa-1"), "main"));
	it("is nothing outside tmux", () => assert.equal(effortSource({}, undefined), undefined));
});

describe("assignedLog", () => {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "effort-"));
	fs.writeFileSync(path.join(dir, "main"), "2026-12-10-new-service.jsonl\n");
	fs.writeFileSync(path.join(dir, "odd"), "../../etc/passwd\n");
	it("reads the session's log", () => assert.equal(assignedLog(dir, "main"), "2026-12-10-new-service.jsonl"));
	it("is nothing for a session with no effort", () => assert.equal(assignedLog(dir, "other"), undefined));
	it("refuses a state file that is not a log's name", () => assert.equal(assignedLog(dir, "odd"), undefined));
	it("refuses a session name that climbs out", () => assert.equal(assignedLog(dir, "../main"), undefined));
	it("names the effort", () => assert.equal(effortName("2026-12-10-new-service.jsonl"), "new-service"));
});

describe("checkEntry", () => {
	const rows: { name: string; change: Partial<typeof entry>; error: RegExp | undefined }[] = [
		{ name: "a good entry", change: {}, error: undefined },
		{ name: "an empty evidence", change: { evidence: " " }, error: /evidence/ },
		{ name: "a decision that is prose", change: { decision: "x".repeat(161) }, error: /decision.*160/ },
		{ name: "a line break", change: { result: "ok\nmore" }, error: /one line/ },
		{ name: "a phase that is not a word", change: { phase: "Infra Work" }, error: /phase/ },
		{ name: "the reserved start phase", change: { phase: "start" }, error: /start/ },
	];
	for (const { name, change, error } of rows) {
		it(`${error ? "refuses" : "takes"} ${name}`, () => {
			const got = checkEntry({ ...entry, ...change });
			if (!error) return assert.equal(got, undefined);
			assert.match(got ?? "", error);
		});
	}
});

describe("rowsFor", () => {
	const mine = { session: "main", sessionId: "a1", now: at };
	const line = (o: object) => JSON.stringify(o);
	it("writes one row on an empty log, with the session and its id", () => {
		const rows = rowsFor("", entry, mine).map((r) => JSON.parse(r));
		assert.deepEqual(rows, [{ ts: at.toISOString(), session: "main", session_id: "a1", ...entry }]);
	});
	it("writes one row after the session's own", () => {
		const log = line({ ts: "2026-12-10T08:00:00Z", session: "main", session_id: "a1", ...entry }) + "\n";
		assert.equal(rowsFor(log, entry, mine).length, 1);
	});
	it("starts with a start row after another session's rows, naming their times", () => {
		const log =
			line({ ts: "2026-12-10T07:00:00Z", session: "main", session_id: "a1", ...entry }) + "\n" +
			line({ ts: "2026-12-10T07:30:00Z", session: "old", session_id: "z9", ...entry }) + "\n" +
			"not json\n" +
			line({ ts: "2026-12-10T08:00:00Z", session: "sa-1", session_id: "b2", ...entry }) + "\n";
		const [start, row] = rowsFor(log, entry, mine).map((r) => JSON.parse(r));
		assert.equal(start.phase, "start");
		assert.equal(start.session_id, "a1");
		assert.match(start.result, /2026-12-10T07:30:00Z.*2026-12-10T08:00:00Z/);
		assert.match(start.evidence, /main.*a1/);
		assert.equal(row.phase, "infra");
	});
	it("starts with a start row when a reused session name has a new id", () => {
		const log = line({ ts: "2026-12-10T08:00:00Z", session: "main", session_id: "old-run", ...entry }) + "\n";
		assert.equal(JSON.parse(rowsFor(log, entry, mine)[0]).phase, "start");
	});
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
	];
	for (const { command, blocked } of bash) {
		it(`${blocked ? "blocks" : "allows"} ${command}`, () => {
			const reason = guardBash(command, HOME);
			assert.equal(reason !== undefined, blocked);
			if (blocked) assert.match(reason ?? "", /effort_log/);
		});
	}
	it("blocks writing or editing a log", () => assert.match(guardPath("~/efforts/x.jsonl", HOME) ?? "", /append-only/));
	it("allows other paths", () => assert.equal(guardPath("/workspace/repo/a.go", HOME), undefined));
});
