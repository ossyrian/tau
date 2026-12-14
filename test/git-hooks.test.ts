import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, copyFileSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, it } from "node:test";

const DISPATCH = join(import.meta.dirname, "../tools/git-hooks/dispatch");
const PROXY_PATH = "/usr/local/bin:/usr/bin:/bin";

function runHook(hook: string, body: string) {
	const repo = mkdtempSync(join(tmpdir(), "tau-hooks-"));
	spawnSync("git", ["init", "-q", repo]);
	const own = join(repo, ".git/hooks", hook);
	writeFileSync(own, `#!/bin/sh\n${body}\n`);
	chmodSync(own, 0o755);
	const dispatcherDir = mkdtempSync(join(tmpdir(), "tau-dispatch-"));
	const dispatcher = join(dispatcherDir, hook);
	copyFileSync(DISPATCH, dispatcher);
	const r = spawnSync(dispatcher, { cwd: repo, encoding: "utf8", env: { PATH: PROXY_PATH } });
	return { status: r.status, output: r.stdout + r.stderr };
}

describe("git hook dispatcher", () => {
	const hint = /hooks run as the git proxy's user with PATH=\/usr\/local\/bin:\/usr\/bin:\/bin/u;
	const rows: { hook: string; body: string; status: number; hinted: boolean }[] = [
		{ hook: "pre-commit", body: "no-such-tool-xyz check", status: 127, hinted: true },
		{ hook: "pre-commit", body: "echo 'Executable `make` not found' >&2; exit 1", status: 1, hinted: true },
		{ hook: "pre-commit", body: "echo 'lint failed'; exit 1", status: 1, hinted: false },
		{ hook: "pre-commit", body: "echo ok", status: 0, hinted: false },
		{ hook: "commit-msg", body: "no-such-tool-xyz", status: 127, hinted: true },
	];
	for (const { hook, body, status, hinted } of rows) {
		it(`${hinted ? "explains" : "passes through"} ${hook}: ${body}`, () => {
			const r = runHook(hook, body);
			assert.equal(r.status, status, r.output);
			if (hinted) {
				assert.match(r.output, hint);
			} else {
				assert.doesNotMatch(r.output, hint);
			}
		});
	}
});
