const { chromium } = require("../../../../web/node_modules/playwright");
const fs = require("node:fs");

async function main() {
  const [origin, screenshot] = process.argv.slice(2);
  const msg = JSON.parse(fs.readFileSync(0, "utf8"));
  if (!/^[A-Za-z0-9+/]{43}=$/.test(msg.pin)) throw new Error("Invalid test certificate pin");
  const browser = await chromium.launch({
    args: ["--no-proxy-server", "--disable-background-networking", "--ignore-certificate-errors-spki-list=" + msg.pin],
  });
  try {
    const ids = [msg.session, msg.healthy_session];
    for (const [index, id] of ids.entries()) {
      const context = await browser.newContext({httpCredentials: {...msg.users[index], origin}, serviceWorkers: "block"});
      await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
      const page = await context.newPage();
      const snapshot = page.waitForResponse(res => res.url() === origin + "/api/v1/views/worker_detail/" + id && res.status() === 200);
      await page.goto(origin + "/workers/" + id, {waitUntil: "domcontentloaded"});
      await snapshot;
      const actual = await page.evaluate(async path => (await fetch(path)).status,
        "/api/v1/views/worker_detail/" + ids[1-index]);
      if (actual !== 404) throw new Error("Peer Session is visible");
      if (index === 0) {
        const panel = page.locator(".attention-section").filter({has: page.getByRole("heading", {name: "Needs your input", exact: true})});
        await panel.waitFor({state:"visible",timeout:15000});
        if (await panel.locator(".stage-copy").innerText() !== msg.hint) throw new Error("Incorrect recovery prompt");
        await panel.screenshot({path:screenshot});
        if (msg.manage_account) {
          await page.getByRole("link",{name:"管理我的 Codex 订阅"}).click();
          await page.getByRole("button",{name:"重新登录"}).click();
          await page.getByRole("link",{name:"打开 Codex 授权页"}).waitFor({timeout:30000});
        }
      } else if (await page.getByText(msg.hint, {exact:true}).isVisible()) {
        throw new Error("Healthy context displays peer recovery prompt");
      }
      await context.close();
    }
  } finally {
    await browser.close();
  }
}
main().catch(error => {console.error(error.message); process.exitCode = 1;});
