import { once } from "node:events";
import * as http from "node:http";
import { Type } from "typebox";
import type { Static, TSchema } from "typebox";
import type { ReadonlyDeep } from "type-fest";
import { Value } from "typebox/value";
import { PeerSchema, TaskViewSchema } from "./core.ts";

const TaskId = Type.Object({ taskId: Type.String() });

/** Each method's params and result. JSON-RPC 2.0 over HTTP on a Unix socket: A2A's JSON-RPC binding, minus TCP. */
const METHODS = {
	"tasks/send": { params: Type.Object({ taskId: Type.String(), from: PeerSchema, text: Type.String() }), result: TaskViewSchema },
	"tasks/get": { params: TaskId, result: Type.Union([TaskViewSchema, Type.Null()]) },
	"tasks/transcript": { params: TaskId, result: Type.Union([Type.String(), Type.Null()]) },
	"tasks/steer": { params: Type.Object({ taskId: Type.String(), text: Type.String() }), result: TaskViewSchema },
	"tasks/cancel": { params: TaskId, result: Type.Union([TaskViewSchema, Type.Null()]) },
	"session/describe": { params: Type.Object({}), result: PeerSchema },
} satisfies Record<string, { params: TSchema; result: TSchema }>;

type Methods = typeof METHODS;
type Method = keyof Methods;
type Params<TMethod extends Method> = ReadonlyDeep<Static<Methods[TMethod]["params"]>>;
type Result<TMethod extends Method> = ReadonlyDeep<Static<Methods[TMethod]["result"]>>;
export type Handlers = { readonly [TMethod in Method]: (params: Params<TMethod>) => Result<TMethod> };

/** A refusal the caller should see, such as steering a task that is not running. */
export class RefusalError extends Error {
	override readonly name = "RefusalError";
}

const CODE = { parse: -32_700, method: -32_601, params: -32_602, refused: -32_001 } as const;
const MAX_BODY = 32 << 20;
const CALL_TIMEOUT_MS = 5000;

function isMethod(name: unknown): name is Method {
	return typeof name === "string" && Object.hasOwn(METHODS, name);
}

function isParams<TMethod extends Method>(method: TMethod, params: unknown): params is Params<TMethod> {
	return Value.Check(METHODS[method].params, params);
}

function isResult<TMethod extends Method>(method: TMethod, result: unknown): result is Result<TMethod> {
	return Value.Check(METHODS[method].result, result);
}

const Request = Type.Object({ id: Type.Unknown(), method: Type.String(), params: Type.Optional(Type.Unknown()) });

function readJson(text: string): unknown {
	try {
		return JSON.parse(text);
	} catch (error) {
		return { parseError: String(error) };
	}
}

type Invocation<TMethod extends Method> = { readonly handlers: Handlers; readonly method: TMethod; readonly params: unknown };

function invoke<TMethod extends Method>({ handlers, method, params }: Invocation<TMethod>): Record<string, unknown> {
	if (!isParams(method, params)) {
		return { error: { code: CODE.params, message: `invalid params for ${method}` } };
	}
	const handler: Handlers[TMethod] = handlers[method];
	try {
		return { result: handler(params) };
	} catch (error) {
		if (error instanceof RefusalError) {
			return { error: { code: CODE.refused, message: error.message } };
		}
		throw error;
	}
}

function answer(handlers: Handlers, body: string): Record<string, unknown> {
	const request = readJson(body);
	if (!Value.Check(Request, request)) {
		return { id: null, error: { code: CODE.parse, message: "not a JSON-RPC request" } };
	}
	const { id, method, params = {} } = request;
	if (!isMethod(method)) {
		return { id, error: { code: CODE.method, message: `no method ${method}` } };
	}
	return { id, ...invoke({ handlers, method, params }) };
}

