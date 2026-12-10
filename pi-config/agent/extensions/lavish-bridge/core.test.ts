import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { blockedCommand, createWatcher, parsePoll, portInSpec, reviewUrl, type PollRun, type StopReason } from "./core.ts";

const FILE = "/workspace/deck.html";

const feedbackOut = (extra = "") =>
	`session:\n  file: ${FILE}\n  status: feedback\n${extra}prompts[1]{text}:\n  Make the title bigger\nnext_step: "run lavish-axi poll yourself"\ndom_snapshot: ""\n`;

describe("parsePoll", () => {
	const rows: { name: string; run: PollRun; expected: ReturnType<typeof parsePoll> }[] = [
		{
			name: "feedback keeps the prompts and drops next_step",
			run: { stdout: feedbackOut(), code: 0 },
			expected: {
				kind: "feedback",
				ended: false,
				text: `session:\n  file: ${FILE}\n  status: feedback\nprompts[1]{text}:\n  Make the title bigger`,
			},
		},
		{
			name: "final feedback before Send & End is flagged as ended",
			run: { stdout: feedbackOut("  session_ended: true\n  ended_by: user\n"), code: 0 },
			expected: {
				kind: "feedback",
				ended: true,
				text: `session:\n  file: ${FILE}\n  status: feedback\n  session_ended: true\n  ended_by: user\nprompts[1]{text}:\n  Make the title bigger`,
			},
		},
		{
			name: "ended session",
			run: { stdout: `session:\n  file: ${FILE}\n  status: ended\n  ended_by: user\n`, code: 0 },
			expected: { kind: "ended" },
		},
		{
			name: "browser_disconnected",
			run: { stdout: `session:\n  file: ${FILE}\n  status: browser_disconnected\n`, code: 0 },
			expected: { kind: "disconnected" },
		},
		{
			name: "waiting is not a failure",
			run: { stdout: `session:\n  file: ${FILE}\n  status: waiting\n`, code: 0 },
			expected: { kind: "waiting" },
		},
		{
			name: "a listener already active is an error",
			run: { stdout: `error: "already has an active poll listener"\ncode: LISTENER_ACTIVE\n`, code: 1 },
			expected: { kind: "error", reason: "LISTENER_ACTIVE" },
		},
		{
			name: "no output and a signal exit is an error",
			run: { stdout: "", code: null },
			expected: { kind: "error", reason: "poll exited with code null" },
		},
	];
	for (const row of rows) {
		it(row.name, () => assert.deepEqual(parsePoll(row.run), row.expected));
	}
});

describe("portInSpec", () => {
	const rows = [
		{ port: 8409, spec: "8400-8409", expected: true },
		{ port: 8410, spec: "8400-8409", expected: false },
		{ port: 5173, spec: "5173,8400-8409", expected: true },
		{ port: 8405, spec: "5173, 8400-8409", expected: true },
		{ port: 4387, spec: "8400-8409", expected: false },
		{ port: 4387, spec: "", expected: false },
	];
	for (const { port, spec, expected } of rows) {
		it(`${port} in ${JSON.stringify(spec)}`, () => assert.equal(portInSpec(port, spec), expected));
	}
});

describe("reviewUrl", () => {
	const rows = [
		{
			name: "swaps the host for localhost and keeps the port",
			out: 'session:\n  file: /w/a.html\n  url: "http://box.example.ts.net:8409/session/abc123"\n  status: opened\n',
			expected: { url: "http://localhost:8409/session/abc123", port: 8409 },
		},
		{ name: "no url line", out: "session:\n  status: opened\n", expected: undefined },
	];
	for (const { name, out, expected } of rows) {
		it(name, () => assert.deepEqual(reviewUrl(out), expected));
	}
});

/** A scripted poller: each call takes the next result, then waits for abort once the script runs out. */
function scripted(results: PollRun[]) {
	let calls = 0;
	const run = (_file: string, signal: AbortSignal): Promise<PollRun> => {
		const next = results[calls++];
		if (next) return Promise.resolve(next);
		return new Promise((resolve) => signal.addEventListener("abort", () => resolve({ stdout: "", code: null })));
	};
	return { run, calls: () => calls };
}

