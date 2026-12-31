package gateway

// PLUGIN-SERVED (see AGENTS.md): Grok ("grok") is a retired built-in
// subscription, served by its plugin alone,
// @magpie-community/opencode-grok-auth (provider.BuiltinRetired). Its
// sign-in, models, requests and usage are the plugin's; what is left here
// reads the accounts signed in to the built-in for the move onto the plugin
// (migrate_side.go), installs and finds the Grok CLI the plugin signs in
// with, and shapes the plugin's request bodies (grokBody). A fix belongs in
// the plugin (github.com/magpie-community/plugins, packages/grok), with the
// mover's min raised in internal/provider/migrate_side.go.

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// Codex groups some tools in a namespace (collaboration's spawn_agent,
// codex_app's set_thread_title), which a Grok subscription's backend turns
// a request away over. Its functions go to Grok flat (provider's grokBody,
// collaboration__spawn_agent) as they go to a backend magpie translates
// for, and a call the model makes to one comes back to Codex under its own
// name and namespace (#404).

// namespacedIn is the namespaced functions a Responses request offers or
// has called, by the flat name Grok is given them under, but for those
// named too long to be given back (provider.NameBack).
func namespacedIn(body []byte) map[string]nsTool {
	if !bodyHas(body, `"namespace"`) {
		return nil
	}
	// read in place: json.Unmarshal copied the whole input to keep it as
	// raw, and checked it twice, on every Codex turn to a relay (its
	// collaboration tools are a namespace)
	var q nsAsk
	if decodeJSONView(body, &q) != nil {
		return nil
	}
	var items []nsItem
	decodePart(q.Input, &items, shareRaw)
	named := map[string]nsTool{}
	add := func(space, name string) {
		if space != "" && space != liteNamespace && name != "" && provider.NameBack(space, name) {
			named[flatName(space, name)] = nsTool{Namespace: space, Name: name}
		}
	}
	for _, t := range q.Tools {
		if t.Type != "namespace" {
			continue
		}
		for _, nt := range t.Tools {
			if nt.Type == "function" {
				add(t.Name, nt.Name)
			}
		}
	}
	for _, it := range items {
		add(it.Namespace, it.Name)
	}
	if len(named) == 0 {
		return nil
	}
	return named
}

// nsAsk is what namespacedIn reads of a request.
type nsAsk struct {
	Tools []rTool         `json:"tools"`
	Input json.RawMessage `json:"input"` // a list, or the text alone
}

// nsItem is what namespacedIn reads of an input item.
type nsItem struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

// nsTidy gives, in a relayed Responses reply, the model's calls to a
// namespaced function their name and namespace back. A stream's lines pass
// as they came unless one carries such a call; a reply that isn't one is
// held whole and gone through at the end.
type nsTidy struct {
	named map[string]nsTool
	// back maps a declared tool's name a ChatGPT account was given in its
	// place to the agent's own (codexRenamedIn)
	back map[string]string
	sse  bool
	buf  []byte
	// open is a stream's custom calls, including function calls made custom
	// (callTo), by output index, with what of the input their deltas or
	// arguments have given (customStream)
	open map[string]*customStream
	// held is an event: line naming a call's arguments, held for the data
	// line after it, which may say another type
	held []byte
	// heldAs is the type the data line after held was given, if another
	heldAs string
	// hold is a custom input delta that may be a mixed stream's wrapper
	// prefix. lines fills its raw event and makes it pending.
	hold *customPending
	// pending is those events in stream order, each with the later events
	// before the next one. A call's next delta says whether its prefix was
	// wrapper or input; only a settled run from the first can be released.
	pending []*customPending
	ready   []byte
	places  *relayPlaces
}

// customPending is an upstream custom input delta of exactly `{"`. That
// prefix can be either native free-form input or the start of the
// {"input": …} wrapper when the following deltas arrive as function
// arguments. The event is held until the call's next delta distinguishes
// them, so neither stream loses or gains input.
type customPending struct {
	key     string
	ev      map[string]any
	line    []byte // its event: line
	data    []byte // its original data: line
	after   []byte // later events, held to keep their sequence
	out     []byte // the settled prefix event
	settled bool
}

