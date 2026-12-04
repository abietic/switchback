const { chromium } = require("../../../../web/node_modules/playwright");
const fs = require("node:fs");

async function main() {
  const [origin, session, expected, screenshot] = process.argv.slice(2);
  const browser = await chromium.launch({
    args: ["--no-proxy-server", "--disable-background-networking"],
  });
  try {
    const context = await browser.newContext({ serviceWorkers: "block" });
    await context.route("**/*", route => new URL(route.request().url()).origin === origin
      ? route.continue() : route.abort());
    const page = await context.newPage();
    await page.goto(origin + "/workers/" + session, { waitUntil: "domcontentloaded" });
    const panel = page.locator(".attention-section").filter({
      has: page.getByRole("heading", { name: "Needs your input", exact: true }),
    });
    await panel.waitFor({ state: "visible", timeout: 15000 });
    const actual = await panel.locator(".stage-copy").innerText();
    if (actual !== expected) throw new Error("Unexpected recovery guidance: " + actual);
    await panel.screenshot({ path: screenshot });
    fs.writeFileSync(screenshot.replace(/\.png$/, ".json"), JSON.stringify({ session, actual }, null, 2));
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error.message); process.exitCode = 1; });
