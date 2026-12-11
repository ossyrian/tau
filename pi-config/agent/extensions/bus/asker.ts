import { randomUUID } from "node:crypto";
import type { ExtensionContext } from "@earendil-works/pi-coding-agent";
import { chainFor, tmuxIdentity } from "../efforts/core.ts";
import type { BusConfig } from "./config.ts";
import { askerLedger, planTask, recordOf, transcriptOf, viewOf } from "./core.ts";
import type { Agent, AskerLedger, Observation, Outcome, Peer, Sent, Step } from "./core.ts";
import { socketsIn, sweepSubagents, transcriptTask } from "./disk.ts";
import { agentFile, hasTmuxSession, killTmuxSession, socketPath, startAgent, tmuxName } from "./launch.ts";
import { call } from "./rpc.ts";
import { updateMessage } from "./text.ts";
import type { Update } from "./text.ts";
import type { Transcript } from "./transcript.ts";

const READ_CAP = 50_000;

export type AskerParams = { readonly ctx: ExtensionContext; readonly transcript: Transcript; readonly self: Peer; readonly config: BusConfig };

export type SpawnParams = {
	readonly label: string;
	readonly task: string | null;
	readonly persistent: boolean;
	readonly model: string;
	readonly tools: string | null;
	readonly skills: readonly string[];
	readonly systemPrompt: string | null;
	readonly cwd: string;
	readonly effort: boolean;
};

type Observed = { readonly task: Sent; readonly agent: Agent | null; readonly observation: Observation };
type Planned = Observed & { readonly steps: readonly Step[] };

function waitingOn({ task, observation }: Observed): string {
	const activity = observation.view?.activity ?? null;
	return activity === null ? task.to.label : `${task.to.label} (${activity})`;
}

/** The side of a session that gives tasks: it spawns subagents and sees each task it sent through to its end. */
export class Asker {
	private readonly ctx: ExtensionContext;
	private readonly transcript: Transcript;
	private readonly self: Peer;
	private readonly config: BusConfig;
	private readonly downSince = new Map<string, number>();
	private readonly respawns = new Map<string, number>();
	private readonly relaunching = new Set<string>();
	private isReconciling = false;

	constructor({ ctx, transcript, self, config }: AskerParams) {
		this.ctx = ctx;
		this.transcript = transcript;
		this.self = self;
		this.config = config;
	}

	private ledger(): AskerLedger {
		return askerLedger(this.transcript.branch(), this.self.file);
	}

	private socket(file: string): string {
		return socketPath(this.config.socketDir, file);
	}

	private async observe(task: Sent, agent: Agent | null): Promise<Observation> {
		const res = await call({ socket: this.socket(task.to.file), method: "tasks/get", params: { taskId: task.taskId } });
		if (res.kind === "ok") {
			this.downSince.delete(task.to.file);
			return { kind: "reachable", view: res.result };
		}
		const since = this.downSince.get(task.to.file) ?? Date.now();
		this.downSince.set(task.to.file, since);
		const known = await transcriptTask(task.to.file, task.taskId);
		return {
			kind: "unreachable",
			view: known ? viewOf(known) : null,
			isTmuxAlive: agent !== null && (await hasTmuxSession(agent.tmuxSession)),
			downForMs: Date.now() - since,
		};
	}

	private async launch(agent: Agent): Promise<void> {
		await startAgent({ agent, parentFile: this.self.file, effortChain: chainFor(tmuxIdentity(), this.config.effortFrom) });
		this.downSince.delete(agent.file);
	}

	/** Bring every open task one step closer to its end, and wake the session with what it should know. */
	async reconcile(): Promise<void> {
		if (this.isReconciling) {
			return;
		}
		this.isReconciling = true;
		try {
			await this.reconcileOpenTasks();
		} catch (error) {
			this.ctx.ui.notify(`bus: ${error instanceof Error ? error.message : String(error)}`, "error");
		} finally {
			this.isReconciling = false;
		}
	}

	private async reconcileOpenTasks(): Promise<void> {
		const ledger = this.ledger();
		const observed = await Promise.all(ledger.open.map(async (task) => this.observed(task, ledger)));
		this.ctx.ui.setStatus("bus", observed.length > 0 ? `waiting on ${observed.map((o) => waitingOn(o)).join(", ")}` : undefined);
		const planned = observed.map((o) => this.plan(o, ledger));
		await Promise.all(planned.map(async (p) => this.act(p)));
		const updates = planned.flatMap(({ task, steps }) => steps.flatMap((step) => this.updateFor(task, step)));
		if (updates.length > 0 && this.ctx.isIdle() && !this.ctx.hasPendingMessages()) {
			await this.tell(updates, ledger);
		}
	}

