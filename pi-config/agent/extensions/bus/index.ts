import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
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

const OptionalString = Type.Optional(Type.String());
const Skills = Type.Array(Type.String());

const SpawnSchema = Type.Object({
	label: Type.String(),
	task: OptionalString,
	persistent: Type.Optional(Type.Boolean()),
	model: OptionalString,
	tools: OptionalString,
	skills: Type.Optional(Skills),
	systemPrompt: OptionalString,
	cwd: OptionalString,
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
		description: "Start a subagent with a task.",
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
		description: "Send a task to a session by its label, or steer a running task by its id.",
		parameters: Type.Object({
			to: OptionalString,
			taskId: OptionalString,
			text: Type.String(),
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
		description: "Read a task's transcript.",
		parameters: Type.Object({ taskId: Type.String() }),
		async execute(_id, { taskId }) {
			return reply(await attached().asker.read(taskId));
		},
	});
	pi.registerTool({
		name: "agent_list",
		label: "Agent: list",
		description: "List subagents and tasks.",
		parameters: Type.Object({}),
		async execute() {
			return reply(await attached().asker.list());
		},
	});
	pi.registerTool({
		name: "agent_stop",
		label: "Agent: stop",
		description: "Stop a task or a subagent.",
		parameters: Type.Object({ target: Type.String() }),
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
