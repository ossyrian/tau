import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { analyzeCommand } from "../pi-config/agent/extensions/git-guard.ts";

const WORKSPACE = "/workspace/repo";

describe("analyzeCommand", () => {
	const rows: { command: string; cwd?: string; blocked: RegExp | false }[] = [
		{ command: "git status", blocked: false },
		{ command: "git commit -m 'fix'", blocked: false },
		{ command: "cd ~/share && git init", blocked: /forbidden in ~\/share/ },
		{ command: "git log", cwd: "/home/pi/share/x", blocked: /forbidden in ~\/share/ },
		{ command: "gh pr merge 12 --squash", blocked: /reserved for the user/ },
		{ command: "gh api repos/o/r/pulls/12/merge -X PUT", blocked: /reserved for the user/ },
		{ command: "git commit --no-verify -m 'wip'", blocked: /fix the code and commit again/ },
		{ command: "git push --no-verify origin feat", blocked: /fix the code and commit again/ },
		{ command: "git config --unset core.hooksPath", blocked: /Tau runs the commit hooks/ },
		{ command: "git -c core.hooksPath=/dev/null commit -m x", blocked: /Tau runs the commit hooks/ },
		{ command: "git config core.hooksPath .git/hooks", blocked: /Tau runs the commit hooks/ },
		{ command: "git config --get core.hooksPath", blocked: false },
		{ command: "pre-commit install", blocked: /Tau runs the commit hooks/ },
		{ command: "pre-commit run --all-files", blocked: false },
	];
	for (const { command, cwd, blocked } of rows) {
		it(`${blocked ? "blocks" : "allows"} ${command}`, () => {
			const verdict = analyzeCommand(command, cwd ?? WORKSPACE);
			if (blocked === false) {
				assert.equal(verdict.block, false);
				return;
			}
			assert.equal(verdict.block, true);
			assert.match(verdict.reason ?? "", blocked);
		});
	}
});
