// exo's extension for pi, loaded with -e. pi has no approvals of its own, so
// every tool call goes to exo as a dialog and runs only if exo answers
// "allow"; any other answer is the reason it was blocked. It also connects
// exo's MCP server, declared directly so its calls show up as their own tools.
export default function (pi) {
	const url = process.env.EXO_PI_MCP_URL;
	if (url) {
		pi.registerMcpServer("exo", {
			url,
			headers: { Authorization: `Bearer ${process.env.EXO_PI_MCP_TOKEN}` },
			exposure: "direct",
		});
	}
	const browser = process.env.EXO_PI_PLAYWRIGHT;
	if (browser) {
		const [command, ...args] = JSON.parse(browser);
		pi.registerMcpServer("playwright", {
			command,
			args,
			exposure: "direct",
			timeout: 180,
		});
	}
	pi.on("tool_call", async (event, ctx) => {
		const call = {
			id: event.toolCallId,
			tool: event.toolName,
			input: event.input,
		};
		const answer = await ctx.ui.select(
			`exo:tool_call ${JSON.stringify(call)}`,
			["allow", "deny"],
		);
		if (answer === "allow") return undefined;
		return { block: true, reason: answer || "exo didn't allow this call." };
	});
}
