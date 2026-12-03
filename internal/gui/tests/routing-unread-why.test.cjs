// Run with Node's test runner and Playwright on the module path; see README.md.
// miniersliu (#5085): a careful provider held a saved Claude account on a
// reading hours old, and its row said the capped figure alone — "已用
// 30%，超过 90% 上限" — a window at 30% said to be past a 90% cap, while
// the real reason, "its usage couldn't be read", was only in the routing
// log. A member the caps held as its usage can't be told now says why, by
// its kind — couldn't be read, not read yet, last read a while ago — in
// the request's story and on its accounts row, in every language the page
// speaks; a row held at its cap with its usage told keeps the capped
// words. All APIs are faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();
// the saved account: careful held it (a 90% cap) on a reading hours old,
// so the reading's why rides along with the cap it was held by
const saved = { id: "claude@saved@example.com", provider: "claude", name: "Claude", who: "saved@example.com", kind: "account", agent: "claude",
  known: true, plan: "team", model: "claude-opus-4-6", capped: 90, used: 30, unread: "its usage couldn't be read", unlisted: true };
// the account Claude Code is on, asked and answered
const mine = { id: "claude@me@example.com", provider: "claude", name: "Claude", who: "me@example.com", kind: "account", agent: "claude",
  known: true, plan: "team", model: "claude-opus-4-6" };
const route = { id: 7, seq: 7, time: iso(now - 2000), agent: "claude", model: "claude-opus-4-6", provider: "claude",
  done: true, status: 200, ms: 900, tokens: 19,
  group: { id: "claude", name: "Claude", members: ["claude/claude-opus-4-6"] },
  order: [mine], tries: [{ id: mine.id, model: "claude-opus-4-6", start: iso(now - 2000), done: true, status: 200, ms: 800 }],
  left: [saved] };

function serve(lang) {
  const state = { agents: [{ id: "claude", name: "Claude Code", fields: [] }], profiles: [], settings: { lang, theme: "light", quotaLeft: true } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return r.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {}); // nothing more comes
      return json({ mine: true, now: new Date().toISOString(), seq: 7, totals: { requests: 1, rerouted: 0, errors: 0 }, routes: [route] });
    }
    if (url.pathname === "/api/usage/quotas") return json([{ provider: "claude", user: saved.who, windows: [{ name: "5 hours", used: 30 }] }]);
    if (url.pathname === "/api/usage/quotas/history") return json([]);
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ models: [], groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// What the held account's story line and its accounts row say now, and
// the capped words neither says any more — the reader-facing strings,
// independent of the translation lookup.
const words = {
  ko: { story: "제외: 사용량을 읽을 수 없어요. 다시 읽을 때까지 소진된 것으로 봐요.",
        row: "보류: 사용량을 읽을 수 없어 소진된 것으로 봐요",
        wasStory: "계정에 설정한 상한",
        wasRow: "사용량 상한 90%에서 멈춤" },
  en: { story: "is left out: its usage couldn't be read, and an account whose usage is unknown counts as used up until it is read again.",
        row: "held: its usage couldn't be read, and an account whose usage is unknown counts as used up",
        wasStory: "cap set on the account, so it counts as used up until that window renews.",
        wasRow: "held at its 90% usage cap" },
  zh: { story: "不参与：它的用量读不出来，用量未知的账号在重新读到之前视为已用完。",
        row: "已挡下：用量读不出来，用量未知的账号视为已用完",
        wasStory: "超过该账号的",
        wasRow: "已达 90% 用量上限" },
  "zh-TW": { story: "不參與：它的用量讀不出來，用量未知的帳號在重新讀到之前視為已用完。",
        row: "已擋下：用量讀不出來，用量未知的帳號視為已用完",
        wasStory: "超過該帳號的",
        wasRow: "已達 90% 用量上限" },
  ja: { story: "は除外：使用量を読み取れず、使用量が未知のアカウントは再び読み取れるまで使い切ったものとみなします。",
        row: "保留: 使用量を読み取れず、使用量が未知のアカウントは使い切ったものとみなします",
        wasStory: "アカウントに設定された上限",
        wasRow: "使用量上限 90% で停止中" },
  de: { story: "wird übergangen: Seine Nutzung ließ sich nicht lesen, und ein Konto mit unbekannter Nutzung gilt, bis sie wieder gelesen wird, als aufgebraucht.",
        row: "gehalten: Nutzung ließ sich nicht lesen, ein Konto mit unbekannter Nutzung gilt als aufgebraucht",
        wasStory: "über dem für das Konto gesetzten Limit",
        wasRow: "am Nutzungslimit von 90 % angehalten" },
};

const rowOf = (page, who) => page.locator(".rt-accts > li", { hasText: who }).first();

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: a careful-held account says why its usage wasn't read`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of Object.keys(words)) {
      for (const width of [1100, 420]) {
        await t.test(`${lang} at ${width}px`, async () => {
          const ctx = await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" });
          try {
            const page = await ctx.newPage();
            page.setDefaultTimeout(5000);
            page.setDefaultNavigationTimeout(60000);
            const errors = [];
            page.on("pageerror", (e) => errors.push(e.message));
            await page.route("**/*", serve(lang));
            await page.goto("http://magpie.test/?view=routing");
            const w = words[lang];
            // open the request: the request's story names the unread
            // reason, not the capped figure
            await page.locator(".rt-req").first().evaluate((e) => e.click());
            await page.waitForFunction((s) => document.querySelector(".rt-steps")?.textContent.includes(s), w.story, { timeout: 5000 }).catch(() => {});
            const story = await page.locator(".rt-steps").textContent();
            assert.ok(story.includes(w.story), `${lang}: the story says ${JSON.stringify(story.slice(0, 300))}`);
            // the accounts row says the same, in its own words
            const rowEl = rowOf(page, "saved@example.com");
            await rowEl.waitFor();
            await page.waitForFunction((s) => [...document.querySelectorAll(".rt-accts > li")].some((l) => l.textContent.includes(s)), w.row, { timeout: 5000 }).catch(() => {});
            const row = await rowEl.textContent();
            assert.ok(row.includes(w.row), `${lang}: the row says ${JSON.stringify(row)}`);
            // and neither says the capped figure any more
            assert.ok(!story.includes(w.wasStory), `${lang}: the story still says the capped figure`);
            assert.ok(!row.includes(w.wasRow), `${lang}: the row still says the capped figure`);
            const over = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
            assert.ok(over <= 1, `${lang} at ${width}: ${over}px past`);
            assert.deepEqual(errors, []);
          } finally {
            await ctx.close();
          }
        });
      }
    }
  });
}
