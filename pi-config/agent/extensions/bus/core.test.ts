import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { randomUUID } from "node:crypto";
import { askerLedger, MAX_RESPAWNS, planTask, viewOf, workerTasks } from "./core.ts";
import type { Agent, BusRecord, Entry, Observation, Sent, TaskView } from "./core.ts";
import { launchArgs, socketPath, tmuxName } from "./launch.ts";
import { PREVIEW_CHARS, updateMessage } from "./text.ts";

function bus(data: Readonly<Record<string, unknown>> | BusRecord): Entry {
	return { type: "custom", customType: "bus", data, id: randomUUID(), parentId: null, timestamp: "2026-12-11T00:00:00Z" };
}

type Call = { readonly name: string; readonly args: Readonly<Record<string, string>> };
type Said = { readonly text?: string; readonly call?: Call; readonly error?: string };

function said({ text, call, error }: Said): Entry {
	const content = [
		...(text === undefined ? [] : [{ type: "text" as const, text }]),
		...(call ? [{ type: "toolCall" as const, id: randomUUID(), name: call.name, arguments: call.args }] : []),
	];
	return {
		type: "message",
		id: randomUUID(),
		parentId: null,
		timestamp: "2026-12-11T00:00:00Z",
		message: {
			role: "assistant",
			content,
			api: "faux",
			provider: "faux",
			model: "faux",
			usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } },
			stopReason: error === undefined ? "stop" : "error",
			...(error === undefined ? {} : { errorMessage: error }),
			timestamp: 0,
		},
	};
}

const MAIN = "/s/main.jsonl";
const CHILD = { file: "/s/child.jsonl", label: "builder" };

function sent(taskId: string): Sent {
	return { kind: "sent", taskId, from: MAIN, to: CHILD, text: `do ${taskId}` };
}

function received(taskId: string): BusRecord {
	return { kind: "received", taskId, from: { file: MAIN, label: "main" }, text: `do ${taskId}` };
}

function workerView(branch: readonly Entry[], taskId: string): TaskView | null {
	const task = workerTasks(branch).find((t) => t.received.taskId === taskId);
	return task ? viewOf(task) : null;
}

function reachable(view: TaskView | null): Observation {
	return { kind: "reachable", view };
}
type DownParams = { readonly view: TaskView | null; readonly isTmuxAlive: boolean; readonly downForMs: number };

function down({ view, isTmuxAlive, downForMs }: DownParams): Observation {
	return { kind: "unreachable", view, isTmuxAlive, downForMs };
}

function taskView(fields: Partial<TaskView> & Pick<TaskView, "state">): TaskView {
	return { taskId: "t1", notes: [], report: null, activity: null, ...fields };
}

const agent: Agent = {
	file: CHILD.file,
	label: "builder",
	tmuxSession: "sa-builder-ab12",
	cwd: "/workspace",
	persistent: false,
	launch: { model: "anthropic/claude", tools: null, skills: [], systemPrompt: null, effort: false },
};

describe("askerLedger", () => {
	it("keeps a task open until the asker has been told its outcome", () => {
		const ledger = askerLedger(
			[bus(sent("t1")), bus(sent("t2")), bus({ kind: "told", outcomes: [{ taskId: "t1", state: "completed", report: "ok" }], noteIds: ["n1"] })],
			MAIN,
		);
		assert.deepEqual(
			ledger.open.map((t) => t.taskId),
			["t2"],
		);
		assert.equal(ledger.told.get("t1")?.report, "ok");
		assert.ok(ledger.toldNotes.has("n1"));
	});

	it("reads a record from the details of the bus message that told the model", () => {
		const told: Entry = {
			type: "custom_message",
			customType: "bus",
			content: "builder completed task t1",
			display: true,
			details: { kind: "told", outcomes: [{ taskId: "t1", state: "completed", report: "ok" }], noteIds: [] },
			id: "m1",
			parentId: null,
			timestamp: "2026-12-11T00:00:00Z",
		};
		const branch = [bus(sent("t1")), told];
		assert.deepEqual(askerLedger(branch, MAIN).open, []);
	});

	it("leaves a fork's source tasks to the source", () => {
		const branch = [bus(sent("t1"))];
		assert.deepEqual(askerLedger(branch, "/s/fork.jsonl").open, []);
	});

	it("skips an entry that does not hold a valid record", () => {
		assert.deepEqual(askerLedger([bus({ kind: "sent", taskId: 7 })], MAIN).open, []);
	});
});

