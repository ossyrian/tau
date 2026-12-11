import type { Api, Model } from "@earendil-works/pi-ai";
import type { ExtensionContext } from "@earendil-works/pi-coding-agent";

function matchModels(name: string | undefined, ctx: ExtensionContext): Model<Api>[] {
	if (name === undefined) {
		const current: Model<Api> | undefined = ctx.model;
		return current === undefined ? [] : [current];
	}
	return ctx.modelRegistry.getAll().filter((m) => `${m.provider}/${m.id}` === name || m.id === name);
}

function modelName(model: Model<Api>): string {
	return `${model.provider}/${model.id}`;
}

type TheOneParams = { readonly matches: readonly Model<Api>[]; readonly requested: string | undefined; readonly ctx: ExtensionContext };

function theOne({ matches, requested, ctx }: TheOneParams): Model<Api> {
	const [model, ...others] = matches;
	if (!model) {
		const configured = ctx.modelRegistry.getAll().map((m) => modelName(m));
		throw new Error(`unknown model ${requested ?? "(this session has none)"}: the configured models are ${configured.join(", ")}`);
	}
	if (others.length > 0) {
		throw new Error(`model ${requested ?? ""} is ambiguous: use one of ${matches.map((m) => modelName(m)).join(", ")}`);
	}
	return model;
}

/** The model a subagent runs, checked to exist and to have credentials, as provider/id[:thinking]. */
export function resolveModel(requested: string | undefined, ctx: ExtensionContext): string {
	const [name, thinking] = requested?.split(":") ?? [];
	const model = theOne({ matches: matchModels(name, ctx), requested, ctx });
	if (!ctx.modelRegistry.hasConfiguredAuth(model)) {
		throw new Error(`model ${modelName(model)} has no credentials configured`);
	}
	return thinking === undefined ? modelName(model) : `${modelName(model)}:${thinking}`;
}
