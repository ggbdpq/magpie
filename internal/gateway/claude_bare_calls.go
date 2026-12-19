package gateway

import "strings"

// A reply called a tool of the caller's by its bare name: the model knows
// the tool from the caller's system prompt or the conversation's history,
// which name its past calls by the caller's names, and wrote tool_use with
// that name instead of the run's mcp__tools__<name>. Claude Code's
// built-ins are off (--tools ""), so a bare name is no tool it has, and it
// answered "No such tool available: <name>" / "<name> is disabled for this
// session", which the model took for a fact and gave up on tools the
// client has (#10713).

// bareCalls holds back a reply's words from its first bare call of a tool
// the caller declared, so the client isn't told its tools are gone while
// the run is being told how to make the calls. Held words are left out
// when the reply went on to call the tools as its run has them, and go to
// the client as written when it was told already, or has no stdin to be
// told with.
type bareCalls struct {
	seen     bool            // a bare call of a declared tool was made
	held     strings.Builder // the reply's words since, held back
	names    []string        // the declared tools bare-called, once each
	recorded map[string]bool
}

// record takes a bare call of the declared tool name.
func (c *bareCalls) record(name string) {
	if c.recorded[name] {
		return
	}
	if c.recorded == nil {
		c.recorded = map[string]bool{}
	}
	c.recorded[name] = true
	c.names = append(c.names, name)
	c.seen = true
}

// push takes the reply's next words, held from the first bare call on.
func (c *bareCalls) push(s string) {
	if c.seen {
		c.held.WriteString(s)
	}
}

// end is what was held at the reply's end, and whether a bare call was
// made.
func (c *bareCalls) end() (string, bool) {
	return c.held.String(), c.seen
}

// bareCallsAsk is what a run whose reply called a caller's tool by its bare
// name is told, once, so it makes the calls as its run has them: the run's
// Claude Code answered the bare name itself, and the model took that for a
// fact and gave up.
func bareCallsAsk(names []string) string {
	var b strings.Builder
	b.WriteString("Your last message called ")
	for i, n := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(n)
	}
	if len(names) == 1 {
		b.WriteString(" by its bare name, and no tool ran: a bare name is no tool this session has. ")
	} else {
		b.WriteString(" by their bare names, and no tool ran: a bare name is no tool this session has. ")
	}
	b.WriteString("This session has ")
	for i, n := range names {
		if i > 0 {
			if i+1 == len(names) {
				b.WriteString(" and ")
			} else {
				b.WriteString(", ")
			}
		}
		b.WriteString(n + " as " + bridgeName(n))
	}
	b.WriteString(". Make the calls now.")
	return b.String()
}
