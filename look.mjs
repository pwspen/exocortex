// exo's look tool: load one page in headless Chromium, run the steps and print
// a screenshot with what went wrong as JSON. exo copies this file next to
// playwright-core in ~/.exo/tools and runs it there. See look.go.

import { chromium } from "playwright-core";

let input = "";
for await (const chunk of process.stdin) input += chunk;
const job = JSON.parse(input);

const out = {
	png: "",
	title: "",
	url: job.url,
	console: [],
	failed: [],
	read: [],
	error: "",
};
const browser = await chromium.launch();
try {
	const page = await browser.newPage({
		viewport: { width: job.width, height: job.height },
	});
	page.on("console", (m) => {
		if (m.type() === "error" || m.type() === "warning")
			out.console.push(`${m.type()}: ${m.text()}`);
	});
	page.on("pageerror", (e) => out.console.push(`exception: ${e.message}`));
	page.on("requestfailed", (r) =>
		out.failed.push(
			`${r.method()} ${r.url()}: ${r.failure()?.errorText ?? "failed"}`,
		),
	);
	page.on("response", (r) => {
		if (r.status() >= 400)
			out.failed.push(`${r.status()} ${r.request().method()} ${r.url()}`);
	});
	try {
		// Not networkidle: pages that hold an event stream open never reach it.
		await page.goto(job.url, { waitUntil: "load", timeout: 30000 });
		await page.waitForTimeout(500);
		for (const s of job.steps ?? []) {
			const at = s.selector ? page.locator(s.selector).first() : null;
			const need = () => {
				if (!at) throw new Error(`${s.action} needs a selector`);
				return at;
			};
			switch (s.action) {
				case "click":
					await need().click({ timeout: 10000 });
					break;
				case "fill":
					await need().fill(s.text ?? "", { timeout: 10000 });
					break;
				case "press":
					await (at
						? at.press(s.text ?? "Enter", { timeout: 10000 })
						: page.keyboard.press(s.text ?? "Enter"));
					break;
				case "hover":
					await need().hover({ timeout: 10000 });
					break;
				case "wait":
					await (at
						? at.waitFor({ timeout: 15000 })
						: page.waitForTimeout(Math.min(s.ms ?? 500, 10000)));
					break;
				case "read":
					out.read.push(
						`${s.selector}: ${await need().innerText({ timeout: 10000 })}`,
					);
					break;
				default:
					throw new Error(`unknown action ${s.action}`);
			}
			await page.waitForTimeout(150);
		}
	} catch (e) {
		out.error = e instanceof Error ? e.message.split("\n")[0] : String(e);
	}
	out.title = await page.title();
	out.url = page.url();
	out.png = (await page.screenshot({ fullPage: !!job.fullPage })).toString(
		"base64",
	);
} finally {
	await browser.close();
}
process.stdout.write(JSON.stringify(out));
