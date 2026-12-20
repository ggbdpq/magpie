// Run with Node's test runner and Playwright on the module path; see README.md.
// A client the user named from a request's details (the Look setting,
// settings.clientLooks) is named and drawn with its icon on the Context tab
// too, as it is on Usage and Routing (SeverusZh: #10621). /api/state lists
// only the clients magpie knows as agents, so the Context tab read a named
// one by its raw id and the generic icon. The agents magpie knows keep
// their own names. In every language, in both engines, at a phone's width
// and a desk's, nothing wider than the page.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const ago = (m) => new Date(now - m * 60000).toISOString();
const card = (agent, requests, sessions, more = {}) => ({
  agent, requests, sessions, errors: 0, calls: requests, median: 3000, p90: 6000, baseline: 1200, window: 200000, cache: 0, growth: 0, peakFill: 0, compacts: 0,
  shares: { system: 0.4, chat: 0.6 }, mcp: 0, score: 65,
  scores: [{ key: "cache", points: 0, most: 35 }, { key: "lean", points: 25, most: 25 }, { key: "pace", points: 20, most: 20 }, { key: "reliable", points: 20, most: 20 }],
  tags: [], models: ["deepseek-v4"], latestId: 9, latestTime: ago(3), ...more,
});
const point = (id, m) => ({ id, time: ago(m), tokens: 3000 });
const context = {
  days: 7,
  agents: [card("Orca-Pi", 20, 2), card("codex", 5, 1)],
  sessions: [
    { agent: "Orca-Pi", key: "s-pi", title: "Port the parser", model: "deepseek-v4", first: ago(20), last: ago(5), requests: 2, peak: 3000, window: 200000, latestId: 7, points: [point(6, 20), point(7, 5)] },
    { agent: "codex", key: "s-codex", title: "Read the log", model: "gpt-5.6", first: ago(20), last: ago(5), requests: 2, peak: 3000, window: 200000, latestId: 7, points: [point(6, 20), point(7, 5)] },
  ],
};
const PIC = "file:d82978781b824273.svg";

function serve(lang, looks) {
  const state = { agents: [{ id: "codex", name: "Codex", path: "/test/codex", fields: [] }], profiles: [], settings: { lang, theme: "light", clientLooks: looks } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return r.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/icons/d82978781b824273.svg") return r.fulfill({ contentType: "image/svg+xml", body: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="#c33"/></svg>' });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/tune") return json({ days: 7, agents: [] });
    if (url.pathname === "/api/context") return json(context);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 0, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file).catch(() => ""), contentType, status: 200 });
  };
}

const NAMED = "Orca · Pi";
const langs = (process.env.LANGS ? process.env.LANGS.split(",") : ["en", "zh"]);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: the Context tab names a client the user named, with its icon`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    const errors = [];
    t.after(async () => {
      if (errors.length) console.log(errors);
      await browser.close();
    });
    for (const lang of langs) for (const [width, height] of [[360, 760], [1100, 760]]) {
      await t.test(`${lang}, ${width}x${height}`, async () => {
        const ctx = await browser.newContext({ viewport: { width, height }, reducedMotion: "reduce" });
        await ctx.addInitScript(() => { try { localStorage.setItem("magpie.usageTab", "context"); } catch {} });
        const page = await ctx.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        // a look under an agent magpie knows never stands over it
        await page.route("**/*", serve(lang, { "Orca-Pi": { name: NAMED, icon: PIC }, codex: { name: "Not Codex", icon: "" } }));
        await page.goto("http://magpie.test/?view=usage");
        const cards = page.locator(".ctx-agents:not(.ctx-tunes) .ctx-agent");
        await cards.nth(1).waitFor();
        assert.equal(await cards.count(), 2);
        // the state's names can answer after a first history: an agent's
        // card is drawn by its id until then
        await cards.filter({ hasText: /^Codex/ }).locator(".ctx-who b", { hasText: /^Codex$/ }).waitFor();
        const named = cards.filter({ hasText: NAMED });
        // the card is named as the user named it, and drawn with its icon
        assert.equal(await named.count(), 1, `a card is named ${NAMED}`);
        assert.equal(await named.locator(".ctx-who b").textContent(), NAMED);
        const ic = named.locator(".ctx-agent-head .ic").first();
        assert.equal(await ic.getAttribute("data-icon"), PIC, "the card's icon is the one the user gave");
        assert.equal(await ic.locator("img").count(), 1);
        assert.equal(await page.locator(".ctx-agent", { hasText: "Orca-Pi" }).count(), 0, "no card says the raw id");
        assert.equal(await cards.filter({ hasText: /^Codex/ }).locator(".ctx-who b").textContent(), "Codex", "an agent magpie knows keeps its own name");
        assert.equal(await page.locator(".ctx-agent", { hasText: "Not Codex" }).count(), 0);
        // a session of that client is named so too
        const row = page.locator(".ctx-sess .ctx-sess-row", { hasText: "Port the parser" });
        assert.equal(await row.count(), 1);
        assert.equal(await row.locator(".ic").first().getAttribute("data-icon"), PIC);

        const fit = await page.evaluate(() => [document.documentElement.scrollWidth, document.documentElement.clientWidth]);
        assert(fit[0] <= fit[1] + 1, "no sideways scroll: " + fit);
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-${width}-context-client-look.png`) });
        }
        assert.deepEqual(errors, []);
        await ctx.close();
      });
    }
  });
}
