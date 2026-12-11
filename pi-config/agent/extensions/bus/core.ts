import type { AssistantMessage } from "@earendil-works/pi-ai";
import type { SessionEntry } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import type { Static } from "typebox";
import { Value } from "typebox/value";
import type { ReadonlyDeep } from "type-fest";

export const ENTRY_TYPE = "bus";
const GRACE_MS = 10_000;
export const MAX_RESPAWNS = 2;

export type Entry = ReadonlyDeep<SessionEntry>;

const FinalStateSchema = Type.Union([Type.Literal("completed"), Type.Literal("failed"), Type.Literal("canceled")]);
export type FinalState = Static<typeof FinalStateSchema>;
const TaskStateSchema = Type.Union([Type.Literal("submitted"), Type.Literal("working"), FinalStateSchema]);
export type TaskState = Static<typeof TaskStateSchema>;

export const PeerSchema = Type.Object({ file: Type.String(), label: Type.String() });
export type Peer = ReadonlyDeep<Static<typeof PeerSchema>>;

const NullableString = Type.Union([Type.String(), Type.Null()]);
const LaunchSchema = Type.Object({
	model: Type.String(),
	tools: NullableString,
	skills: Type.Array(Type.String()),
	systemPrompt: NullableString,
	effort: Type.Boolean(),
});

const AgentSchema = Type.Object({
	file: Type.String(),
	label: Type.String(),
	tmuxSession: Type.String(),
	cwd: Type.String(),
	persistent: Type.Boolean(),
	launch: LaunchSchema,
});
export type Agent = ReadonlyDeep<Static<typeof AgentSchema>>;

const NoteSchema = Type.Object({ noteId: Type.String(), text: Type.String() });
export type Note = ReadonlyDeep<Static<typeof NoteSchema>>;

const OutcomeSchema = Type.Object({ taskId: Type.String(), state: FinalStateSchema, report: Type.String() });
export type Outcome = ReadonlyDeep<Static<typeof OutcomeSchema>>;

export const TaskViewSchema = Type.Object({
	taskId: Type.String(),
	state: TaskStateSchema,
	notes: Type.Array(NoteSchema),
	report: NullableString,
	activity: NullableString,
});
export type TaskView = ReadonlyDeep<Static<typeof TaskViewSchema>>;

const TaskId = Type.String();
const ToldSchema = Type.Object({ kind: Type.Literal("told"), outcomes: Type.Array(OutcomeSchema), noteIds: Type.Array(Type.String()) });

const BusRecordSchema = Type.Union([
	Type.Object({ kind: Type.Literal("spawned"), agent: AgentSchema }),
	Type.Object({ kind: Type.Literal("sent"), taskId: TaskId, from: Type.String(), to: PeerSchema, text: Type.String() }),
	ToldSchema,
	Type.Object({ kind: Type.Literal("received"), taskId: Type.String(), from: PeerSchema, text: Type.String() }),
	Type.Object({ kind: Type.Literal("started"), taskId: Type.String() }),
	Type.Object({ kind: Type.Literal("note"), taskId: Type.String(), noteId: Type.String(), text: Type.String() }),
	Type.Object({ kind: Type.Literal("ended"), taskId: Type.String(), state: FinalStateSchema }),
]);
export type BusRecord = ReadonlyDeep<Static<typeof BusRecordSchema>>;
type RecordOf<TKind extends BusRecord["kind"]> = Extract<BusRecord, { kind: TKind }>;
export type Sent = RecordOf<"sent">;
export type Received = RecordOf<"received">;

function heldBy(entry: Entry): unknown {
	if (entry.type === "custom" && entry.customType === ENTRY_TYPE) {
		return entry.data;
	}
	if (entry.type === "custom_message" && entry.customType === ENTRY_TYPE) {
		return entry.details;
	}
	return undefined;
}

/**
 * The bus record an entry holds, or null: the data of a `bus` entry, or the details of a `bus` message.
 * A record that tells the model something travels in the message that tells it, so the two persist together.
 * Entries come from disk, so each is validated.
 */
