/**
 * Colours the bash tool's command with Pi's syntax highlighter, in the theme's
 * syntax colours. Pi draws the whole command in one colour (toolTitle), so a
 * long script reads as a solid block.
 *
 * The built-in renderCall still runs, for the row's timer; only its text is
 * replaced. The tool itself and its output are unchanged.
 */
import { createBashToolDefinition, type ExtensionAPI, highlightCode } from "@earendil-works/pi-coding-agent";
import type { Text } from "@earendil-works/pi-tui";

export default function (pi: ExtensionAPI) {
	const bash = createBashToolDefinition(process.cwd());
	const builtIn = bash.renderCall!;
	pi.registerTool({
		...bash,
		renderCall(args, theme, context) {
			const text = builtIn(args, theme, context) as Text;
			if (typeof args?.command !== "string" || args.command === "") {
				return text; // pending or invalid: keep Pi's placeholder
			}
			const timeout = args.timeout ? theme.fg("muted", ` (timeout ${args.timeout}s)`) : "";
			const prompt = theme.fg("toolTitle", theme.bold("$ "));
			text.setText(prompt + highlightCode(args.command, "bash").join("\n") + timeout);
			return text;
		},
	});
}
