import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { ENTRY_TYPE, pendingEntry } from "./core.ts";
import type { BusRecord, Entry } from "./core.ts";

export type TranscriptParams = { readonly pi: ExtensionAPI; readonly ctx: ExtensionContext };

/**
 * A session's bus records, kept in its own transcript. A record the model must see travels in the
 * details of the message that tells it, so the two persist together. Pi appends such a message
 * later, so until then the record is pending.
 */
export class Transcript {
	private readonly pi: ExtensionAPI;
	private readonly ctx: ExtensionContext;
	private readonly pending: BusRecord[] = [];

	constructor({ pi, ctx }: TranscriptParams) {
		this.pi = pi;
		this.ctx = ctx;
	}

	branch(): Entry[] {
		return [...this.ctx.sessionManager.getBranch(), ...this.pending.map((r) => pendingEntry(r))];
	}

	record(record: BusRecord): void {
		this.pi.appendEntry(ENTRY_TYPE, record);
	}

	/** Show the model content, and start a turn when the session is idle. */
	tell(content: string, record: BusRecord): void {
		this.pending.push(record);
		this.pi.sendMessage({ customType: ENTRY_TYPE, content, display: true, details: record }, { triggerTurn: true });
	}

	/** Pi appended a message, so a record in its details is in the branch now. */
	appended(details: unknown): void {
		const at = this.pending.findIndex((p) => JSON.stringify(p) === JSON.stringify(details));
		if (at !== -1) {
			this.pending.splice(at, 1);
		}
	}
}