export function recordOf(entry: Entry): BusRecord | null {
	const held = heldBy(entry);
	return Value.Check(BusRecordSchema, held) ? held : null;
}

/** A record as an entry, for one whose message Pi has not appended yet. */
export function pendingEntry(record: BusRecord): Entry {
	return { type: "custom", customType: ENTRY_TYPE, data: record, id: "pending", parentId: null, timestamp: new Date(0).toISOString() };
}

function recordsOf<TKind extends BusRecord["kind"]>(branch: readonly Entry[], kind: TKind): RecordOf<TKind>[] {
	return branch.map((e) => recordOf(e)).filter((r): r is RecordOf<TKind> => r?.kind === kind);
}

export function isFinal(state: TaskState): state is FinalState {
	return state === "completed" || state === "failed" || state === "canceled";
}

export type AskerLedger = {
	readonly agents: ReadonlyMap<string, Agent>;
	readonly open: readonly Sent[];
	readonly told: ReadonlyMap<string, Outcome>;
	readonly toldNotes: ReadonlySet<string>;
};

/** What a session asked of others. `self` is its transcript; a fork has another, so it leaves its source's tasks alone. */
export function askerLedger(branch: readonly Entry[], self: string): AskerLedger {
	const told = recordsOf(branch, "told");
	const outcomes = new Map(told.flatMap((r) => r.outcomes).map((o) => [o.taskId, o]));
	const agents = new Map(recordsOf(branch, "spawned").map((r) => [r.agent.file, r.agent]));
	const open = recordsOf(branch, "sent").filter((s) => s.from === self && !outcomes.has(s.taskId));
	return { agents, open, told: outcomes, toldNotes: new Set(told.flatMap((r) => r.noteIds)) };
}

export type WorkerTask = {
	readonly received: Received;
	readonly state: TaskState;
	readonly notes: readonly Note[];
	readonly run: readonly Entry[];
};

type Indexed = { readonly at: number; readonly record: BusRecord };
type TaskFromParams = { readonly received: Received; readonly indexed: readonly Indexed[]; readonly branch: readonly Entry[] };

function stateOf(started: Indexed | undefined, ended: BusRecord | undefined): TaskState {
	if (ended?.kind === "ended") {
		return ended.state;
	}
	return started === undefined ? "submitted" : "working";
}

function taskFrom({ received, indexed, branch }: TaskFromParams): WorkerTask {
	const mine = indexed.filter(({ record }) => "taskId" in record && record.taskId === received.taskId);
	const started = mine.find(({ record }) => record.kind === "started");
	const ended = mine.find(({ record }) => record.kind === "ended");
	const notes = mine.flatMap(({ record }) => (record.kind === "note" ? [{ noteId: record.noteId, text: record.text }] : []));
	const run = started === undefined ? [] : branch.slice(started.at + 1, ended?.at);
	return { received, state: stateOf(started, ended?.record), notes, run };
}

/** The tasks a session was given, in the order they arrived, each with the entries of its run. */
export function workerTasks(branch: readonly Entry[]): WorkerTask[] {
	const indexed = branch.flatMap((entry, at): Indexed[] => {
		const record = recordOf(entry);
		return record === null ? [] : [{ at, record }];
	});
	return indexed.flatMap(({ record }) => (record.kind === "received" ? [taskFrom({ received: record, indexed, branch })] : []));
}

type Said = ReadonlyDeep<AssistantMessage>;

function assistantMessages(run: readonly Entry[]): Said[] {
	return run.flatMap((e) => (e.type === "message" && e.message.role === "assistant" ? [e.message] : []));
}

function textOf(message: Said): string {
	return message.content
		.flatMap((c) => (c.type === "text" ? [c.text] : []))
		.join("\n")
		.trim();
}

function toolLine(name: string, args: Readonly<Record<string, unknown>>): string {
	const detail = ["command", "path", "pattern", "text"].map((k) => args[k]).find((v) => typeof v === "string");
	if (typeof detail !== "string") {
		return name;
	}
	const [firstLine = ""] = detail.split("\n");
	return `${name}: ${firstLine.slice(0, 120)}`;
}