function harness(results: PollRun[], maxFailures = 3) {
	const poller = scripted(results);
	const feedback: { text: string; ended: boolean }[] = [];
	const stops: StopReason[] = [];
	const watcher = createWatcher({
		run: poller.run,
		onFeedback: (_file, text, ended) => feedback.push({ text, ended }),
		onStop: (_file, reason) => stops.push(reason),
		sleep: async () => {},
		maxFailures,
	});
	const settle = () => new Promise((r) => setImmediate(r));
	return { watcher, feedback, stops, calls: poller.calls, settle };
}

const fb = (text: string): PollRun => ({ stdout: feedbackOut().replace("Make the title bigger", text), code: 0 });
const ended: PollRun = { stdout: `session:\n  status: ended\n`, code: 0 };
const disconnected: PollRun = { stdout: `session:\n  status: browser_disconnected\n`, code: 0 };
const failed: PollRun = { stdout: "error: boom\ncode: UNKNOWN\n", code: 1 };

describe("watcher", () => {
	it("delivers each feedback and polls again", async () => {
		const h = harness([fb("one"), fb("two")]);
		h.watcher.start(FILE);
		await h.settle();
		assert.deepEqual(
			h.feedback.map((f) => f.text.includes("one") || f.text.includes("two")),
			[true, true],
		);
		assert.equal(h.calls(), 3); // third poll is waiting for more
		assert.deepEqual(h.watcher.list(), [FILE]);
		h.watcher.stopAll();
	});

	it("stops after the final feedback of an ended session", async () => {
		const h = harness([feedbackRunEnded()]);
		h.watcher.start(FILE);
		await h.settle();
		assert.equal(h.feedback.length, 1);
		assert.equal(h.feedback[0]?.ended, true);
		assert.deepEqual(h.stops, ["ended"]);
		assert.deepEqual(h.watcher.list(), []);
	});

	it("stops when the session ended with no feedback", async () => {
		const h = harness([ended]);
		h.watcher.start(FILE);
		await h.settle();
		assert.deepEqual(h.stops, ["ended"]);
		assert.equal(h.feedback.length, 0);
	});

	it("stops without re-polling when the browser disconnects", async () => {
		const h = harness([disconnected]);
		h.watcher.start(FILE);
		await h.settle();
		assert.deepEqual(h.stops, ["disconnected"]);
		assert.equal(h.calls(), 1);
	});

	it("gives up after maxFailures errors in a row", async () => {
		const h = harness([failed, failed, failed]);
		h.watcher.start(FILE);
		await h.settle();
		assert.deepEqual(h.stops, ["failing"]);
		assert.equal(h.calls(), 3);
	});

	it("a success resets the failure count", async () => {
		const h = harness([failed, failed, fb("ok"), failed, failed]);
		h.watcher.start(FILE);
		await h.settle();
		assert.deepEqual(h.stops, []);
		assert.equal(h.feedback.length, 1);
		h.watcher.stopAll();
	});

	it("start returns false for a file already watched", async () => {
		const h = harness([]);
		assert.equal(h.watcher.start(FILE), true);
		assert.equal(h.watcher.start(FILE), false);
		h.watcher.stopAll();
	});

	it("stop ends the loop without reporting a stop reason", async () => {
		const h = harness([]);
		h.watcher.start(FILE);
		await h.settle();
		h.watcher.stop(FILE);
		await h.settle();
		assert.deepEqual(h.watcher.list(), []);
		assert.deepEqual(h.stops, []);
	});
});

function feedbackRunEnded(): PollRun {
	return { stdout: feedbackOut("  session_ended: true\n"), code: 0 };
}

describe("blockedCommand", () => {
	const rows: { command: string; blocked: RegExp | undefined }[] = [
		{ command: "lavish-axi poll /workspace/deck.html", blocked: /lavish_open owns the poll/ },
		{ command: "cd /workspace && lavish-axi poll deck.html", blocked: /lavish_open owns the poll/ },
		{ command: "lavish-axi share deck.html", blocked: /lavish-axi export/ },
		{ command: "lavish-axi reply deck.html --agent-reply 'done'", blocked: undefined },
		{ command: "lavish-axi playbook slides", blocked: undefined },
	];
	for (const { command, blocked } of rows) {
		it(`${blocked ? "blocks" : "allows"} ${command}`, () => {
			const reason = blockedCommand(command);
			if (!blocked) return assert.equal(reason, undefined);
			assert.match(reason ?? "", blocked);
		});
	}
});