const WORKER_ROWS: { name: string; branch: Entry[]; state: TaskView["state"]; report: string | null }[] = [
	{ name: "a received task waits", branch: [bus(received("t1"))], state: "submitted", report: null },
	{
		name: "a started task works",
		branch: [bus(received("t1")), bus({ kind: "started", taskId: "t1" }), said({ text: "on it" })],
		state: "working",
		report: null,
	},
	{
		name: "an ended task reports its last text, not an earlier one",
		branch: [
			bus(received("t1")),
			bus({ kind: "started", taskId: "t1" }),
			said({ text: "the findings" }),
			said({ text: "done" }),
			bus({ kind: "ended", taskId: "t1", state: "completed" }),
		],
		state: "completed",
		report: "done",
	},
	{
		name: "a run that ended on an error reports the error",
		branch: [
			bus(received("t1")),
			bus({ kind: "started", taskId: "t1" }),
			said({ error: "rate limited" }),
			bus({ kind: "ended", taskId: "t1", state: "failed" }),
		],
		state: "failed",
		report: "rate limited",
	},
];

describe("workerTasks", () => {
	for (const row of WORKER_ROWS) {
		it(row.name, () => {
			const v = workerView(row.branch, "t1");
			assert.equal(v?.state, row.state);
			assert.equal(v?.report, row.report);
		});
	}

	it("keeps each task's run to its own entries", () => {
		const branch = [
			bus(received("t1")),
			bus(received("t2")),
			bus({ kind: "started", taskId: "t1" }),
			said({ text: "one" }),
			bus({ kind: "ended", taskId: "t1", state: "completed" }),
			bus({ kind: "started", taskId: "t2" }),
			said({ text: "two", call: { name: "bash", args: { command: "npm test\nmore" } } }),
		];
		const [one, two] = workerTasks(branch);
		assert.equal(one?.run.length, 1);
		assert.equal(workerView(branch, "t2")?.activity, "bash: npm test");
		assert.equal(two?.state, "working");
	});

	it("collects the notes the worker sent", () => {
		const branch = [bus(received("t1")), bus({ kind: "started", taskId: "t1" }), bus({ kind: "note", taskId: "t1", noteId: "n1", text: "found it" })];
		assert.deepEqual(workerView(branch, "t1")?.notes, [{ noteId: "n1", text: "found it" }]);
	});

	it("knows nothing of a task it never received", () => {
		const branch = [bus(received("t1"))];
		assert.equal(workerView(branch, "t9"), null);
	});
});

