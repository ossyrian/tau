import { randomUUID } from "node:crypto";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { ENTRY_TYPE, endStateOf, isFinal, transcriptOf, viewOf, workerTasks } from "./core.ts";
import type { Peer, Received, TaskView, WorkerTask } from "./core.ts";
import { RefusalError } from "./rpc.ts";
import type { Handlers } from "./rpc.ts";
import { resumeMessage, taskMessage } from "./text.ts";
import type { Transcript } from "./transcript.ts";

const PAUSED = "paused: Esc in its pane";

export type WorkerParams = { readonly pi: ExtensionAPI; readonly ctx: ExtensionContext; readonly transcript: Transcript; readonly self: Peer };

/** The side of a session that takes tasks: it runs one at a time, and answers askers on its socket. */
export class Worker {
	private readonly pi: ExtensionAPI;
	private readonly ctx: ExtensionContext;
	private readonly transcript: Transcript;
	private readonly self: Peer;

	constructor({ pi, ctx, transcript, self }: WorkerParams) {
		this.pi = pi;
		this.ctx = ctx;
		this.transcript = transcript;
		this.self = self;
	}

	private tasks(): WorkerTask[] {
		return workerTasks(this.transcript.branch());
	}

	private task(taskId: string): WorkerTask | null {
		return this.tasks().find((t) => t.received.taskId === taskId) ?? null;
	}

	private working(): WorkerTask | null {
		return this.tasks().find((t) => t.state === "working") ?? null;
	}

	/** A task's view, which says when an operator's Esc paused it: it works, but no run is going. */
	private view(task: WorkerTask): TaskView {
		const view = viewOf(task);
		const isPaused = task.state === "working" && this.ctx.isIdle() && !this.ctx.hasPendingMessages();
		return isPaused ? { ...view, activity: PAUSED } : view;
	}

	handlers(): Handlers {
		return {
			"tasks/send": (task) => this.receive(task),
			"tasks/get": ({ taskId }) => {
				const task = this.task(taskId);
				return task ? this.view(task) : null;
			},
			"tasks/transcript": ({ taskId }) => {
				const task = this.task(taskId);
				return task ? transcriptOf(task.run) : null;
			},
			"tasks/steer": ({ taskId, text }) => this.steer(taskId, text),
			"tasks/cancel": ({ taskId }) => this.cancel(taskId),
			"session/describe": () => this.self,
		};
	}

	private receive(task: Omit<Received, "kind">): TaskView {
		const known = this.task(task.taskId);
		if (known) {
			return viewOf(known);
		}
		this.transcript.record({ kind: "received", ...task });
		setImmediate(() => {
			this.startNext();
		});
		return { taskId: task.taskId, state: "submitted", notes: [], report: null, activity: null };
	}

	private steer(taskId: string, text: string): TaskView {
		const task = this.task(taskId);
		if (task?.state !== "working") {
			throw new RefusalError(`task ${taskId} is ${task?.state ?? "unknown here"}, so there is nothing to steer`);
		}
		const content = `${task.received.from.label}, about task ${taskId}:\n\n${text}`;
		this.pi.sendMessage({ customType: ENTRY_TYPE, content, display: true }, { deliverAs: "steer", triggerTurn: true });
		return viewOf(task);
	}

	private cancel(taskId: string): TaskView | null {
		const task = this.task(taskId);
		if (!task || isFinal(task.state)) {
			return task ? viewOf(task) : null;
		}
		this.transcript.record({ kind: "ended", taskId, state: "canceled" });
		if (task.state === "working") {
			this.ctx.abort();
		}
		return { ...viewOf(task), state: "canceled" };
	}

	/**
	 * The session settled, so the task it ran has ended. An aborted run does not end it: Pi aborts the run
	 * when it shuts down, and an operator may press Esc to step in. The task ends when a run settles normally.
	 */
	settled(isAborted: boolean): void {
		const working = this.working();
		if (working && isAborted) {
			return;
		}
		if (working) {
			this.transcript.record({ kind: "ended", taskId: working.received.taskId, state: endStateOf(working.run) });
		}
		this.startNext();
	}

	/** On start: carry on with a task a restart interrupted, or start the next one. */
	resumeOrStartNext(): void {
		const working = this.working();
		if (working) {
			this.pi.sendMessage({ customType: ENTRY_TYPE, content: resumeMessage(working.received), display: true }, { triggerTurn: true });
			return;
		}
		this.startNext();
	}

	private startNext(): void {
		if (!this.ctx.isIdle() || this.ctx.hasPendingMessages() || this.working()) {
			return;
		}
		const next = this.tasks().find((t) => t.state === "submitted");
		if (next) {
			this.transcript.tell(taskMessage(next.received), { kind: "started", taskId: next.received.taskId });
		}
	}

	/** Tell the asker of the running task something now. Returns the asker's label. */
	note(text: string): string {
		const working = this.working();
		if (!working) {
			throw new Error("you have no task in progress, so there is no one to tell: put it in your final message");
		}
		this.transcript.record({ kind: "note", taskId: working.received.taskId, noteId: randomUUID(), text });
		return working.received.from.label;
	}
}
