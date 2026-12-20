package redact

import (
	"strings"
	"testing"
)

// The local model took the ids in Codex's turn metadata for secrets, and
// each went as {{SECRET_…}}: the installation's, the session's, the
// turn's, the window's (#1977, the owner's records). It does the same to a
// request id in a log and a digest named by its algorithm; those are what
// it labelled "secret" when run on these texts. They go as written, in
// client_metadata and anywhere else. A password and a key it finds are
// still masked.
func TestModelSecretIsNoID(t *testing.T) {
	meta := `{"installation_id":"6f1c2a0e-8b7d-4c3a-9e21-5d4b3c2a1f00","session_id":"019a0b1c-2d3e-7f40-8a1b-2c3d4e5f6a7b","agent_name":"/root","turn_id":"019a0b1c-9999-7f40-8a1b-2c3d4e5f6a7b","window_id":"019a0b1c-2d3e-7f40-8a1b-2c3d4e5f6a7b:0","window_number":0,"request_kind":"turn"}`
	f := &fakeModel{values: map[string]string{
		"6f1c2a0e-8b7d-4c3a-9e21-5d4b3c2a1f00":                                    "secret",
		"019a0b1c-2d3e-7f40-8a1b-2c3d4e5f6a7b":                                    "secret",
		"019a0b1c-9999-7f40-8a1b-2c3d4e5f6a7b":                                    "secret",
		"019a0b1c-2d3e-7f40-8a1b-2c3d4e5f6a7b:0":                                  "secret",
		"4f2a9c1e-77b3-4d1a-b2e0-9c8d7e6f5a4b":                                    "secret",
		"sha256 9b74c9897bac770ffc029102a200c5de2b6e0f3c7f1d0f2a7c3b5e1d9f8a7c6b": "secret",
		"/Users/vdxz/.codex/skills/wrangler/SKILL.md":                             "secret",
		"Tr0ub4dor&3xq":                    "secret",
		"9f8e7d6c5b4a39281706f5e4d3c2b1a0": "secret",
	}}
	o := Options{Secrets: true, Personal: true, Model: f.find}

	body := `{"model":"gpt-5.5","client_metadata":{"x-codex-turn-metadata":` + quoteJSON(meta) + `},"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"request id 4f2a9c1e-77b3-4d1a-b2e0-9c8d7e6f5a4b failed; sha256 9b74c9897bac770ffc029102a200c5de2b6e0f3c7f1d0f2a7c3b5e1d9f8a7c6b; - wrangler: Cloudflare Workers CLI (file: /Users/vdxz/.codex/skills/wrangler/SKILL.md). my password is Tr0ub4dor&3xq and the api key is 9f8e7d6c5b4a39281706f5e4d3c2b1a0"}]}]}`
	out, n := MaskJSON([]byte(body), o)
	got := string(out)
	if n != 2 || strings.Contains(got, "Tr0ub4dor&3xq") || strings.Contains(got, "9f8e7d6c5b4a39281706f5e4d3c2b1a0") {
		t.Fatalf("%d masked, want the password and the key: %s", n, got)
	}
	for _, v := range []string{quoteJSON(meta), "request id 4f2a9c1e-77b3-4d1a-b2e0-9c8d7e6f5a4b failed", "sha256 9b74c9897bac", "(file: /Users/vdxz/.codex/skills/wrangler/SKILL.md)"} {
		if !strings.Contains(got, v) {
			t.Errorf("%s went masked: %s", v, got)
		}
	}

	// a word the user masks is kept in client_metadata too: no model reads it
	w := `{"client_metadata":{"x-codex-turn-metadata":"{\"agent_name\":\"/atlas\"}"},"input":"ship atlas"}`
	if out, n := MaskJSON([]byte(w), Options{Words: []string{"atlas"}}); n != 1 || !strings.Contains(string(out), `/atlas`) {
		t.Fatalf("%d masked: %s", n, out)
	}
}

func quoteJSON(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// A delegation key names a model to a provider: custom/ollama-cloud/
// deepseek-v4.1-flash, as PI-Desktop's Task tool takes them (#10847). The
// rules took the id after 密钥 (a Chinese message's word for key) and
// after key for a key, and the local model, asked about one, took it for
// a secret and for a password: the agent passed {{SECRET_…}} on to the Task tool,
// which answered that the model is not available for delegation. An id
// goes as written under a secret's name and in the model's finds, with its
// tag; a key after the same names is masked still, and a password after
// 密码 whatever its shape.
func TestModelIDIsNoKey(t *testing.T) {
	const id, tagged = "custom/ollama-cloud/deepseek-v4.1-flash", "custom/ollama-cloud/deepseek-v4.1-flash:1214"
	for _, s := range []string{
		"密钥" + tagged,
		"密钥：`" + tagged + "`",
		"密钥：custom/codex/gpt-6-luna",
		"密钥为 ollama/qwen3:8b",
		"key：" + id,
		"API Key 是 " + id,
		"key: " + id,
		`{"key": "` + id + `"}`,
		"api_key=openrouter/openai/gpt-4.1",
	} {
		out, n := Mask(s, Options{Secrets: true, Personal: true})
		if n != 0 || out != s {
			t.Errorf("%q went as %q, %d masked; want as written", s, out, n)
		}
	}

	f := &fakeModel{values: map[string]string{id: "secret", "custom/codex/gpt-6-luna": "password"}}
	for _, s := range []string{"用 " + id + " 跑一下", "模型 custom/codex/gpt-6-luna"} {
		out, n := Mask(s, Options{Secrets: true, Personal: true, Model: f.find})
		if n != 0 || out != s {
			t.Errorf("the model's find: %q went as %q, %d masked; want as written", s, out, n)
		}
	}

	for s, want := range map[string]string{
		"密钥sk-abcdefghijklmnopqrstuvwxyz0123456789":   "密钥{{API_KEY_",
		"密钥：ghp_abcdefghijklmnopqrstuvwxyz0123456789": "密钥：{{API_KEY_",
		"password：Tr0ub4dor&3xq":                      "password：{{SECRET_",
		"密钥为12231241":                                 "密钥为{{SECRET_",
		"密钥：Ab3/xYz9kLmnopqr":                         "密钥：{{SECRET_",
		"密码：" + id:                                    "密码：{{PASSWORD_",
	} {
		out, n := Mask(s, Options{Secrets: true, Personal: true})
		if n != 1 || !strings.HasPrefix(out, want) {
			t.Errorf("%q went as %q, %d masked; want %s…", s, out, n, want)
		}
	}
}
