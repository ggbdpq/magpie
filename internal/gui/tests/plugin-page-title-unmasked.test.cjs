// Run with Node's test runner and Playwright on the module path; see README.md.
// Hide accounts hides accounts, not the window's own chrome (#10475:
// light-cheng's account is named Light, and with Hide accounts on a plugin
// page's tab in the sidebar and its title in the top bar, "Light Decision
// 决策配置", read as stand-in letters: no account is named there). A plugin
// page's title is the plugin's, as its name is (plugin-name-unmasked): it
// is never blurred, while the account still is on its row. Chromium and
// WebKit, in English and Chinese.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const TITLE = "Light Decision 决策配置", ACCOUNT = "Light", PAGE = "light-decision";

function serve(lang) {
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  const providers = () => ({
    providers: [{ id: "codex", name: "Codex", icon: "openai", models: [], agents: [], key: {}, account: { agent: "codex", agentName: "Codex", agentIcon: "openai", user: ACCOUNT, logins: [{ user: ACCOUNT, active: true, on: true }] } }],
    presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [],
  });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/settings") return json(state.settings);
    if (url.pathname === "/api/providers") return json(providers());
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    // the plugin's page: its title holds the account's name; its frame never loads here
    if (url.pathname === "/api/plugin-pages") return json([{ key: PAGE, name: "Light Decision", title: TITLE, titles: {}, url: "/_magpie/plugin/light/page.html" }]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: with Hide accounts on, a plugin page's title is not blurred as an account`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const context = await browser.newContext({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" });
      await context.addInitScript(() => { try { localStorage.setItem("magpie.maskEmails", "1"); localStorage.setItem("magpie.navLayout", "side"); } catch {} });
      const page = await context.newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang));
      await page.goto(`http://magpie.test/?view=${PAGE}`);

      // the blur is on: a text with the account's name on this very page is hidden
      await page.waitForFunction((t) => document.querySelector("#nav button[data-plugin-page]")?.textContent.includes("Decision"), TITLE);
      await page.evaluate(() => {
        const d = document.createElement("div");
        d.id = "sample";
        d.textContent = "Light";
        document.querySelector("#view-light-decision").append(d);
      });
      await page.waitForFunction(() => document.querySelector("#sample .pii")?.dataset.raw === "Light");
      // what is drawn is blurred a frame later, if at all
      await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));

      const tab = page.locator(`#nav button[data-plugin-page][data-view="${PAGE}"]`);
      assert.equal(await tab.locator(".pii").count(), 0, "the sidebar tab's title is not blurred");
      assert.equal((await tab.textContent()).trim(), TITLE, "the sidebar tab names the page");
      assert.equal(await page.locator("#crumb .pii").count(), 0, "the top bar's title is not blurred");
      assert.ok((await page.locator("#crumb").textContent()).includes(TITLE), "the top bar names the page");

      // the account itself is still hidden: on its row, and its page's tab again once left
      await page.locator('#nav button[data-view="providers"]').click();
      await page.waitForFunction((a) => document.querySelector(`#view-providers .pii[data-raw="${a}"]`), ACCOUNT);
      assert.equal(await page.evaluate((a) => document.querySelector("#view-providers").innerText.includes(a), ACCOUNT), false, "the account stays hidden on its row");
      assert.equal(await tab.locator(".pii").count(), 0, "the sidebar tab's title is still not blurred");

      assert.deepEqual(errors, []);
      await context.close();
    });
  }
}
