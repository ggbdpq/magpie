package provider

import "testing"

// ModelUnserved's unknown|invalid words read a model named beside them,
// not a request the vendor turned away over its shape: WorkBuddy's 400
// "Invalid request parameters: … rejected by the model provider (model
// provider's code invalid_parameter_value)" put "model provider" and
// "invalid_parameter_value" far apart (#10737), and its "prompt is too
// long" says nothing of a model at all. The near forms "model is
// unknown/invalid" and the refusals every other branch was written for
// (ModelScope, the relay's invalid_model, Anthropic's not-found, Azure's
// deployment, Copilot's endpoint, a relay's "unknown model", a vendor's
// zero-data-retention note) still read as the model's.
func TestModelUnservedInvalidWordsReadTheModel(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		// #10737: a 400 about the request's parameters, not the model
		{"WorkBuddy: Invalid request parameters: the request parameters were rejected by the model provider (model provider's code invalid_parameter_value)", false},
		{"WorkBuddy: prompt is too long: 1707323 tokens > 1048576 maximum", false},
		{"Invalid request parameters: the field size must be smaller than 4096", false},
		// the near forms keep reading as the model's
		{"the model is unknown to this key", true},
		{"The model is invalid for this endpoint", true},
		{"unknown model; see docs for the ids this key serves", true},
		// the refusals the other branches were written for still read
		{`{"error":{"message":"Model id : deepseek-ai/DeepSeek-V4.1-Flash , has no provider supported"}}`, true},
		{`{"error":{"message":"上游不认识这个模型","type":"invalid_request_error","code":"invalid_model","param":null}}`, true},
		{`{"type":"error","error":{"type":"not_found_error","message":"There's an issue with the selected model (claude-mythos-5-2). It may not exist or you may not have access to it. Run --model to pick a different model."}}`, true},
		{"The API deployment for this resource does not exist with model gpt-x", true},
		{`{"error":{"message":"model \"gpt-6-sol\" is not accessible via the /chat/completions endpoint","code":"unsupported_api_for_model"}}`, true},
		{`{"error":{"message":"The model 'gpt-9' does not exist","type":"invalid_request_error","code":"model_not_found"}}`, true},
		{`{"error":{"message":"This model has no zero-data-retention upstream. Remove the x-cmd-zdr header or choose a different model.","type":"invalid_request_error"}}`, true},
	} {
		if got := ModelUnserved.MatchString(tc.body); got != tc.want {
			t.Errorf("ModelUnserved = %v, want %v for %q", got, tc.want, tc.body)
		}
	}
}
