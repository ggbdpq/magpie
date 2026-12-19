package gateway

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// #9826: a strict Chat upstream rejects Gemini's string-valued counts.
// Check the actual request body, including the structured output schema.
func TestGeminiSchemaCounts(t *testing.T) {
	const steps = "tools.0.function.parameters.properties.steps.maxItems"
	f := &fake{t: t, reply: sse(
		`data: {"id":"c1","model":"m1","choices":[{"delta":{"role":"assistant","content":"{}"}}]}`,
		`data: {"id":"c1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)}
	f.refuse = func(body []byte) (int, string) {
		if gjson.GetBytes(body, steps).Type != gjson.Number {
			return 502, `{"error":{"message":"update_steps: maxItems is not an integer"}}`
		}
		return 0, ""
	}
	setup(t, provider.Chat, f)
	const schema = `{"type":"OBJECT","minProperties":"0","maxProperties":"4","properties":{
		"steps":{"type":"ARRAY","minItems":"1","maxItems":"12","items":{"type":"STRING","minLength":"2","maxLength":"60"}},
		"maxItems":{"type":"STRING","enum":["12"],"default":"12"}}}`
	code, body := post(t, "/v1beta/models/fake/m1:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"update"}]}],
		"tools":[{"functionDeclarations":[{"name":"update_steps","parameters":`+schema+`}]}],
		"generationConfig":{"responseMimeType":"application/json","responseSchema":`+schema+`}}`)
	if code != 200 || f.path != "/v1/chat/completions" {
		t.Fatalf("%s steps.maxItems=%s: %d %s", f.path, gjson.GetBytes(f.got, steps).Raw, code, body)
	}
	for _, at := range []string{"tools.0.function.parameters", "response_format.json_schema.schema"} {
		for path, want := range map[string]string{
			"minProperties": "0", "maxProperties": "4",
			"properties.steps.minItems": "1", "properties.steps.maxItems": "12",
			"properties.steps.items.minLength": "2", "properties.steps.items.maxLength": "60",
			"properties.maxItems.type": `"string"`, "properties.maxItems.default": `"12"`, "properties.maxItems.enum.0": `"12"`,
		} {
			if got := gjson.GetBytes(f.got, at+"."+path).Raw; got != want {
				t.Errorf("%s.%s = %s, want %s", at, path, got, want)
			}
		}
	}
}

// A count must fit Gemini's int64 without going through a float. Leave
// invalid constraints alone, and never turn literal data into keywords.
func TestGeminiSchemaCountBounds(t *testing.T) {
	got := jsonSchema([]byte(`{"anyOf":[{"maxItems":"9223372036854775807"},{"maxItems":"9223372036854775808"},{"maxItems":"-1"},{"maxItems":"1.5"},{"maxItems":"bad"},{"maxItems":2},{"maxItems":9007199254740993}],"default":{"maxItems":"12"},"enum":[{"minLength":"9"}],"maximum":"4"}`))
	for path, want := range map[string]string{
		"anyOf.0.maxItems": "9223372036854775807", "anyOf.1.maxItems": `"9223372036854775808"`,
		"anyOf.2.maxItems": `"-1"`, "anyOf.3.maxItems": `"1.5"`, "anyOf.4.maxItems": `"bad"`, "anyOf.5.maxItems": "2", "anyOf.6.maxItems": "9007199254740993",
		"default.maxItems": `"12"`, "enum.0.minLength": `"9"`, "maximum": `"4"`,
	} {
		if v := gjson.GetBytes(got, path).Raw; v != want {
			t.Errorf("%s = %s, want %s", path, v, want)
		}
	}
}