	/** Wake the session with what it has not heard yet, then stop the subagents that are done. */
	private async tell(updates: readonly Update[], ledger: AskerLedger): Promise<void> {
		const outcomes = updates.flatMap((u) => (u.kind === "outcome" ? [u.outcome] : []));
		const noteIds = updates.flatMap((u) => (u.kind === "notes" ? u.notes.map((n) => n.noteId) : []));
		this.transcript.tell(updateMessage(updates), { kind: "told", outcomes, noteIds });
		await this.retire(outcomes, ledger);
	}

	private async observed(task: Sent, ledger: AskerLedger): Promise<Observed> {
		const agent = ledger.agents.get(task.to.file) ?? null;
		return { task, agent, observation: await this.observe(task, agent) };
	}

	private plan(observed: Observed, ledger: AskerLedger): Planned {
		const { task, agent, observation } = observed;
		const respawns = this.respawns.get(task.taskId) ?? 0;
		return { ...observed, steps: planTask({ task, isSpawned: agent !== null, observation, respawns, toldNotes: ledger.toldNotes }) };
	}

	private async act({ task, agent, steps }: Planned): Promise<void> {
		if (steps.some((s) => s.kind === "send")) {
			await call({ socket: this.socket(task.to.file), method: "tasks/send", params: { taskId: task.taskId, from: this.self, text: task.text } });
		}
		if (steps.some((s) => s.kind === "respawn") && agent !== null && !this.relaunching.has(agent.file)) {
			this.relaunching.add(agent.file);
			this.respawns.set(task.taskId, (this.respawns.get(task.taskId) ?? 0) + 1);
			try {
				await this.launch(agent);
			} finally {
				this.relaunching.delete(agent.file);
			}
		}
	}

	private updateFor(task: Sent, step: Step): Update[] {
		if (step.kind === "tell-notes") {
			return [{ kind: "notes", from: task.to.label, taskId: task.taskId, notes: step.notes }];
		}
		if (step.kind === "tell-outcome") {
			return [{ kind: "outcome", from: task.to.label, task: task.text, outcome: step.outcome }];
		}
		return [];
	}

	/** Stop each subagent that is not persistent once its last task has ended. */
	private async retire(outcomes: readonly Outcome[], ledger: AskerLedger): Promise<void> {
		const closed = new Set(outcomes.map((o) => o.taskId));
		const done = [...ledger.agents.values()].filter((agent) => {
			const tasks = ledger.open.filter((t) => t.to.file === agent.file);
			return !agent.persistent && tasks.some((t) => closed.has(t.taskId)) && tasks.every((t) => closed.has(t.taskId));
		});
		await Promise.all(done.map(async (agent) => killTmuxSession(agent.tmuxSession)));
	}

	private send(to: Peer, text: string): string {
		const taskId = randomUUID().slice(0, 8);
		this.transcript.record({ kind: "sent", taskId, from: this.self.file, to, text });
		void this.reconcile();
		return taskId;
	}

	async spawn(params: SpawnParams): Promise<{ readonly tmuxSession: string; readonly taskId: string | null }> {
		if (!this.config.isInTmux) {
			throw new Error("agent_spawn needs the tau tmux server");
		}
		const tmuxSession = tmuxName(params.label, randomUUID().slice(0, 4));
		const agent: Agent = {
			file: agentFile(this.config.subagentDir, tmuxSession),
			label: params.label,
			tmuxSession,
			cwd: params.cwd,
			persistent: params.persistent,
			launch: { model: params.model, tools: params.tools, skills: [...params.skills], systemPrompt: params.systemPrompt, effort: params.effort },
		};
		await this.launch(agent);
		this.transcript.record({ kind: "spawned", agent });
		return { tmuxSession, taskId: params.task === null ? null : this.send({ file: agent.file, label: agent.label }, params.task) };
	}

	async sendTo(label: string, text: string): Promise<{ readonly to: Peer; readonly taskId: string }> {
		const wanted = label.toLowerCase();
		const own = [...this.ledger().agents.values()].findLast((a) => a.label.toLowerCase() === wanted);
		const peers = own ? [] : await this.peers();
		const to = own ? { file: own.file, label: own.label } : peers.find((p) => p.label.toLowerCase() === wanted);
		if (!to) {
			throw new Error(`no subagent or session is called ${label}: agent_list shows who you can reach`);
		}
		return { to, taskId: this.send(to, text) };
	}