func (t *nsTidy) write(b []byte) []byte {
	t.buf = append(t.buf, b...)
	if !t.sse {
		return nil
	}
	i := lineEnded(t.buf, len(b))
	if i < 0 {
		return nil
	}
	out := t.lines(t.buf[:i+1])
	t.buf = append(t.buf[:0], t.buf[i+1:]...)
	return out
}

func (t *nsTidy) flush() []byte {
	b := t.buf
	t.buf = nil
	if !t.sse {
		if out, ok := t.restore(b); ok {
			return out
		}
		return b
	}
	out := t.lines(b)
	for _, p := range t.pending {
		if p.settled {
			out = append(out, p.out...)
		} else {
			// No following delta resolved the prefix: it was input, not a
			// reason to drop or rewrite a native custom call.
			out = append(out, p.line...)
			out = append(out, p.data...)
		}
		out = append(out, p.after...)
	}
	t.pending = nil
	return append(out, t.release()...)
}

// release is the held event: line, named for the type its data line was
// given if another, and leaves nothing held.
func (t *nsTidy) release() []byte {
	h, as := t.held, t.heldAs
	t.held, t.heldAs = nil, ""
	if h == nil || as == "" {
		return h
	}
	return []byte("event: " + as + string(h[len(bytes.TrimRight(h, "\r\n")):]))
}

func (t *nsTidy) lines(b []byte) []byte {
	if !t.carries(b) {
		return append([]byte(nil), b...)
	}
	var out []byte
	emit := func(line []byte) {
		if n := len(t.pending); n > 0 {
			t.pending[n-1].after = append(t.pending[n-1].after, line...)
			return
		}
		out = append(out, line...)
	}
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i+1], b[i+1:]
		} else {
			b = nil
		}
		body := bytes.TrimRight(line, "\r\n")
		if name, ok := bytes.CutPrefix(body, []byte("event:")); ok && t.open != nil &&
			(bodyHas(name, "function_call_arguments") || bodyHas(name, "custom_tool_call_input.delta")) {
			emit(t.release())
			t.held = append([]byte(nil), line...)
			continue
		}
		data, ok := bytes.CutPrefix(body, []byte("data:"))
		if !ok || !t.carries(data) {
			emit(t.release())
			emit(line)
			continue
		}
		t.heldAs = ""
		nb, ok := t.restore(data)
		if t.hold != nil {
			p := t.hold
			t.hold = nil
			p.line = append([]byte(nil), t.held...)
			p.data = append([]byte(nil), line...)
			// ready precedes every pending event still held, including this
			// new one; the classifying event itself stays behind them.
			out = append(out, t.ready...)
			t.ready = nil
			t.pending = append(t.pending, p)
			t.held = nil
			continue
		}
		out = append(out, t.ready...)
		t.ready = nil
		emit(t.release())
		if !ok {
			emit(line)
			continue
		}
		emit(append(append(append([]byte(nil), "data: "...), nb...), line[len(body):]...))
	}
	return out
}

