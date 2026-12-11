import type { Note, Outcome, Received } from "./core.ts";

export const PREVIEW_CHARS = 4000;

export type Update =
	| { readonly kind: "notes"; readonly from: string; readonly taskId: string; readonly notes: readonly Note[] }
	| { readonly kind: "outcome"; readonly from: string; readonly task: string; readonly outcome: Outcome };

function preview(text: string): string {
	return text.length <= PREVIEW_CHARS ? text : `${text.slice(0, PREVIEW_CHARS)}\n…(${text.length} characters; agent_read has the rest)`;
}

function updateText(update: Update): string {
	if (update.kind === "notes") {
		return update.notes.map((n) => `${update.from} says, while working on task ${update.taskId}:\n\n${n.text}`).join("\n\n---\n\n");
	}
	const [firstLine = ""] = update.task.split("\n");
	return `${update.from} ${update.outcome.state} task ${update.outcome.taskId} ("${firstLine.slice(0, 80)}"):\n\n${preview(update.outcome.report)}`;
}

/** The message that wakes the asker. */
export function updateMessage(updates: readonly Update[]): string {
	return updates.map((u) => updateText(u)).join("\n\n---\n\n");
}

export function taskMessage(task: Received): string {
	return `Task ${task.taskId} from ${task.from.label}:\n\n${task.text}\n\n---\nWhen you finish, your last message goes to ${task.from.label} as your report.`;
}

export function resumeMessage(task: Received): string {
	return `A restart interrupted your work on task ${task.taskId} from ${task.from.label}. Your last tool call may not have finished. Check the workspace, then carry on with the task.`;
}
