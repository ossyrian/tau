import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { refuseNestedSubagent } from "./state.ts";

describe("refuseNestedSubagent", () => {
	it("refuses a subagent that would start its own", () => assert.match(refuseNestedSubagent({ PI_SUBAGENT_ID: "abc" }) ?? "", /subagent.*yourself/));
	it("lets a session no one spawned start one", () => assert.equal(refuseNestedSubagent({}), undefined));
});
