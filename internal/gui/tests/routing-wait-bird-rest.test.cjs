//// Run with Node's test runner and Playwright on the module path; see README.md.
// A request waiting at magpie for its routing keeps its magpie on its dot
// when the stage moves under it (#9473, mumuyouqian: a large group folded
// and the bird stayed where it was, ~300px under the diagram, over the
// log's text). #1859 had the dot follow its wire on every layout change
// (holdAll); the magpie on it was never posed again. Here a group of 13
// providers alone on the stage shows its rows; a request comes by another
// route, so the group has a heading over its rows and the stage moves,
// and the group is then folded from its heading. No backend, the API is
// faked here. MAGPIE_ROUTING_ASSETS runs it on older assets.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ROUTING_ASSETS || path.resolve(__dirname, "../assets"));
const now = new Date();
const ago = (s) => new Date(now.getTime() - s * 1e3).toISOString();
const M = "glm-5";
const names13 = ["Zhipu", "Moonshot", "DeepSeek", "Qwen", "MiniMax", "StepFun", "Volcengine", "Baidu", "Tencent", "SiliconFlow",
  "OpenRouter", "Groq", "Together"];
const big = names13.map((name, i) => ({ id: `p${i}@u${i}@x.test`, provider: `p${i}`, name, who: `u${i}@x.test`, kind: "account", model: M }));
const group = { id: "big", name: "Big", routing: "", members: big.map((w) => `${w.provider}/${M}`) };
const answered = (id) => ({ id, seq: id, time: ago(60 - id), agent: "claude", model: "group/big", provider: big[0].provider, done: true, status: 200, ms: 900, tokens: 1200,
  group, order: big, tries: [{ id: big[0].id, model: M, start: ago(59 - id), done: true, status: 200, ms: 900 }] });
// routing hasn't picked yet: nothing tried, not done
const waiting = (id) => ({ id, seq: id, time: ago(60 - id), agent: "claude", model: "group/big", provider: big[0].provider, done: false, group, order: big, tries: [] });
const other = { id: 3, seq: 3, time: ago(57), agent: "claude", model: "gpt-6.1-sol", provider: "openai", done: true, status: 200, ms: 900, tokens: 1200,
  order: [{ id: "codex", provider: "openai", name: "OpenAI", who: "Codex's own sign-in", kind: "account", agent: "claude", model: "gpt-6.1-sol" }],
  tries: [{ id: "codex", model: "gpt-6.1-sol", start: ago(30), done: true, status: 200, ms: 900 }] };

function serve(live) {
  return async (request) => {
    const url = new URL(request.request().url());
    const json = (data) => request.fulfill({ json: data });
    if (url.pathname === "/boot.js") return request.fulfill({ contentType: "text/javascript", body: 'window.bootPrefs = {lang:"en",theme:"light",web:true};' });
    if (url.pathname === "/wails/runtime.js") return request.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [{ id: "claude", name: "Claude Code", fields: [] }], profiles: [], settings: { lang: "en", theme: "light" } });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) {
        if (live.queued.length) return json(live.queued.shift());
        live.pending.push(request);
        return;
      }
      return json({ mine: true, now: now.toISOString(), seq: 1, totals: { requests: 1, rerouted: 0, errors: 0 }, routes: [answered(1)] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await request.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: a magpie waiting at magpie for a route sits on its dot once the group folds under its heading`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    // tall enough that the group's 13 rows stay: alone on the stage, it has no heading
    const page = await browser.newPage({ viewport: { width: 1440, height: 1400 } });
    page.setDefaultTimeout(5000);
    page.setDefaultNavigationTimeout(60000);
    const errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    const live = { pending: [], queued: [], seq: 1 };
    await page.route("**/*", serve(live));
    const send = (...routes) => {
      const d = { mine: true, now: new Date().toISOString(), seq: ++live.seq, totals: { requests: live.seq }, routes };
      const r = live.pending.shift();
      if (r) r.fulfill({ json: d }); else live.queued.push(d);
    };
    // the dot and its magpie in the sky, in the page's own pixels
    const sky = () => page.evaluate(() => {
      const dot = document.querySelector(".rt-sky .pkt"), bird = document.querySelector(".rt-sky .rt-flier.req:not(.away)");
      if (!dot || !bird) return null;
      const m = /^translate\((\S+) (\S+)\)/.exec(bird.getAttribute("transform") || "");
      const k = dot.closest("svg").getScreenCTM(), d = new DOMPoint(Number(dot.getAttribute("cx")), Number(dot.getAttribute("cy"))).matrixTransform(k);
      const b = new DOMPoint(Number(m[1]), Number(m[2])).matrixTransform(k);
      return { dot: [d.x, d.y], bird: [b.x, b.y], rows: document.querySelectorAll(".rt-accts > li").length };
    });
    const settled = async () => {
      // the same reading three frames running
      let last = null;
      for (let i = 0; i < 60; i++) {
        await page.evaluate(() => new Promise((r) => requestAnimationFrame(r)));
        const s = await sky();
        if (s && last && JSON.stringify(s) === JSON.stringify(last)) return s;
        last = s;
      }
      return last;
    };

    await page.goto("http://magpie.test/?view=routing");
    await page.locator(".rt-accts li.on").first().waitFor();
    assert.equal(await page.locator(".rt-accts > li").count(), 13, "the group's rows, alone on the stage");
    assert.equal(await page.locator(".rt-accts li.rt-route").count(), 0, "no heading");
    await page.evaluate(() => document.fonts.ready);

    // a request on the group, routing not picked yet: it flies to magpie and waits there
    send(waiting(2));
    await page.waitForFunction(() => document.querySelector(".rt-sky .rt-flier.req"));
    const before = await settled();
    assert.ok(before, "the waiting dot and its magpie are on the stage");
    const off = (s) => Math.hypot(s.dot[0] - s.bird[0], s.dot[1] - s.bird[1]);
    assert.ok(off(before) < 1, `the magpie sat ${off(before)}px from its dot before the fold`);

    // a request comes by another route: the group is no longer alone and
    // has its heading over its rows, and the stage moves under the dot;
    // once that request is answered, the waiting dot and its magpie are
    // the only ones on the stage
    send(waiting(2), other);
    const head = page.locator(".rt-accts li.rt-route").first();
    await head.waitFor();
    await page.waitForFunction(() => document.querySelectorAll(".rt-sky .pkt").length === 1 && document.querySelectorAll(".rt-sky .rt-flier.req:not(.away)").length === 1, null, { timeout: 15000 });
    assert.equal(await head.getAttribute("aria-expanded"), "true", "the group's rows are under its heading");
    const open = await settled();
    assert.ok(open, "the waiting dot and its magpie are on the stage");
    assert.ok(off(open) < 1, `the magpie sits ${off(open).toFixed(1)}px from its dot under the heading`);

    // the group folds into its heading: the stage moves up under the dot,
    // which follows its wire (#1859), and the magpie with it
    await head.click();
    await page.waitForFunction(() => !document.querySelector(".rt-accts li.rt-route").classList.contains("open"));
    const folded = await settled();
    assert.ok(folded, "still waiting, its dot and magpie still on the stage");
    assert.ok(folded.rows < open.rows, `${folded.rows} rows: the group folded`);
    assert.ok(folded.dot[1] < open.dot[1] - 200, `the dot went from ${open.dot[1]} to ${folded.dot[1]}`);
    assert.ok(off(folded) < 1, `the magpie sits ${off(folded).toFixed(1)}px from its dot once the group folded`);
    assert.deepEqual(errors, []);
  });
}
