/**
 * Slack guard: a bash command that calls a Slack method that writes, such as
 * chat.postMessage, chat.delete or conversations.archive, runs only after the
 * user says yes to it in a dialog that shows the whole command. `slack login`
 * is blocked. The guard matches commands by pattern, so a script that calls
 * slack is not seen. It bounds accidents, not an agent that sets out to get
 * around it.
 */

import { isToolCallEventType, type ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { refuseSlackLogin, slackWrites } from "./core.ts";

export default function (pi: ExtensionAPI) {
	pi.on("tool_call", async (event, ctx) => {
		if (!isToolCallEventType("bash", event)) return;
		const command = event.input.command;
		const login = refuseSlackLogin(command);
		if (login) return { block: true, reason: login };
		const writes = slackWrites(command);
		if (writes.length === 0) return;
		if (!ctx.hasUI) return { block: true, reason: `${writes.join(", ")} acts as the user in Slack, and no one is here to say yes to it. Show the user the text and the target instead.` };
		const yes = await ctx.ui.confirm(`Send ${writes.join(", ")} to Slack as you?`, command, { signal: ctx.signal });
		if (!yes) return { block: true, reason: `The user said no to ${writes.join(", ")}. Ask what to change.` };
	});
}
