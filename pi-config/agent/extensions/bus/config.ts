import * as os from "node:os";
import * as path from "node:path";
import { getAgentDir } from "@earendil-works/pi-coding-agent";

export type BusConfig = {
	readonly parentFile: string | null;
	readonly effortFrom: string | undefined;
	/** Where each session's socket lives: private to the profile's user, and gone when the container is. */
	readonly socketDir: string;
	/** Where subagents keep their transcripts: on the persistent mount, so a restart can resume them. */
	readonly subagentDir: string;
	readonly isInTmux: boolean;
};

export function loadConfig(): BusConfig {
	const { env } = process;
	return {
		parentFile: env["TAU_PARENT_SESSION"] === undefined || env["TAU_PARENT_SESSION"] === "" ? null : env["TAU_PARENT_SESSION"],
		effortFrom: env["TAU_EFFORT_FROM"],
		socketDir: path.join(os.homedir(), ".cache", "tau-bus"),
		subagentDir: path.join(getAgentDir(), "subagents"),
		isInTmux: Boolean(env["TMUX"]),
	};
}