// restore is an event, or a whole reply, with its namespaced calls named
// as Codex knows them, and whether there was one.
func (t *nsTidy) restore(data []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var ev map[string]any
	if dec.Decode(&ev) != nil || ev == nil {
		return nil, false
	}
	changed := false
	typ, _ := ev["type"].(string)
	if len(t.pending) > 0 {
		key := openKey(ev, nil, "item_id")
		if typ == "response.output_item.added" || typ == "response.output_item.done" {
			it, _ := ev["item"].(map[string]any)
			key = openKey(ev, it, "id")
		}
		for _, p := range t.pending {
			if p.settled || key != p.key {
				continue
			}
			switch typ {
			case "response.function_call_arguments.delta", "response.function_call_arguments.done":
				t.resolvePending(p, true)
			case "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done", "response.output_item.added", "response.output_item.done":
				t.resolvePending(p, false)
			}
			break
		}
	}
	if typ == "response.function_call_arguments.delta" || typ == "response.function_call_arguments.done" || typ == "response.custom_tool_call_input.delta" {
		return t.argsEvent(ev, typ)
	}
	it, _ := ev["item"].(map[string]any)
	if t.call(it) {
		changed = true
	}
	if t.sse && typ == "response.output_item.added" && it["type"] == "custom_tool_call" {
		if t.open == nil {
			t.open = map[string]*customStream{}
		}
		t.open[openKey(ev, it, "id")] = &customStream{}
		t.places.saw(len(t.open))
	}
	if typ == "response.output_item.done" && t.open != nil {
		it, _ := ev["item"].(map[string]any)
		delete(t.open, openKey(ev, it, "id"))
	}
	res, _ := ev["response"].(map[string]any)
	if res == nil && ev["object"] == "response" {
		res = ev
	}
	if res != nil {
		out, _ := res["output"].([]any)
		for _, it := range out {
			if im, _ := it.(map[string]any); t.call(im) {
				changed = true
			}
		}
	}
	if !changed {
		return nil, false
	}
	nb, err := marshalPlain(ev)
	if err != nil {
		return nil, false
	}
	return nb, true
}

// resolvePending releases an ambiguous custom prefix unchanged for a
// native custom stream, or feeds it to the argument reader when the next
// delta is a function's. The prefix stays one event with its original
// identity and sequence number in either case; its delta is empty in the
// mixed case because those bytes are wrapper syntax, not custom input.
func (t *nsTidy) resolvePending(p *customPending, mixed bool) {
	p.settled = true
	c := t.open[p.key]
	if mixed && c != nil {
		c.mixed = true
		p.ev["delta"] = c.feed(`{"`)
		if nb, err := marshalPlain(p.ev); err == nil {
			p.out = append(p.out, p.line...)
			p.out = append(p.out, "data: "...)
			p.out = append(p.out, nb...)
			body := bytes.TrimRight(p.data, "\r\n")
			p.out = append(p.out, p.data[len(body):]...)
		}
	}
	if p.out == nil {
		if c != nil {
			c.native = true
		}
		p.out = append(p.out, p.line...)
		p.out = append(p.out, p.data...)
	}
	for len(t.pending) > 0 && t.pending[0].settled {
		p := t.pending[0]
		t.ready = append(t.ready, p.out...)
		t.ready = append(t.ready, p.after...)
		t.pending[0] = nil
		t.pending = t.pending[1:]
	}
	if len(t.pending) == 0 {
		t.pending = nil
	}
}

// argsEvent is a custom call's input delta, or a function call's arguments
// event for a call made custom, as the custom tool's input event: a piece
// of the arguments as the piece of input it gives, the whole as the input.
// A native custom call's free-form deltas pass through. Only its first
// delta of exactly `{"` waits for the next delta to rule out the mixed
// argument wrapper reported in #11901.
func (t *nsTidy) argsEvent(ev map[string]any, typ string) ([]byte, bool) {
	key := openKey(ev, nil, "item_id")
	c := t.open[key]
	if c == nil || c.native {
		return nil, false
	}
	d, _ := ev["delta"].(string)
	switch typ {
	case "response.custom_tool_call_input.delta":
		if !c.mixed {
			if d != `{"` {
				c.native = true
				return nil, false
			}
			t.hold = &customPending{key: key, ev: ev}
			return nil, false
		}
		ev["delta"] = c.feed(d)
	case "response.function_call_arguments.delta":
		c.mixed = true
		typ, ev["delta"] = "response.custom_tool_call_input.delta", c.feed(d)
	default:
		c.mixed = true
		a, _ := ev["arguments"].(string)
		delete(ev, "arguments")
		typ, ev["input"] = "response.custom_tool_call_input.done", customInput(a)
	}
	ev["type"] = typ
	nb, err := marshalPlain(ev)
	if err != nil {
		return nil, false
	}
	t.heldAs = typ
	return nb, true
}

