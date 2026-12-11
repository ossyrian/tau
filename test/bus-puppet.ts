import { fauxAssistantMessage, fauxProvider, fauxText, fauxToolCall } from "@earendil-works/pi-ai";
import type { AssistantMessage, Message } from "@earendil-works/pi-ai";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { Value } from "typebox/value";

const JsonObject = Type.Record(Type.String(), Type.Any());
const DIRECTIVE = /^>> (?<verb>\w+) ?(?<arg>.*)$/u;
const TASK_ID = /task (?<id>[0-9a-f]{8})/gu;

function textOf(message: Message): string {
	if (typeof message.content === "string") {
		return message.content;
	}
	return message.content.flatMap((c) => (c.type === "text" ? [c.text] : [])).join("\n");
}

function lastTaskId(messages: readonly Message[]): string {
	const results = messages
		.filter((m) => m.role === "toolResult")
		.map((m) => textOf(m))
		.join("\n");
	return [...results.matchAll(TASK_ID)].at(-1)?.groups?.["id"] ?? "none";
}

function toolCall(arg: string): AssistantMessage {
	const space = arg.indexOf(" ");
	const args: unknown = JSON.parse(arg.slice(space + 1));
	if (!Value.Check(JsonObject, args)) {
		throw new TypeError(`puppet: tool arguments are not an object: ${arg}`);
	}
	return fauxAssistantMessage(fauxToolCall(arg.slice(0, space), args), { stopReason: "toolUse" });
}

const VERBS: Readonly<Record<string, (arg: string) => AssistantMessage>> = {
	say: (arg) => fauxAssistantMessage(arg),
	think: (arg) => fauxAssistantMessage([fauxText(arg), fauxToolCall("bash", { command: "true" })], { stopReason: "toolUse" }),
	sleep: (arg) => fauxAssistantMessage(fauxToolCall("bash", { command: `sleep ${arg}` }), { stopReason: "toolUse" }),
	error: (arg) => fauxAssistantMessage(fauxText(""), { stopReason: "error", errorMessage: arg }),
	tool: toolCall,
};

type Directive = { readonly verb: string; readonly arg: string };

function directiveOf(line: string): Directive[] {
	const groups = DIRECTIVE.exec(line)?.groups;
	return groups === undefined ? [] : [{ verb: groups["verb"] ?? "", arg: groups["arg"] ?? "" }];
}

function reply(messages: readonly Message[]): AssistantMessage {
	const lastUser = messages.findLastIndex((m) => m.role === "user");
	const user = messages.at(lastUser);
	const directives = (user ? textOf(user) : "").split("\n").flatMap((line) => directiveOf(line));
	const step = messages.slice(lastUser + 1).filter((m) => m.role === "assistant").length;
	const next = directives.at(step);
	const act = next === undefined ? undefined : VERBS[next.verb];
	if (next === undefined || act === undefined) {
		return fauxAssistantMessage("done");
	}
	return act(next.arg.replaceAll("$TASK", lastTaskId(messages)));
}

/** A scripted model, puppet/puppet: each `>> verb arg` line of the last user message is one model call, then it says done. */
export default function puppet(pi: ExtensionAPI): void {
	const faux = fauxProvider({ provider: "puppet", models: [{ id: "puppet" }], tokensPerSecond: 100_000 });
	faux.setResponses(Array.from({ length: 10_000 }, () => (context) => reply(context.messages)));
	pi.registerProvider(faux.provider);
}
