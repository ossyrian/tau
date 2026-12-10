/**
 * The rules of Slack calls, as code. The agent acts as the user through the
 * `slack` CLI, and a sent message cannot be unsent, so every Slack method that
 * writes waits for the user's yes. A method that only reads runs. Only node
 * built-ins here, so the tests run on the host.
 */

/** A method that only reads: auth.test, search.*, and methods that list, get or look up. conversations.open only finds or opens a DM. */
const READS = /^(auth\.test|conversations\.open|search\.[\w.]+|[\w.]+\.(list|history|replies|info|members|lookupByEmail|getPresence|getPermalink|get\w*))$/;

/** The commands of a shell line, split at its separators. Quoted separators split too, which only adds scrutiny. */
function segments(command: string): string[] {
	return command
		.split(/&&|\|\||;|\||\n/)
		.map((s) => s.trim())
		.filter(Boolean);
}

/** The slack subcommand a segment runs, after any VAR=value prefix, `command` or path. */
function slackArgs(segment: string): string | undefined {
	return /^(?:\w+=\S*\s+)*(?:command\s+)?(?:\S*\/)?slack\s+(.*)$/.exec(segment)?.[1];
}

/** The Slack methods command calls that write, in order. */
export function slackWrites(command: string): string[] {
	return segments(command).flatMap((segment) => {
		const method = /^api\s+([\w.]+)/.exec(slackArgs(segment) ?? "")?.[1];
		return method && !READS.test(method) ? [method] : [];
	});
}

/** Why command may not run, when it logs the slack CLI in. */
export function refuseSlackLogin(command: string): string | undefined {
	const login = segments(command).some((segment) => /^(auth\s+)?login\b/.test(slackArgs(segment) ?? ""));
	if (!login) return undefined;
	return "SLACK_USER_TOKEN is set, so `slack api` already acts as the user. Do not log in: run `slack api <method>`.";
}
