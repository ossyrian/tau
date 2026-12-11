import assert from "node:assert/strict";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { describe, it } from "node:test";
import type { TestContext } from "node:test";
import { RETENTION_MS, sweepSubagents } from "./disk.ts";

function dirWith(t: TestContext, ages: Readonly<Record<string, number>>, now: number): string {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "bus-disk-"));
	t.after(() => {
		fs.rmSync(dir, { recursive: true, force: true });
	});
	for (const [name, age] of Object.entries(ages)) {
		const file = path.join(dir, name);
		fs.writeFileSync(file, "{}\n");
		fs.utimesSync(file, new Date(now - age), new Date(now - age));
	}
	return dir;
}

describe("sweepSubagents", () => {
	it("deletes the transcripts of subagents idle past the retention, and keeps the rest", async (t) => {
		const now = Date.now();
		const dir = dirWith(t, { "sa-old-1a2b.jsonl": RETENTION_MS + 60_000, "sa-new-3c4d.jsonl": RETENTION_MS - 60_000, "notes.txt": RETENTION_MS * 2 }, now);
		assert.deepEqual(await sweepSubagents(dir, now), ["sa-old-1a2b.jsonl"]);
		assert.deepEqual(fs.readdirSync(dir).toSorted(), ["notes.txt", "sa-new-3c4d.jsonl"]);
	});

	it("does nothing when no subagent has run yet", async () => {
		const missing = path.join(os.tmpdir(), "bus-disk-none");
		assert.deepEqual(await sweepSubagents(missing, Date.now()), []);
	});
});
