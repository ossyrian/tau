import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import type { TOptional, TString } from "typebox";
import { attach } from "./attach.ts";
import type { Attachment } from "./attach.ts";
import { loadConfig } from "./config.ts";
import type { BusConfig } from "./config.ts";
import { resolveModel } from "./model.ts";

const WAKE =
	"Its report arrives as a message when it finishes, and so does anything it tells you before then. You do not need to wait, poll or check on it; end your turn when you have nothing else to do.";

function reply(text: string): { content: { type: "text"; text: string }[]; details: Record<string, never> } {
	return { content: [{ type: "text", text }], details: {} };
}

type Attached = () => Attachment;

function registerSubagentTools(pi: ExtensionAPI, attached: Attached): void {
	pi.registerTool({
		name: "agent_send",
		label: "Agent: tell",
		description:
			"Tell the session that gave you your current task something it needs before you finish, such as a finding that changes its plan or a question only it can answer. It wakes that session. Everything else goes in your final message, which is your report.",
		parameters: Type.Object({ text: Type.String() }),
		execute: (_id, { text }) => Promise.resolve(reply(`Told ${attached().worker.note(text)}.`)),
	});
}

function optionalString(description: string): TOptional<TString> {
	return Type.Optional(Type.String({ description }));
}

const Skills = Type.Array(Type.String(), { description: "Skill paths to load." });

const SpawnSchema = Type.Object({
	label: Type.String({ description: "A short name, such as reviewer or builder-2." }),
	task: optionalString("The task, in full. Long text is fine."),
	persistent: Type.Optional(Type.Boolean({ description: "Keep it after its task, for more tasks. Default false." })),
	model: optionalString("provider/model, or a model id, with an optional :thinking level. Default: your model."),
	tools: optionalString("Comma-separated tool allowlist."),
	skills: Type.Optional(Skills),
	systemPrompt: optionalString("Text to append to its system prompt."),
	cwd: optionalString("Its working directory. Default: yours."),
	effort: Type.Optional(
		Type.Boolean({
			description:
				"Share your effort: it logs its decisions to your effort log. Set it when it does part of the effort's work. Leave it off for competing candidates, such as an arena, for reviewers, and for one-off helpers. Default false.",
		}),
	),
});

function registerSpawn(pi: ExtensionAPI, attached: Attached): void {
	pi.registerTool({
		name: "agent_spawn",
		label: "Agent: spawn",
		description:
			"Start a subagent: another Pi, with your files, skills and tools, in its own tmux session. Give it a task. Its final message comes back to you as a report and wakes you, so do not wait for it. A subagent does not start subagents or give you tasks. It stops after its task unless you make it persistent, to give it more tasks with agent_send.",
		parameters: SpawnSchema,
		async execute(_id, params, _signal, _onUpdate, ctx) {
			const { tmuxSession, taskId } = await attached().asker.spawn({
				label: params.label,
				task: params.task ?? null,
				persistent: params.persistent ?? false,
				model: resolveModel(params.model, ctx),
				tools: params.tools ?? null,
				skills: params.skills ?? [],
				systemPrompt: params.systemPrompt ?? null,
				cwd: params.cwd ?? ctx.cwd,
				effort: params.effort ?? false,
			});
			const started = `Started ${params.label} in tmux session ${tmuxSession}`;
			return reply(taskId === null ? `${started}. Give it a task with agent_send.` : `${started} on task ${taskId}. ${WAKE}`);
		},
	});
}

function registerSend(pi: ExtensionAPI, attached: Attached): void {
	pi.registerTool({
		name: "agent_send",
		label: "Agent: send",
		description:
			"Give a task to a subagent you started, or to another top-level session such as main, by its label. Or, with taskId, steer a running task: the text reaches it before its next step. A session keeps its context between tasks, so a follow-up is a new task to the same label.",
		parameters: Type.Object({
			to: optionalString("The label of a subagent you started, or of another session. Not with taskId."),
			taskId: optionalString("A running task to steer. Not with to."),
			text: Type.String({ description: "The task or the correction, in full." }),
		}),
		async execute(_id, { to, taskId, text }) {
			if (taskId !== undefined && to === undefined) {
				return reply(`Steered ${await attached().asker.steer(taskId, text)} on task ${taskId}.`);
			}
			if (to === undefined || taskId !== undefined) {
				throw new Error("give either to, for a new task, or taskId, to steer one");
			}
			const sent = await attached().asker.sendTo(to, text);
			return reply(`Sent task ${sent.taskId} to ${sent.to.label}. ${WAKE}`);
		},
	});
}

function registerInspection(pi: ExtensionAPI, attached: Attached): void {
	pi.registerTool({
		name: "agent_read",
		label: "Agent: read",
		description: "Read everything a session said and did while it worked on one of your tasks, or the full report when the update you got was cut short.",
		parameters: Type.Object({ taskId: Type.String() }),
		async execute(_id, { taskId }) {
			return reply(await attached().asker.read(taskId));
		},
	});
	pi.registerTool({
		name: "agent_list",
		label: "Agent: list",
		description: "List the subagents you started, the tasks you are waiting on, and the other sessions you can give tasks to.",
		parameters: Type.Object({}),
		async execute() {
			return reply(await attached().asker.list());
		},
	});
	pi.registerTool({
		name: "agent_stop",
		label: "Agent: stop",
		description:
			"Cancel a running task by its id, or stop a subagent you started by its label, which cancels its tasks. A stopped persistent subagent starts again, with its context, when you send it a task.",
		parameters: Type.Object({ target: Type.String({ description: "A task id or a subagent label." }) }),
		async execute(_id, { target }) {
			return reply(await attached().asker.stop(target));
		},
	});
}

function follow(pi: ExtensionAPI, config: BusConfig): Attached {
	const state: { attachment: Attachment | null } = { attachment: null };
	pi.on("session_start", async (_event, ctx) => {
		await attach({
			pi,
			ctx,
			config,
			publish: (attachment) => {
				state.attachment = attachment;
			},
		});
	});
	pi.on("session_shutdown", async () => {
		await state.attachment?.detach();
		state.attachment = null;
	});
	pi.on("message_end", ({ message }) => {
		if (message.role === "custom") {
			state.attachment?.transcript.appended(message.details);
		}
	});
	pi.on("agent_settled", ({ aborted }) => {
		state.attachment?.worker.settled(aborted);
		void state.attachment?.asker.reconcile();
	});
	return () => {
		if (!state.attachment) {
			throw new Error("this session is not on the bus: it has no saved transcript, or another Pi has it open");
		}
		return state.attachment;
	};
}

export default function bus(pi: ExtensionAPI): void {
	const config = loadConfig();
	const attached = follow(pi, config);
	if (config.parentFile === null) {
		registerSpawn(pi, attached);
		registerSend(pi, attached);
		registerInspection(pi, attached);
	} else {
		registerSubagentTools(pi, attached);
	}
}
