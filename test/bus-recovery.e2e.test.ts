import assert from "node:assert/strict";
import * as path from "node:path";
import { describe, it } from "node:test";
import { HAS_TOOLS, Harness, assistantTexts, customTexts, isRunningTool, records, spawnPrompt, told, until } from "./bus-harness.ts";

const SKIP = !HAS_TOOLS && "needs pi and tmux";
const SLOW_TASK = ">> sleep 30\n>> say never";

async function killWhenRunning(h: Harness, name: string): Promise<void> {
	await until("the subagent to run", () => h.hasSession(name));
	h.tmux("kill-session", "-t", `=${name}`);
	await until("the subagent to die", () => !h.hasSession(name));
}

describe("after a container restart, the resumed asker", { skip: SKIP, concurrency: true }, () => {
	it("starts its interrupted subagent again, which carries on with the task", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: SLOW_TASK }));
		const child = await until("the subagent to be mid-task", () => h.subagentFiles().find((f) => isRunningTool(f)));
		h.restartContainer();
		h.pi("main", null);
		const outcome = await until("the report after the restart", () => told(h.transcript("main"))[0]?.outcomes[0]);
		assert.equal(outcome.state, "completed");
		assert.ok(customTexts(child).some((c) => c.includes("A restart interrupted your work")));
		assert.equal(records(child).filter((r) => r.kind === "received").length, 1);
	});

	it("takes the report from the transcript of a subagent that finished while it was down", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: ">> sleep 3\n>> say done while you were away" }));
		const child = await until("the subagent to start", () => h.subagentFiles().find((f) => records(f).some((r) => r.kind === "started")));
		h.tmux("kill-session", "-t", "=main");
		await until("the subagent to finish", () => records(child).some((r) => r.kind === "ended"));
		h.restartContainer();
		h.pi("main", null);
		const report = await until("the report", () => told(h.transcript("main"))[0]?.outcomes[0]?.report);
		assert.equal(report, "done while you were away");
		assert.ok(!customTexts(child).some((c) => c.includes("A restart interrupted")));
	});

	it("starts a stopped persistent subagent again, with its context, for its next task", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: ">> say first", persistent: true }));
		await until("the first report", () => told(h.transcript("main"))[0]);
		const child = h.subagentFiles()[0] ?? "";
		assert.ok(h.hasSession(path.basename(child, ".jsonl")), "a persistent subagent stays after its task");
		h.restartContainer();
		h.pi("main", '>> tool agent_send {"to":"child","text":">> say second"}\n>> say sent');
		const second = await until("the second report", () => told(h.transcript("main"))[1]?.outcomes[0]?.report);
		assert.equal(second, "second");
		assert.deepEqual(
			assistantTexts(child).filter((text) => text !== "done"),
			["first", "second"],
		);
	});
});

describe("while the asker runs, the bus", { skip: SKIP, concurrency: true }, () => {
	it("starts a subagent again when it crashes mid-task", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: SLOW_TASK }));
		const child = await until("the subagent to be mid-task", () => h.subagentFiles().find((f) => isRunningTool(f)));
		h.tmux("kill-session", "-t", `=${path.basename(child, ".jsonl")}`);
		const outcome = await until("the report", () => told(h.transcript("main"))[0]?.outcomes[0]);
		assert.equal(outcome.state, "completed");
		assert.ok(customTexts(child).some((c) => c.includes("A restart interrupted your work")));
	});

	it("fails the task, and says why, when the subagent keeps dying", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: SLOW_TASK }));
		const name = path.basename(await until("the subagent's transcript", () => h.subagentFiles()[0]), ".jsonl");
		await killWhenRunning(h, name);
		await killWhenRunning(h, name);
		await killWhenRunning(h, name);
		const outcome = await until("the failure", () => told(h.transcript("main"))[0]?.outcomes[0]);
		assert.equal(outcome.state, "failed");
		assert.match(outcome.report, /did not start again after 2 restarts/u);
	});

	it("fails a task to a top-level session that quits before it answers", async (t) => {
		const h = new Harness(t);
		h.pi("peer", null);
		await until("the peer's socket", () => h.sockets().length > 0);
		h.pi("main", '>> tool agent_send {"to":"peer","text":">> sleep 30\\n>> say too late"}\n>> say sent');
		await until("the peer to be mid-task", () => isRunningTool(h.transcript("peer")));
		h.tmux("kill-session", "-t", "=peer");
		const outcome = await until("the failure", () => told(h.transcript("main"))[0]?.outcomes[0]);
		assert.equal(outcome.state, "failed");
		assert.match(outcome.report, /peer ended before it finished/u);
	});
});
