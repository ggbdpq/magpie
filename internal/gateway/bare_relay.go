package gateway

import "bytes"

// A relayed stream hands the client what the upstream wrote, byte for
// byte. An upstream of its own that writes a content frame with an
// event: line and no data: line at all — a relay's Messages endpoint
// flushing a trailing block's start/delta/stop frames bare (#10018) —
// hands the client frames no reader takes: the SSE spec dispatches
// nothing for an event with no data, magpie's own reader drops it
// (readSSE), and Claude Code's strict parser ends the turn on it, "The
// response stream was malformed", canceling a reply it had most of.
// bareTidy drops those events where every relayed byte passes, so what
// magpie hands out carries a data: line on every content frame it
// names. A bare event that names no content frame goes as it came: a
// bare event: error is relayed byte for byte (TestNativeStreamFailureAccounting), the one bare
// frame a reader still acts on. A content frame is held only until it
// says what it is — its data: line releases what was held at once — so
// no frame with anything in it is held past its line, and a stream cut
// inside one loses only the event: lines, which say nothing.
type bareTidy struct {
	held []byte // the content frame's event: lines, no data: yet
}

// bareContent is whether a line names a content frame — a
// content_block_ frame, which exists only to carry a block's content —
// whose bare form no reader takes. Any other bare event (an error, a
// keepalive) goes as it came.
func bareContent(line []byte) bool {
	name := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("event:")))
	return bytes.HasPrefix(name, []byte("content_block"))
}

// lines is whole lines of the stream, as write gives them. A data: line
// releases the content frame's event: lines held before it; a blank line
// ends a held frame bare, and it is dropped; every other line goes as it
// came.
func (t *bareTidy) lines(b []byte) []byte {
	var out []byte
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i+1], b[i+1:]
		} else {
			b = nil
		}
		body := bytes.TrimRight(line, "\r\n")
		switch {
		case bytes.HasPrefix(body, []byte("data:")):
			out = append(out, t.held...)
			t.held = t.held[:0]
			out = append(out, line...)
		case bareContent(body):
			t.held = append(t.held, line...)
		case len(body) == 0:
			if len(t.held) > 0 {
				// a content frame with an event: line and no data: line
				// at all: nothing reads it, and a strict client ends the
				// turn on it
				t.held = t.held[:0]
				continue
			}
			out = append(out, line...)
		default:
			if len(t.held) > 0 {
				t.held = append(t.held, line...)
				continue
			}
			out = append(out, line...)
		}
	}
	return out
}

// flush is what the reply ended inside: a content frame still held goes
// as it came, as a stream the upstream itself ended short does (unheld).
func (t *bareTidy) flush() []byte {
	b := t.held
	t.held = nil
	return b
}