const PLAN_ROWS: { name: string; observation: Observation; isSpawned?: boolean; respawns?: number; toldNotes?: string[]; steps: string[] }[] = [
	{ name: "sends a task the worker does not have", observation: reachable(null), steps: ["send"] },
	{ name: "waits while the worker works", observation: reachable(taskView({ state: "working" })), steps: [] },
	{ name: "tells the outcome of a finished task", observation: reachable(taskView({ state: "completed", report: "r" })), steps: ["tell-outcome"] },
	{
		name: "tells new notes, then the outcome",
		observation: reachable(taskView({ state: "completed", notes: [{ noteId: "n1", text: "x" }] })),
		steps: ["tell-notes", "tell-outcome"],
	},
	{
		name: "does not tell a note twice",
		observation: reachable(taskView({ state: "working", notes: [{ noteId: "n1", text: "x" }] })),
		toldNotes: ["n1"],
		steps: [],
	},
	{
		name: "takes the outcome from a dead worker's transcript",
		observation: down({ view: taskView({ state: "completed" }), isTmuxAlive: false, downForMs: 0 }),
		steps: ["tell-outcome"],
	},
	{ name: "waits for a reloading worker", observation: down({ view: taskView({ state: "working" }), isTmuxAlive: true, downForMs: 3000 }), steps: [] },
	{
		name: "starts again a worker whose tmux session is gone",
		observation: down({ view: taskView({ state: "working" }), isTmuxAlive: false, downForMs: 0 }),
		steps: ["respawn"],
	},
	{ name: "starts again a worker that stays unreachable", observation: down({ view: null, isTmuxAlive: true, downForMs: 10_000 }), steps: ["respawn"] },
	{
		name: "fails the task after the last restart",
		observation: down({ view: taskView({ state: "working" }), isTmuxAlive: false, downForMs: 0 }),
		respawns: MAX_RESPAWNS,
		steps: ["tell-outcome"],
	},
	{
		name: "fails a task to a session it did not spawn once it is gone",
		observation: down({ view: taskView({ state: "working" }), isTmuxAlive: false, downForMs: 10_000 }),
		isSpawned: false,
		steps: ["tell-outcome"],
	},
	{
		name: "waits for a session it did not spawn during the grace",
		observation: down({ view: taskView({ state: "working" }), isTmuxAlive: false, downForMs: 3000 }),
		isSpawned: false,
		steps: [],
	},
];

describe("planTask", () => {
	for (const row of PLAN_ROWS) {
		it(row.name, () => {
			const steps = planTask({
				task: sent("t1"),
				isSpawned: row.isSpawned ?? true,
				observation: row.observation,
				respawns: row.respawns ?? 0,
				toldNotes: new Set(row.toldNotes),
			});
			assert.deepEqual(
				steps.map((s) => s.kind),
				row.steps,
			);
		});
	}

	it("tells a failure when the restarts run out", () => {
		const [step] = planTask({
			task: sent("t1"),
			isSpawned: true,
			observation: down({ view: null, isTmuxAlive: false, downForMs: 0 }),
			respawns: MAX_RESPAWNS,
			toldNotes: new Set(),
		});
		assert.equal(step?.kind === "tell-outcome" && step.outcome.state, "failed");
	});
});

describe("launchArgs", () => {
	it("passes no credential to the agent's environment", () => {
		const args = launchArgs({ agent, parentFile: MAIN, effortChain: "main@1" });
		const env = args.flatMap((a, i) => (args[i - 1] === "-e" ? [a.split("=")[0]] : []));
		assert.deepEqual(env, ["TAU_PARENT_SESSION", "TAU_EFFORT_FROM"]);
	});

	it("shares the effort only when the spawner chose to", () => {
		for (const effort of [true, false]) {
			const args = launchArgs({ agent: { ...agent, launch: { ...agent.launch, effort } }, parentFile: MAIN, effortChain: "main@1" });
			assert.equal(args.includes("TAU_EFFORT_FROM=main@1"), effort);
		}
	});

	it("opens the agent's own transcript, so a restart resumes it", () => {
		const args = launchArgs({ agent, parentFile: MAIN, effortChain: "" });
		assert.equal(args[args.indexOf("--session") + 1], CHILD.file);
	});
});

describe("updateMessage", () => {
	it("cuts a long report to a preview that points at the rest", () => {
		const report = "x".repeat(PREVIEW_CHARS * 2);
		const text = updateMessage([{ kind: "outcome", from: "builder", task: "do t1", outcome: { taskId: "t1", state: "completed", report } }]);
		assert.ok(text.length < report.length);
		assert.match(text, /agent_read/u);
	});
});

describe("names", () => {
	it("gives each transcript its own short socket", () => {
		assert.notEqual(socketPath("/d", "/a.jsonl"), socketPath("/d", "/b.jsonl"));
		assert.ok(socketPath("/home/someone/.cache/tau-bus", "/x".repeat(200)).length < 100);
	});

	it("makes a tmux-safe session name that tau lists as a subagent", () => {
		assert.equal(tmuxName("Arena: build #2", "ab12"), "sa-arena-build-2-ab12");
	});
});