async function bodyOf(stream: AsyncIterable<Readonly<Buffer>>): Promise<string> {
	const chunks: Readonly<Buffer>[] = [];
	let size = 0;
	for await (const chunk of stream) {
		size += chunk.length;
		if (size > MAX_BODY) {
			throw new Error(`message over ${MAX_BODY} bytes`);
		}
		chunks.push(chunk);
	}
	return Buffer.concat(chunks).toString("utf8");
}

type Exchange = { readonly handlers: Handlers; readonly req: http.IncomingMessage; readonly res: http.ServerResponse };

async function respond({ handlers, req, res }: Exchange): Promise<void> {
	try {
		const body = JSON.stringify({ jsonrpc: "2.0", ...answer(handlers, await bodyOf(req)) });
		res.writeHead(200, { "content-type": "application/json" }).end(body);
	} catch (error) {
		res.destroy(error instanceof Error ? error : new Error(String(error)));
	}
}

/** Serve the handlers on a Unix socket. Resolves once the socket listens. */
export async function serve(socket: string, handlers: Handlers): Promise<http.Server> {
	const server = http.createServer((req, res) => {
		void respond({ handlers, req, res });
	});
	server.listen(socket);
	await once(server, "listening");
	return server;
}

type CallResult<TMethod extends Method> =
	| { readonly kind: "ok"; readonly result: Result<TMethod> }
	| { readonly kind: "refused"; readonly message: string }
	| { readonly kind: "unreachable"; readonly reason: string };

const UNREACHABLE = new Set(["ENOENT", "ECONNREFUSED", "ECONNRESET", "EPIPE", "ETIMEDOUT"]);

type Posted = { readonly kind: "ok"; readonly text: string } | { readonly kind: "unreachable"; readonly reason: string };

function unreachableCode(error: unknown): string | null {
	const code = error instanceof Error && "code" in error && typeof error.code === "string" ? error.code : null;
	return code !== null && UNREACHABLE.has(code) ? code : null;
}

async function responseText(req: http.ClientRequest): Promise<string> {
	const events: unknown[] = await once(req, "response");
	const [res] = events;
	if (!(res instanceof http.IncomingMessage)) {
		throw new TypeError("no response");
	}
	return bodyOf(res);
}

async function post(socket: string, body: string): Promise<Posted> {
	const req = http.request({ socketPath: socket, path: "/", method: "POST" });
	req.setTimeout(CALL_TIMEOUT_MS, () => {
		req.destroy(Object.assign(new Error(`no answer in ${CALL_TIMEOUT_MS}ms`), { code: "ETIMEDOUT" }));
	});
	req.end(body);
	try {
		return { kind: "ok", text: await responseText(req) };
	} catch (error) {
		const reason = unreachableCode(error);
		if (reason === null) {
			throw error;
		}
		return { kind: "unreachable", reason };
	}
}

const ErrorSchema = Type.Object({ code: Type.Number(), message: Type.String() });
const Response = Type.Union([Type.Object({ result: Type.Unknown() }), Type.Object({ error: ErrorSchema })]);

type CallParams<TMethod extends Method> = { readonly socket: string; readonly method: TMethod; readonly params: Params<TMethod> };

/** Call a method on the session listening at a socket. A session that is not listening, or does not answer in time, is unreachable. */
export async function call<TMethod extends Method>({ socket, method, params }: CallParams<TMethod>): Promise<CallResult<TMethod>> {
	const posted = await post(socket, JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }));
	if (posted.kind === "unreachable") {
		return posted;
	}
	return resultOf(method, readJson(posted.text));
}

function resultOf<TMethod extends Method>(method: TMethod, response: unknown): CallResult<TMethod> {
	if (!Value.Check(Response, response)) {
		throw new Error(`${method}: malformed response`);
	}
	if ("error" in response) {
		if (response.error.code === CODE.refused) {
			return { kind: "refused", message: response.error.message };
		}
		throw new Error(`${method}: ${response.error.message}`);
	}
	if (!isResult(method, response.result)) {
		throw new Error(`${method}: malformed result`);
	}
	return { kind: "ok", result: response.result };
}