// openKey is the key open has a stream's call under: its output index,
// else its id (it[id], or ev[id] when it is nil).
func openKey(ev, it map[string]any, id string) string {
	if n, ok := ev["output_index"].(json.Number); ok {
		return "#" + n.String()
	}
	src := ev
	if it != nil {
		src = it
	}
	s, _ := src[id].(string)
	return s
}

// carries reports whether b may hold a call restore names again: a
// function or custom call, or the input or arguments of an open custom call.
func (t *nsTidy) carries(b []byte) bool {
	return bodyHas(b, `"function_call"`) || bodyHas(b, `"custom_tool_call"`) ||
		t.open != nil && (bodyHas(b, "function_call_arguments") || bodyHas(b, "custom_tool_call_input")) ||
		t.held != nil || len(t.pending) > 0
}

// call names a function_call to a namespaced function by its name and
// namespace, or a call to a tool renamed for a ChatGPT account by the
// agent's name, and reports whether it was one. A call whose namespace
// the upstream said itself (a vendor asked as Codex sends it, #3183)
// needs no naming, only the word which of its arguments are sealed
// (sealedArgs): Codex reads a namespaced call without the list as sealed,
// and the plain-text task would reach its subagent as ciphertext.
func (t *nsTidy) call(it map[string]any) bool {
	if it == nil || it["type"] != "function_call" && it["type"] != "custom_tool_call" {
		return false
	}
	name, _ := it["name"].(string)
	if ns, _ := it["namespace"].(string); ns != "" {
		for _, q := range t.named {
			if q.Namespace == ns && q.Name == name {
				if _, ok := it["encrypted_function_args"]; !ok {
					args, _ := it["arguments"].(string)
					if sealed, ok := sealedArgs(args); ok {
						it["encrypted_function_args"] = sealed
						return true
					}
				}
				break
			}
		}
		return false
	}
	if n, ok := t.back[name]; ok {
		it["name"] = n
		return true
	}
	if it["type"] != "function_call" {
		return false
	}
	if _, ok := t.named[name]; !ok {
		return false
	}
	callTo(it, name, t.named)
	return true
}

// sealedArgs is the encrypted_function_args a relayed call's arguments
// say: the names of those the ChatGPT backend sealed (a "gAAAAA…" token,
// nativeSealedAgentPayload), [] when none is. A relay of that backend
// (CPA, Sub2API) seals spawn_agent's, send_message's and followup_task's
// message as the backend does, but leaves the list out; given [] Codex
// handed the token to the other agent as plain text, and a subagent's
// task, or its result to its lead, arrived as ciphertext neither could
// read (brethhbbm on X, oevery and WilliamK7 on #3183). Given the names,
// Codex delivers it sealed, which the relay opens again. ok is false when
// the arguments say nothing yet (a stream's output_item.added, before
// they come) or aren't a JSON object: the call goes on as it came.
func sealedArgs(args string) ([]any, bool) {
	var a map[string]any
	if strings.TrimSpace(args) == "" || json.Unmarshal([]byte(args), &a) != nil || a == nil {
		return nil, false
	}
	sealed := []any{}
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if v, _ := a[k].(string); nativeSealedAgentPayload.MatchString(v) {
			sealed = append(sealed, k)
		}
	}
	return sealed, true
}

// sealsItsOwn says p is OpenAI's own Responses API (openai.com, Azure) or a
// ChatGPT account: it answers a namespaced call's seal itself, and its
// replies go back as they came, never given the empty
// encrypted_function_args a relay's are (#3183).
func sealsItsOwn(p provider.Provider) bool {
	return accountAgent(p) == "codex" || strings.HasSuffix(p.VendorHost(), "openai.com") || p.IsAzure()
}
