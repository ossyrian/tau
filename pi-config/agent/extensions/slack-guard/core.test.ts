import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { refuseSlackLogin, slackWrites } from "./core.ts";

describe("slackWrites", () => {
	const rows: { command: string; writes: string[] }[] = [
		{ command: `slack api chat.postMessage --json '{"channel":"C1","markdown_text":"hi"}'`, writes: ["chat.postMessage"] },
		{ command: "slack api chat.update --json '{}' && slack api chat.delete channel=C1 ts=1", writes: ["chat.update", "chat.delete"] },
		{ command: "slack api conversations.archive channel=C1", writes: ["conversations.archive"] },
		{ command: "slack api reactions.add name=eyes channel=C1 timestamp=1", writes: ["reactions.add"] },
		{ command: "slack api conversations.history channel=C1 limit=20 | jq .", writes: [] },
		{ command: "slack api conversations.replies channel=C1 ts=1", writes: [] },
		{ command: "slack api users.list limit=200", writes: [] },
		{ command: "slack api conversations.list cursor=x | jq '.channels[].name'", writes: [] },
		{ command: "slack api auth.test", writes: [] },
		{ command: "slack api conversations.open users=U1", writes: [] },
		{ command: "slack api search.messages query=deploy", writes: [] },
		{ command: "slack api chat.getPermalink channel=C1 message_ts=1", writes: [] },
		{ command: "echo 'slack api chat.postMessage is how you send'", writes: [] },
		{ command: "grep -r chat.postMessage .", writes: [] },
	];
	for (const { command, writes } of rows) it(`finds ${JSON.stringify(writes)} in ${command}`, () => assert.deepEqual(slackWrites(command), writes));
});

describe("refuseSlackLogin", () => {
	it("refuses slack login", () => assert.match(refuseSlackLogin("slack login") ?? "", /SLACK_USER_TOKEN/));
	it("refuses slack auth login", () => assert.match(refuseSlackLogin("cd x && slack auth login --ci") ?? "", /SLACK_USER_TOKEN/));
	it("allows slack api calls", () => assert.equal(refuseSlackLogin("slack api auth.test"), undefined));
});
