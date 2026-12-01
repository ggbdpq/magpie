package gui

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// jsFn lifts one function out of app.js without taking a whole megabyte of
// script into the Node stub. Braces inside strings, templates and comments
// are not the function's own braces.
func jsFn(src, name string) string {
	start := strings.Index(src, "function "+name+"(")
	if start < 0 {
		return ""
	}
	open := strings.IndexByte(src[start:], '{')
	if open < 0 {
		return ""
	}
	open += start
	depth, quote, template, line, block, esc := 0, byte(0), false, false, false, false
	for i := open; i < len(src); i++ {
		c := src[i]
		if esc {
			esc = false
			continue
		}
		if quote != 0 {
			if c == '\\' {
				esc = true
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if template {
			if c == '\\' {
				esc = true
			} else if c == '`' {
				template = false
			}
			continue
		}
		if line {
			if c == '\n' {
				line = false
			}
			continue
		}
		if block {
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				block, i = false, i+1
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '`':
			template = true
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				line, i = true, i+1
			} else if i+1 < len(src) && src[i+1] == '*' {
				block, i = true, i+1
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[start : i+1]
			}
		}
	}
	return ""
}

// TestTrayCardNamesUsedUpWindow drives the page's own panelQuotaCard with the
// reporter's Node + DOM stub: a 5-hour window at 0% used beside a 7-day window
// at 100% used must say which window is used up, keep both figures, and leave
// a partly used card alone.
func TestTrayCardNamesUsedUpWindow(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is needed to run the page's renderer: %v", err)
	}
	js, err := os.ReadFile("assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	parts := []string{`
const window = globalThis;
class El {
  constructor(tag) { this.tag = tag; this.nodeType = 1; this.children = []; this.dataset = {}; this.text = ""; this.title = "";
    this.classList = { add() {}, remove() {}, toggle() {}, contains() { return false; } };
    this.style = { setProperty() {} }; }
  set className(v) { this.cls = v; } get className() { return this.cls || ""; }
  set textContent(v) { this.text = String(v); } get textContent() { return this.text + this.children.map((c) => typeof c === "string" ? c : c.textContent).join(""); }
  append(...xs) { for (const x of xs) if (x !== undefined && x !== null) this.children.push(x); }
  setAttribute() {} querySelector() { return null; } focus() {}
}
globalThis.Node = El;
const document = { createElement: (tag) => new El(tag), createElementNS: () => new El("svg"), createTextNode: (s) => ({ nodeType: 3, textContent: String(s) }) };
const t = (s, v) => v ? String(s).replace(/\{(\w+)\}/g, (_, k) => v[k] ?? "{" + k + "}") : s;
const countFormat = { format: (n) => String(n) };
const planName = () => "", planTerm = () => "", trayCardID = () => "claude|u@example.com";
const panelWho = (q) => el("span", "pq-user", q.alias || q.user || q.name);
const quotaError = () => "", balanceRow = () => null, quotaCount = () => "";
const familyWindows = (ws) => ws, winName = (w) => t(w.name), ringName = (w) => t(w.name);
const shortWindow = (n) => t(n), ringParts = () => null;
const quotaRange = "on", quotaWindowLine = () => "", quotaEtaText = () => "";
const quotaSpark = () => null, claudeResets = () => null, cardActs = () => null;
const autoResetRow = () => null, creditsRow = () => null, panelOptsFolded = new Set();
const resetText = (at) => "Resets TEST", resetClock = () => "Resets TEST", resetTip = () => "", untilText = () => "";
const elapsedMark = () => "", elapsedTip = () => "", setQuotaLeft = () => {}, renderPanelQuota = () => {};
const pqLine = (say) => { const l = new El("span"); l.append(say); return l; };
const quotaRefresh = () => new El("button");
const svg = () => new El("svg");
const CHECK = "";
`}
	for _, name := range []string{"el", "to100", "quotaNoShare", "quotaFill", "quotaText", "panelQuotaCard"} {
		fn := jsFn(src, name)
		if fn == "" {
			t.Fatalf("app.js has no function %s", name)
		}
		parts = append(parts, fn, "\n")
	}
	parts = append(parts, `
let quotaLeft = true;
const future = "2027-01-01T10:00:00Z";
function draw(used5, used7) {
  const q = { provider: "claude", name: "Claude", user: "u@example.com", windows: [
    { name: "5 hours", used: used5, resetsAt: future },
    { name: "7 days", used: used7, resetsAt: future },
  ] };
  return panelQuotaCard(q).textContent;
}
console.log(JSON.stringify({ weekly: draw(0, 100), partial: draw(20, 90) }));
`)
	cmd := exec.Command(node, "-e", strings.Join(parts, ""))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("renderer failed: %v\n%s", err, out)
	}
	var got struct {
		Weekly  string `json:"weekly"`
		Partial string `json:"partial"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("renderer output %q: %v", out, err)
	}
	if !strings.Contains(got.Weekly, "7 days") || !strings.Contains(got.Weekly, "Used up") || !strings.Contains(got.Weekly, "Resets TEST") {
		t.Fatalf("tray card does not name the used-up weekly window and its reset: %q", got.Weekly)
	}
	if !strings.Contains(got.Weekly, "100%") || !strings.Contains(got.Weekly, "0%") {
		t.Fatalf("tray card changed the windows' own figures: %q", got.Weekly)
	}
	if strings.Contains(got.Partial, "Used up") {
		t.Fatalf("tray card says Used up for partly used windows: %q", got.Partial)
	}
}
