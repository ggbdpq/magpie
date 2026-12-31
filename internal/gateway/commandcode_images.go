package gateway

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// Command Code's non-Claude models may take an image conversation on Chat
// Completions while their Messages endpoint rejects it with an unexplained
// 400. Remember that protocol refusal by provider and model for this server's
// run, as the other image capabilities are remembered; a later request with
// no image keeps Messages' native features.
func commandCodeImageVendor(p provider.Provider) bool {
	return p.VendorHost() == commandCodeHost || strings.HasPrefix(p.VendorPreset(), "commandcode")
}

func commandCodeImageModel(p provider.Provider, from provider.Protocol, model string) bool {
	return from == provider.Anthropic && commandCodeImageVendor(p) && !provider.ClaudeModel(model)
}

func commandCodeImageRequest(p provider.Provider, from provider.Protocol, model string, body []byte) bool {
	return commandCodeImageModel(p, from, model) && hasImage(from, body)
}

// commandCodeImageRefused matches only Command Code's unexplained error. A
// code or param gives the 400 a specific cause and leaves it to its existing
// handling; malformed or unreadable JSON is not this refusal.
func commandCodeImageRefused(p provider.Provider, status int, body []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	var out struct {
		Type  string          `json:"type"`
		Code  json.RawMessage `json:"code"`
		Param json.RawMessage `json:"param"`
		Error struct {
			Type    string          `json:"type"`
			Message string          `json:"message"`
			Code    json.RawMessage `json:"code"`
			Param   json.RawMessage `json:"param"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return false
	}
	const message = "The provider rejected this request (type: invalid_request_error)."
	return out.Type == "error" && len(out.Code) == 0 && len(out.Param) == 0 &&
		out.Error.Type == "invalid_request_error" &&
		(out.Error.Message == message || out.Error.Message == p.Name+": "+message) &&
		len(out.Error.Code) == 0 && len(out.Error.Param) == 0
}

func (s *Server) refuseCommandCodeImageMessages(pid, model string) {
	s.commandCodeImageBlind.Store(pid+"/"+model, true)
}

func (s *Server) commandCodeImageMessagesRefused(pid, model string) bool {
	_, ok := s.commandCodeImageBlind.Load(pid + "/" + model)
	return ok
}
