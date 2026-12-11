
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const SHARE_PATHS = [`${process.env["HOME"] ?? "/home/pi"}/share`, "/home/pi/share", "/root/share"];
const SHARE_TARGET = "~/share";

function splitSegments(command: string): string[] {
	return command
		.split(/(?:&&|\|\||;|\||\n)/)
		.map((s) => s.trim())
		.filter(Boolean);
}

function isGitInvocation(segment: string): boolean {
	return /(?:^|\s|\/)git\s/.test(` ${segment} `);
}

const HOOKS_REASON =
	"Tau runs the commit hooks: the repo's own pre-commit hook or its .pre-commit-config.yaml, " +
	"through core.hooksPath. Do not install hooks or change core.hooksPath; just commit.";

const NO_VERIFY_REASON =
	"Do not skip the repo's hooks. When they fail a commit, fix the code and commit again.";

function changesHooksPath(segment: string): boolean {
	if (!/hookspath/i.test(segment)) return false;
	return !/^git\s+config\s+(?:--get(?:-all)?\s+|--show-origin\s+)*core\.hookspath\s*$/i.test(segment);
}

interface Verdict {
	block: boolean;
	reason?: string;
}

export function analyzeCommand(command: string, cwd: string): Verdict {
	const segments = splitSegments(command);
	const mentionsShare = command.includes(SHARE_TARGET) || SHARE_PATHS.some((p) => command.includes(p));
	const cwdInShare = SHARE_PATHS.some((p) => cwd === p || cwd.startsWith(`${p}/`));

	const anyGit = segments.some(isGitInvocation);

	if (anyGit && (cwdInShare || mentionsShare)) {
		return {
			block: true,
			reason:
				"git is forbidden in ~/share — it's the host dropbox, not a git working tree. " +
				"~/share is only for files to share with the user; " +
				"if you need git on a repo, work in /workspace. " +
				"(If your git command was for a different path, split it from anything mentioning ~/share.)",
		};
	}

	for (const segment of segments) {
		if (/\bgh\s+pr\s+merge\b/.test(segment) || (/\bgh\s+api\b/.test(segment) && /\/merge\b/.test(segment))) {
			return {
				block: true,
				reason:
					"Merging PRs is reserved for the user. Your stopping point is the open PR — " +
					"report it and stop.",
			};
		}
		if (/\bpre-commit\s+install\b/.test(segment)) return { block: true, reason: HOOKS_REASON };
		if (!isGitInvocation(segment)) continue;
		if (/(?:^|\s)--no-verify\b/.test(segment)) return { block: true, reason: NO_VERIFY_REASON };
		if (changesHooksPath(segment)) return { block: true, reason: HOOKS_REASON };
	}

	return { block: false };
}

export default function (pi: ExtensionAPI) {
	let enabled = true;

	pi.registerCommand("git-guard", {
		description: "git-guard [on|off] — toggle or show the git workflow guard for this session",
		handler: async (args, ctx) => {
			const arg = (args ?? "").trim();
			if (arg === "off") {
				enabled = false;
			} else if (arg === "on") {
				enabled = true;
			}
			const status = `git-guard is ${enabled ? "ON" : "OFF"} for this session`;
			if (ctx.hasUI) ctx.ui.notify(status, "info");
		},
	});

	pi.on("tool_call", async (event) => {
		if (!enabled) return;
		if (event.toolName !== "bash") return;

		const verdict = analyzeCommand((event.input as { command: string }).command, process.cwd());
		if (verdict.block) {
			return { block: true, reason: verdict.reason };
		}
	});
}
