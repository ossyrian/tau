/**
 * Tau awareness: the standard tau runtime block for the system prompt.
 *
 * Every pi session in the container learns what tau is and what persists.
 * The skill list in the prompt already names each tau-* skill and its trigger.
 * This ships with the tau repo — user-specific standing instructions belong in ~/.pi/agent/APPEND_SYSTEM.md instead.
 */

import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const TAU_RUNTIME_BLOCK = `

# tau runtime

You run inside **tau**, a Docker sandbox on the user's machine, as a non-root user of a **profile** (\`$USER\`, \`$HOME\`). The container is recreated on restart. Only \`~/.pi/agent/\`, \`/workspace/\`, \`~/scripts/\`, \`~/share/\`, \`~/efforts/\` and \`~/.treehouse/\` survive. The \`tau-*\` skills describe this sandbox: read the one that matches the task before you act.
`;

export default function (pi: ExtensionAPI) {
	pi.on("before_agent_start", async (event) => {
		return { systemPrompt: event.systemPrompt + TAU_RUNTIME_BLOCK };
	});
}
