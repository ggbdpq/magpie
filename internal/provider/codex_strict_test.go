package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func strictTool(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func asJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// Each rule codexToolStrict holds a tool to, as the ChatGPT backend
// answered it on 2026-11-19 (codex_strict.go).
func TestCodexToolStrict(t *testing.T) {
	obj := func(props, req string) string {
		return `{"type":"object","additionalProperties":false,"properties":` + props + `,"required":` + req + `}`
	}
	for _, c := range []struct {
		name, tool string
		strict     bool
		params     string // "" for as sent
	}{
		{"left out", `{"type":"function","name":"f","parameters":` + obj(`{"q":{"oneOf":[{"type":"string"},{"type":"number"}]}}`, `["q"]`) + `}`, false, ""},
		{"not a bool", `{"type":"function","name":"f","strict":"yes","parameters":` + obj(`{"q":{"type":"string"}}`, `["q"]`) + `}`, false, ""},
		{"false kept", `{"type":"function","name":"f","strict":false,"parameters":{"type":"object","properties":{"q":{"allOf":[{"type":"string"}]}}}}`, false, ""},
		{"true fits", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"anyOf":[{"type":"string"},{"type":"null"}]},"n":{"type":["string","number"]}}`, `["q","n"]`) + `}`, true, ""},
		{"true, oneOf as anyOf", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"oneOf":[{"type":"string"},{"type":"number"}]},"oneOf":{"type":"string"}}`, `["q","oneOf"]`) + `}`,
			true, obj(`{"q":{"anyOf":[{"type":"string"},{"type":"number"}]},"oneOf":{"type":"string"}}`, `["q","oneOf"]`)},
		{"true, oneOf in items and $defs", `{"type":"function","name":"f","strict":true,"parameters":{"type":"object","additionalProperties":false,"required":["a"],"properties":{"a":{"type":"array","items":{"oneOf":[{"$ref":"#/$defs/x"},{"type":"null"}]}}},"$defs":{"x":{"oneOf":[{"type":"integer","const":1},{"type":"integer","const":2}]}}}}`,
			true, `{"type":"object","additionalProperties":false,"required":["a"],"properties":{"a":{"type":"array","items":{"anyOf":[{"$ref":"#/$defs/x"},{"type":"null"}]}}},"$defs":{"x":{"anyOf":[{"type":"integer","const":1},{"type":"integer","const":2}]}}}`},
		{"true, oneOf and an optional property", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"oneOf":[{"type":"string"},{"type":"number"}]},"p":{"type":"number"}}`, `["q"]`) + `}`, false, ""},
		{"true, allOf", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"allOf":[{"type":"string"}]}}`, `["q"]`) + `}`, false, ""},
		{"true, if", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"type":"string","if":{"const":"a"}}}`, `["q"]`) + `}`, false, ""},
		{"true, not", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"not":{"type":"null"}}}`, `["q"]`) + `}`, false, ""},
		{"true, uniqueItems", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"type":"array","items":{"type":"string"},"uniqueItems":true}}`, `["q"]`) + `}`, false, ""},
		{"true, lookaround", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"type":"string","pattern":"^(?!/etc)"}}`, `["q"]`) + `}`, false, ""},
		{"true, more allowed", `{"type":"function","name":"f","strict":true,"parameters":{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}}`, false, ""},
		{"true, open object inside", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"type":"object"}}`, `["q"]`) + `}`, false, ""},
		{"true, a const alone", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"oneOf":[{"const":"a"},{"const":"b"}]}}`, `["q"]`) + `}`, false, ""},
		{"true, an enum alone", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"oneOf":[{"enum":["a"]},{"type":"number"}]}}`, `["q"]`) + `}`,
			true, obj(`{"q":{"anyOf":[{"enum":["a"]},{"type":"number"}]}}`, `["q"]`)},
		{"true, root anyOf", `{"type":"function","name":"f","strict":true,"parameters":{"anyOf":[` + obj(`{"q":{"type":"string"}}`, `["q"]`) + `]}}`, false, ""},
		{"true, no parameters", `{"type":"function","name":"f","strict":true}`, false, ""},
		{"true, a discriminator", `{"type":"function","name":"preview_demo","strict":true,"parameters":{"type":"object","additionalProperties":false,"properties":{"mode":{"type":"string","enum":["clear","edit"]},"entries":{"type":"array","items":{"anyOf":[{"type":"object","properties":{"kind":{"type":"string","const":"rename"},"label":{"type":"string"}},"required":["kind","label"],"additionalProperties":false},{"type":"object","properties":{"kind":{"type":"string","const":"resize"},"size":{"type":"integer"}},"required":["kind","size"],"additionalProperties":false}],"discriminator":{"propertyName":"kind"}}}},"required":["mode","entries"]}}`,
			true, `{"type":"object","additionalProperties":false,"properties":{"mode":{"type":"string","enum":["clear","edit"]},"entries":{"type":"array","items":{"anyOf":[{"type":"object","properties":{"kind":{"type":"string","const":"rename"},"label":{"type":"string"}},"required":["kind","label"],"additionalProperties":false},{"type":"object","properties":{"kind":{"type":"string","const":"resize"},"size":{"type":"integer"}},"required":["kind","size"],"additionalProperties":false}]}}},"required":["mode","entries"]}`},
		{"true, a discriminator and oneOf", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"oneOf":[{"type":"string","const":"a"},{"type":"string","const":"b"}],"discriminator":{"propertyName":"q"}}}`, `["q"]`) + `}`,
			true, obj(`{"q":{"anyOf":[{"type":"string","const":"a"},{"type":"string","const":"b"}]}}`, `["q"]`)},
		{"true, a discriminator and allOf", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"q":{"allOf":[{"type":"string"}],"discriminator":{"propertyName":"q"}}}`, `["q"]`) + `}`, false, ""},
		{"true, a property named discriminator", `{"type":"function","name":"f","strict":true,"parameters":` + obj(`{"discriminator":{"type":"string"}}`, `["discriminator"]`) + `}`, true, ""},
	} {
		tool := strictTool(t, c.tool)
		before := asJSON(tool["parameters"])
		codexStrictTool(tool)
		if tool["strict"] != c.strict {
			t.Errorf("%s: strict %v, want %v", c.name, tool["strict"], c.strict)
		}
		want := before
		if c.params != "" {
			want = asJSON(strictTool(t, c.params))
		}
		if got := asJSON(tool["parameters"]); got != want {
			t.Errorf("%s: parameters\n %s\nwant\n %s", c.name, got, want)
		}
	}

	// every place a Codex request holds function tools
	m := strictTool(t, `{"tools":[{"type":"function","name":"a"},{"type":"namespace","name":"ns","tools":[{"type":"function","name":"b"}]},{"type":"web_search"}],
	  "input":[{"type":"additional_tools","tools":[{"type":"function","name":"c"}]},{"type":"tool_search_output","tools":[{"type":"function","name":"d"}]},{"type":"message","role":"user","content":"x"}]}`)
	if !codexToolStrict(m) {
		t.Fatal("nothing changed")
	}
	got := asJSON(m)
	for _, want := range []string{`{"name":"a","strict":false,"type":"function"}`, `{"name":"b","strict":false,"type":"function"}`,
		`{"name":"c","strict":false,"type":"function"}`, `{"name":"d","strict":false,"type":"function"}`, `{"type":"web_search"}`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if codexToolStrict(m) {
		t.Error("a second pass changed something")
	}
}

// A client's strict holds for a tool whose parameters carry a
// discriminator: the keyword itself is no rule, so codexBody sends a copy
// of the parameters without it and the strict the client asked, the
// anyOf and its branches' const and required as they were (#10585). The
// dynamic tools of the input go through the same check.
func TestCodexBodyKeepsStrictWithADiscriminator(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	const params = `{"type":"object","additionalProperties":false,"properties":{"mode":{"type":"string","enum":["clear","edit"]},"entries":{"type":"array","items":{"anyOf":[{"type":"object","properties":{"kind":{"type":"string","const":"rename"},"label":{"type":"string"}},"required":["kind","label"],"additionalProperties":false},{"type":"object","properties":{"kind":{"type":"string","const":"resize"},"size":{"type":"integer"}},"required":["kind","size"],"additionalProperties":false}],"discriminator":{"propertyName":"kind"}}}},"required":["mode","entries"]}`
	tool := `{"type":"function","name":"preview_demo","description":"Preview a synthetic queue change; no external action.","strict":true,"parameters":` + params + `}`
	check := func(out []byte) {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatal(err)
		}
		got := codexFunctionTool(m, "preview_demo")
		if got == nil {
			t.Fatalf("no preview_demo in %s", out)
		}
		if got["strict"] != true {
			t.Fatalf("strict %v, want true: %s", got["strict"], out)
		}
		p, _ := got["parameters"].(map[string]any)
		if hasKey(p, "discriminator") {
			t.Fatalf("discriminator kept: %s", out)
		}
		props, _ := p["properties"].(map[string]any)
		entries, _ := props["entries"].(map[string]any)
		items, _ := entries["items"].(map[string]any)
		if _, ok := items["anyOf"]; !ok {
			t.Fatalf("anyOf lost: %s", out)
		}
	}
	check(codexBody([]byte(`{"model":"gpt-6.1","instructions":"Call preview_demo exactly once.","input":[{"type":"message","role":"user","content":"hi"}],"tools":[` + tool + `]}`)))
	check(codexBody([]byte(`{"model":"gpt-6.1","instructions":"Call preview_demo exactly once.","input":[{"type":"message","role":"user","content":"hi"},{"type":"additional_tools","tools":[` + tool + `]}]}`)))
}

// codexFunctionTool finds the function tool named name in a Responses
// request, at the top or in the input's dynamic tools, or nil.
func codexFunctionTool(m map[string]any, name string) map[string]any {
	var find func(ts []any) map[string]any
	find = func(ts []any) map[string]any {
		for _, t := range ts {
			tm, _ := t.(map[string]any)
			switch tm["type"] {
			case "function":
				if n, _ := tm["name"].(string); n == name {
					return tm
				}
			case "namespace":
				nested, _ := tm["tools"].([]any)
				if got := find(nested); got != nil {
					return got
				}
			}
		}
		return nil
	}
	ts, _ := m["tools"].([]any)
	if got := find(ts); got != nil {
		return got
	}
	input, _ := m["input"].([]any)
	for _, raw := range input {
		it, _ := raw.(map[string]any)
		switch it["type"] {
		case "additional_tools", "tool_search_output":
			nested, _ := it["tools"].([]any)
			if got := find(nested); got != nil {
				return got
			}
		}
	}
	return nil
}