	async steer(taskId: string, text: string): Promise<string> {
		const task = this.ledger().open.find((t) => t.taskId === taskId);
		if (!task) {
			throw new Error(`task ${taskId} is not one of your running tasks`);
		}
		const res = await call({ socket: this.socket(task.to.file), method: "tasks/steer", params: { taskId, text } });
		if (res.kind === "refused") {
			throw new Error(res.message);
		}
		if (res.kind === "unreachable") {
			throw new Error(`${task.to.label} is not reachable now; it may be restarting, so try again shortly`);
		}
		return task.to.label;
	}

	async read(taskId: string): Promise<string> {
		const sent = this.transcript
			.branch()
			.map((e) => recordOf(e))
			.find((r): r is Sent => r?.kind === "sent" && r.taskId === taskId);
		if (!sent) {
			throw new Error(`you sent no task ${taskId}`);
		}
		const res = await call({ socket: this.socket(sent.to.file), method: "tasks/transcript", params: { taskId } });
		const onDisk = res.kind === "ok" ? null : await transcriptTask(sent.to.file, taskId);
		const live = res.kind === "ok" ? res.result : null;
		const text = live ?? (onDisk ? transcriptOf(onDisk.run) : null) ?? this.ledger().told.get(taskId)?.report ?? "(nothing yet)";
		if (text.length <= READ_CAP) {
			return text;
		}
		return `${text.slice(-READ_CAP)}\n…(the last ${READ_CAP} of ${text.length} characters; the whole transcript is ${sent.to.file})`;
	}

	async list(): Promise<string> {
		const ledger = this.ledger();
		const agents = await Promise.all(
			[...ledger.agents.values()].map(async (a) => {
				const tasks = ledger.open.filter((t) => t.to.file === a.file).map((t) => t.taskId);
				const state = (await hasTmuxSession(a.tmuxSession)) ? "running" : "stopped";
				return `- ${a.label} [${state}${a.persistent ? ", persistent" : ""}] cwd=${a.cwd}${tasks.length > 0 ? ` tasks: ${tasks.join(", ")}` : ""}`;
			}),
		);
		const peers = await this.peers();
		const open = ledger.open.map((t) => `${t.taskId} → ${t.to.label}`).join(", ");
		return [
			`Subagents:\n${agents.join("\n") || "(none)"}`,
			`Open tasks: ${open || "(none)"}`,
			`Other sessions:\n${peers.map((p) => `- ${p.label}`).join("\n") || "(none)"}`,
		].join("\n\n");
	}

	async stop(target: string): Promise<string> {
		const ledger = this.ledger();
		const agent = [...ledger.agents.values()].findLast((a) => a.label.toLowerCase() === target.toLowerCase());
		const tasks = ledger.open.filter((t) => t.taskId === target || t.to.file === agent?.file);
		if (!agent && tasks.length === 0) {
			throw new Error(`${target} is neither a running task nor a subagent you started`);
		}
		const { outcomes, unheard } = await this.cancel(tasks);
		await (agent ? killTmuxSession(agent.tmuxSession) : this.retire(outcomes, ledger));
		const missed = unheard.length > 0 ? ` ${unheard.join(", ")} did not answer, so it may finish anyway; you will not hear of it.` : "";
		return `Canceled ${tasks.map((t) => t.taskId).join(", ") || "no tasks"}${agent ? `; stopped ${agent.label}` : ""}.${missed}`;
	}

	/** Cancel each task, and close it here whatever its worker says. Names the workers that did not answer. */
	private async cancel(tasks: readonly Sent[]): Promise<{ readonly outcomes: Outcome[]; readonly unheard: string[] }> {
		const answers = await Promise.all(tasks.map(async (t) => call({ socket: this.socket(t.to.file), method: "tasks/cancel", params: { taskId: t.taskId } })));
		const outcomes = tasks.map((t): Outcome => ({ taskId: t.taskId, state: "canceled", report: "You canceled it." }));
		if (outcomes.length > 0) {
			this.transcript.record({ kind: "told", outcomes, noteIds: [] });
		}
		return { outcomes, unheard: tasks.filter((_t, i) => answers[i]?.kind === "unreachable").map((t) => t.to.label) };
	}

	/** Delete the transcripts of long-idle subagents, this session's or another's. */
	async sweep(): Promise<void> {
		await sweepSubagents(this.config.subagentDir, Date.now());
	}

	private async peers(): Promise<Peer[]> {
		const sockets = await socketsIn(this.config.socketDir);
		const described = await Promise.all(sockets.map(async (socket) => call({ socket, method: "session/describe", params: {} })));
		return described.flatMap((d) => (d.kind === "ok" && d.result.file !== this.self.file ? [d.result] : []));
	}
}