/** How a task's run ended when its session settled without an abort. */
export function endStateOf(run: readonly Entry[]): FinalState {
	return assistantMessages(run).at(-1)?.stopReason === "error" ? "failed" : "completed";
}

/** The report a finished run gives: its last text, or the error that ended it. */
function reportOf(run: readonly Entry[], state: FinalState): string {
	const messages = assistantMessages(run);
	const last = messages.findLast((m) => textOf(m) !== "");
	if (last) {
		return textOf(last);
	}
	return messages.findLast((m) => m.errorMessage !== undefined)?.errorMessage ?? `(the task was ${state} with no reply)`;
}

function blockLines(message: Said): string[] {
	return message.content.flatMap((c) => {
		if (c.type === "text") {
			return [c.text];
		}
		return c.type === "toolCall" ? [`→ ${toolLine(c.name, c.arguments)}`] : [];
	});
}

/** Everything the worker said and did during a task, for agent_read. */
export function transcriptOf(run: readonly Entry[]): string {
	return assistantMessages(run)
		.flatMap((m) => blockLines(m))
		.join("\n\n");
}

export function viewOf(task: WorkerTask): TaskView {
	const lastCall = assistantMessages(task.run)
		.flatMap((m) => m.content)
		.findLast((c) => c.type === "toolCall");
	return {
		taskId: task.received.taskId,
		state: task.state,
		notes: task.notes,
		report: isFinal(task.state) ? reportOf(task.run, task.state) : null,
		activity: lastCall?.type === "toolCall" ? toolLine(lastCall.name, lastCall.arguments) : null,
	};
}

export type Observation =
	| { readonly kind: "reachable"; readonly view: TaskView | null }
	| { readonly kind: "unreachable"; readonly view: TaskView | null; readonly isTmuxAlive: boolean; readonly downForMs: number };

export type Step =
	| { readonly kind: "send" }
	| { readonly kind: "respawn" }
	| { readonly kind: "tell-notes"; readonly notes: readonly Note[] }
	| { readonly kind: "tell-outcome"; readonly outcome: Outcome };

export type PlanParams = {
	readonly task: Sent;
	readonly isSpawned: boolean;
	readonly observation: Observation;
	readonly respawns: number;
	readonly toldNotes: ReadonlySet<string>;
};

function isGone({ isSpawned, observation }: PlanParams): boolean {
	if (observation.kind === "reachable") {
		return false;
	}
	return (isSpawned && !observation.isTmuxAlive) || observation.downForMs >= GRACE_MS;
}

function failure({ task, isSpawned, respawns }: PlanParams): Step {
	const report = isSpawned
		? `${task.to.label} stopped before it finished, and did not start again after ${respawns} restarts.`
		: `${task.to.label} ended before it finished.`;
	return { kind: "tell-outcome", outcome: { taskId: task.taskId, state: "failed", report } };
}

function newNotes({ observation, toldNotes }: PlanParams): Step[] {
	const notes = (observation.view?.notes ?? []).filter((n) => !toldNotes.has(n.noteId));
	return notes.length > 0 ? [{ kind: "tell-notes", notes }] : [];
}

/** What the asker does next about one open task. */
export function planTask(params: PlanParams): Step[] {
	const { task, isSpawned, observation, respawns } = params;
	const { view } = observation;
	const tellNotes = newNotes(params);
	if (view && isFinal(view.state)) {
		return [...tellNotes, { kind: "tell-outcome", outcome: { taskId: task.taskId, state: view.state, report: view.report ?? "" } }];
	}
	if (observation.kind === "reachable" && !view) {
		return [{ kind: "send" }];
	}
	if (!isGone(params)) {
		return tellNotes;
	}
	return [...tellNotes, isSpawned && respawns < MAX_RESPAWNS ? { kind: "respawn" } : failure(params)];
}
