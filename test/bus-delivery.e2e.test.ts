import assert from "node:assert/strict";
import * as path from "node:path";
import { describe, it } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { recordOf } from "../pi-config/agent/extensions/bus/core.ts";
import { HAS_TOOLS, Harness, assistantTexts, customTexts, entries, isRunningTool, records, spawnPrompt, timeOf, told, until } from "./bus-harness.ts";

const SKIP = !HAS_TOOLS && "needs pi and tmux";

describe("the bus wakes the asker", { skip: SKIP, concurrency: true }, () => {
	it("with the subagent's report, soon after it ends, then stops the subagent", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: ">> think the findings\n>> sleep 1\n>> say child report: 42" }));
		const report = await until("the report", () => told(h.transcript("main"))[0]);
		const [outcome] = report.outcomes;
		assert.equal(outcome?.state, "completed");
		assert.equal(outcome?.report, "child report: 42");
		const latency = timeOf(h.transcript("main"), "told") - timeOf(h.subagentFiles()[0] ?? "", "ended");
		assert.ok(latency < 2500, `the report took ${latency}ms to reach the asker`);
		await until("main's turn on the report", () => assistantTexts(h.transcript("main")).length >= 2);
		await until("the subagent to stop", () => !h.sessions().some((s) => s.startsWith("sa-child")));
	});

	it("with a note before the subagent finishes", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: '>> tool agent_send {"text":"halfway there"}\n>> sleep 3\n>> say finished' }));
		const first = await until("the note", () => told(h.transcript("main"))[0]);
		assert.equal(first.outcomes.length, 0);
		assert.equal(first.noteIds.length, 1);
		assert.ok(customTexts(h.transcript("main")).some((text) => text.includes("halfway there")));
		const last = await until("the report", () => told(h.transcript("main")).find((r) => r.outcomes.length > 0));
		assert.equal(last.outcomes[0]?.report, "finished");
	});

	it("only once its own run ends, with every note that came meanwhile in one message", async (t) => {
		const h = new Harness(t);
		const task = '>> tool agent_send {"text":"note one"}\n>> tool agent_send {"text":"note two"}\n>> sleep 4\n>> say finished';
		h.pi("main", spawnPrompt({ task, next: ">> sleep 3\n>> say busy no more" }));
		const first = await until("the notes", () => told(h.transcript("main"))[0]);
		assert.equal(first.noteIds.length, 2);
		const main = entries(h.transcript("main"));
		const spoke = main.findIndex(
			(e) => e.type === "message" && e.message.role === "assistant" && e.message.content.some((c) => c.type === "text" && c.text === "busy no more"),
		);
		const toldAt = main.findIndex((e) => recordOf(e)?.kind === "told");
		assert.ok(spoke !== -1 && spoke < toldAt, "the notes waited for the asker's run to end");
	});

	it("with the report of a task it gave another top-level session", async (t) => {
		const h = new Harness(t);
		h.pi("peer", null);
		await until("the peer's socket", () => h.sockets().length > 0);
		h.pi("main", '>> tool agent_send {"to":"peer","text":">> say peer report"}\n>> say sent');
		const report = await until("the peer's report", () => told(h.transcript("main"))[0]?.outcomes[0]?.report);
		assert.equal(report, "peer report");
		assert.ok(h.hasSession("peer"));
	});
});

describe("the bus carries", { skip: SKIP, concurrency: true }, () => {
	it("a steer to a running subagent", async (t) => {
		const h = new Harness(t);
		h.pi(
			"main",
			spawnPrompt({ task: ">> sleep 4\n>> say not steered", next: '>> sleep 2\n>> tool agent_send {"taskId":"$TASK","text":">> say steered"}\n>> say ok' }),
		);
		const report = await until("the report", () => told(h.transcript("main"))[0]?.outcomes[0]?.report);
		assert.equal(report, "steered");
	});

	it("a long task whole, and never runs it as a slash command", async (t) => {
		const h = new Harness(t);
		const text = `/effort other\n${"x".repeat(8000)}\n>> say got it`;
		h.pi("main", spawnPrompt({ task: text }));
		await until("the report", () => told(h.transcript("main"))[0]);
		const child = h.subagentFiles()[0] ?? "";
		const received = records(child).find((r) => r.kind === "received");
		assert.equal(received?.kind === "received" && received.text, text);
		assert.ok(customTexts(child).some((c) => c.includes(text)));
	});

	it("a cancel, without waking the asker", async (t) => {
		const h = new Harness(t);
		h.pi(
			"main",
			spawnPrompt({ task: ">> sleep 30\n>> say never", persistent: true, next: '>> sleep 2\n>> tool agent_stop {"target":"$TASK"}\n>> say stopped' }),
		);
		const child = await until("the subagent's transcript", () => h.subagentFiles()[0]);
		await until("the cancel to reach the subagent", () => records(child).some((r) => r.kind === "ended" && r.state === "canceled"));
		assert.equal(told(h.transcript("main"))[0]?.outcomes[0]?.state, "canceled");
		assert.ok(!customTexts(h.transcript("main")).some((c) => c.includes("canceled task")));
	});

	it("no task from a subagent's subagent, since a subagent cannot spawn", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: '>> tool agent_spawn {"label":"grandchild","task":">> say hi"}\n>> say tried' }));
		assert.equal(await until("the report", () => told(h.transcript("main"))[0]?.outcomes[0]?.report), "tried");
		assert.equal(h.subagentFiles().length, 1);
	});

	it("nothing for a second Pi on the same transcript", async (t) => {
		const h = new Harness(t);
		h.pi("main", ">> say hello");
		await until("main's socket", () => h.sockets().length === 1);
		h.tmux("new-session", "-d", "-s", "twin", "-x", "160", "-y", "50", "-c", h.work, "--", "pi", "--session", h.transcript("main"), "--model", "puppet/puppet");
		await until("the warning", () => h.tmux("capture-pane", "-p", "-t", "twin").includes("off the bus"));
		assert.equal(h.sockets().length, 1);
	});
});

async function pressEsc(h: Harness, child: string): Promise<void> {
	h.tmux("send-keys", "-t", path.basename(child, ".jsonl"), "Escape");
	await until("the run to stop", () => !isRunningTool(child));
	await until("main's footer to show the pause", () => h.tmux("capture-pane", "-p", "-t", "main").includes("child (paused: Esc in its pane)"));
}

describe("an operator in a subagent's pane", { skip: SKIP, concurrency: true }, () => {
	it("pauses the task on Esc, and takes a correction typed seconds later as part of it", async (t) => {
		const h = new Harness(t);
		h.pi("main", spawnPrompt({ task: ">> sleep 30\n>> say never" }));
		const child = await until("the subagent to be mid-task", () => h.subagentFiles().find((f) => isRunningTool(f)));
		await pressEsc(h, child);
		await delay(4000);
		assert.equal(told(h.transcript("main")).length, 0, "the pause does not end the task");
		h.tmux("send-keys", "-t", path.basename(child, ".jsonl"), ">> say fixed by hand", "Enter");
		const outcome = await until("the report", () => told(h.transcript("main"))[0]?.outcomes[0]);
		assert.deepEqual([outcome.state, outcome.report], ["completed", "fixed by hand"]);
	});
});
