import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { describe, it } from "node:test";
import type { TestContext } from "node:test";
import type { TaskView } from "./core.ts";
import { RefusalError, call, serve } from "./rpc.ts";
import type { Handlers } from "./rpc.ts";

function socketIn(t: TestContext): string {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "bus-rpc-"));
	t.after(() => {
		fs.rmSync(dir, { recursive: true, force: true });
	});
	return path.join(dir, "s.sock");
}

function working(taskId: string): TaskView {
	return { taskId, state: "working", notes: [], report: null, activity: null };
}

const handlers: Handlers = {
	"tasks/send": ({ taskId, text }) => ({ ...working(taskId), report: text }),
	"tasks/get": ({ taskId }) => (taskId === "known" ? working(taskId) : null),
	"tasks/transcript": () => null,
	"tasks/steer": () => {
		throw new RefusalError("task t1 is not running");
	},
	"tasks/cancel": () => null,
	"session/describe": () => ({ file: "/s/w.jsonl", label: "worker" }),
};

describe("rpc", () => {
	it("returns the handler's result to the caller", async (t) => {
		const socket = socketIn(t);
		const server = await serve(socket, handlers);
		try {
			assert.deepEqual(await call({ socket, method: "tasks/get", params: { taskId: "known" } }), { kind: "ok", result: working("known") });
			assert.deepEqual(await call({ socket, method: "tasks/get", params: { taskId: "other" } }), { kind: "ok", result: null });
		} finally {
			server.close();
		}
	});

	it("carries a large message whole", async (t) => {
		const socket = socketIn(t);
		const server = await serve(socket, handlers);
		const text = "line\n".repeat(400_000);
		try {
			const res = await call({ socket, method: "tasks/send", params: { taskId: "t1", from: { file: "/a", label: "a" }, text } });
			assert.equal(res.kind === "ok" && res.result.report, text);
		} finally {
			server.close();
		}
	});

	it("passes a refusal to the caller", async (t) => {
		const socket = socketIn(t);
		const server = await serve(socket, handlers);
		try {
			assert.deepEqual(await call({ socket, method: "tasks/steer", params: { taskId: "t1", text: "x" } }), {
				kind: "refused",
				message: "task t1 is not running",
			});
		} finally {
			server.close();
		}
	});
});

describe("an unreachable session", () => {
	it("counts a session with no socket as unreachable", async (t) => {
		const res = await call({ socket: socketIn(t), method: "session/describe", params: {} });
		assert.equal(res.kind, "unreachable");
	});

	it("counts a socket left by a dead session as unreachable", async (t) => {
		const socket = socketIn(t);
		const child = spawn(process.execPath, ["-e", `require("node:net").createServer().listen(${JSON.stringify(socket)}, () => console.log("up"))`]);
		await once(child.stdout, "data");
		child.kill("SIGKILL");
		await once(child, "exit");
		assert.ok(fs.existsSync(socket));
		const res = await call({ socket, method: "session/describe", params: {} });
		assert.equal(res.kind, "unreachable");
	});
});
