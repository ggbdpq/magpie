package codexcat

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/proc"
)

// The installed Codex CLI can be newer than both sources a local catalog's
// lookup reads: the account's cache (this Codex's own list, whatever it
// last listed) and magpie's bundled copy (rust-v0.172.0). Its bundled
// catalog then has the exact text of a model both miss (#11127: 0.179.0's
// has gpt-6.3-astra), where the entry took its generation's older text.
// The CLI's own text is asked of it offline, only when a local catalog is
// written: the gateway serves a remote client, whose CLI may be another
// version, and asks nothing.

type localPrompt struct {
	Template string `json:"instructions_template"`
}

// readLocalPrompts is the instructions of each GPT model in the bundled
// catalog of the CLI at bin, by slug, word for word: model_messages'
// instructions_template, else the legacy base_instructions, and none for a
// model it doesn't say. A CLI that fails, times out or says something
// unreadable gives none, and the catalog keeps the fallbacks it had.
func readLocalPrompts(bin string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, err := proc.ProbeContext(ctx, bin, "debug", "models", "--bundled").Output()
	if err != nil {
		return nil
	}
	var list struct {
		Models []struct {
			Slug     string      `json:"slug"`
			Base     string      `json:"base_instructions"`
			Messages localPrompt `json:"model_messages"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	out := make(map[string]string)
	for _, m := range list.Models {
		if !strings.HasPrefix(m.Slug, "gpt-") {
			continue
		}
		text := cmp.Or(strings.TrimSpace(m.Messages.Template), strings.TrimSpace(m.Base))
		if text != "" {
			out[m.Slug] = text
		}
	}
	return out
}

// The CLI under a name can be another program than it was (an npm update):
// the answer is kept per executable, and asked again when the file at bin
// is another file, or has another size or modification time. A probe that
// failed is kept too, so a CLI that was slow to answer once doesn't slow
// every catalog after it: the fallbacks hold until the file changes or
// magpie restarts.
var localCLI = struct {
	sync.Mutex
	bin  string
	info os.FileInfo
	read func() map[string]string
}{}

func localPrompts() map[string]string {
	bin := proc.FindTool("codex")
	if bin == "" {
		return nil
	}
	info, err := os.Stat(bin)
	if err != nil {
		return nil
	}
	localCLI.Lock()
	if localCLI.bin != bin || localCLI.info == nil || !os.SameFile(localCLI.info, info) ||
		localCLI.info.Size() != info.Size() || !localCLI.info.ModTime().Equal(info.ModTime()) {
		localCLI.bin, localCLI.info = bin, info
		localCLI.read = sync.OnceValue(func() map[string]string { return readLocalPrompts(bin) })
	}
	read := localCLI.read
	localCLI.Unlock()
	return read()
}

// localSlug is the slug of the model of m the CLI's catalog would name:
// ownSlug of its id, and of a routing group's every member's id, which
// must be at least one and all the same — the group's name says nothing
// about the model it routes, and one that may hand a turn to models of
// different slugs has none (#10198). "" when it names none.
func localSlug(m catalog.Model) string {
	if strings.HasPrefix(m.ID, "group/") {
		if len(m.Members) == 0 {
			return ""
		}
		slug := ownSlug(m.Members[0])
		for _, id := range m.Members[1:] {
			if ownSlug(id) != slug {
				return ""
			}
		}
		return slug
	}
	return ownSlug(m.ID)
}

// exactSource reports whether officialIn takes the id's instructions from
// an exact source — an entry of the account's cache, or the bundled copy —
// matched as Codex matches a slug (longestPrefix), rather than from a
// fallback: what such a source said, the CLI's matching text doesn't
// replace. officialIn goes on to the bundled copy only when an entry it
// matched said nothing, so an entry with no text is no exact source.
func exactSource(own map[string]map[string]any, id string) bool {
	slug := strings.ToLower(id[strings.LastIndex(id, "/")+1:])
	if s := longestPrefix(slug, maps.Keys(own)); s != "" {
		e := own[s]
		msgs, _ := e["model_messages"].(map[string]any)
		text, _ := e["base_instructions"].(string)
		if text == "" {
			text, _ = msgs["instructions_template"].(string)
		}
		if text != "" {
			return true
		}
	}
	return longestPrefix(slug, maps.Keys(bundled())) != ""
}

// exactMember is whether any model an entry's instructions stand for — the
// model itself, or a routing group's members — has an exact source: a
// group takes its members' instructions only when they all resolve the
// same, so any member with one decides.
func exactMember(own map[string]map[string]any, m catalog.Model) bool {
	if strings.HasPrefix(m.ID, "group/") {
		for _, id := range m.Members {
			if exactSource(own, id) {
				return true
			}
		}
		return false
	}
	return exactSource(own, m.ID)
}

// alignLocalPrompts gives the entries of a local catalog, as entriesAt
// built them (still matching their model), the installed CLI's exact text
// for their model where the entry took a fallback's: the account's cache
// and the bundled copy first, then the generation's older text. An entry
// of the account's or a vendor's own (a map, not magpie's model) keeps the
// instructions that source sent; one whose model the CLI's catalog misses
// keeps its fallback. The CLI's text goes in base_instructions alone, as
// the bundled copy's does: the catalog may be written for a Codex whose
// shape of model_messages the CLI's isn't (another home, another
// computer).
func alignLocalPrompts(ms []catalog.Model, entries []any) {
	var prompts map[string]string
	var own map[string]map[string]any
	asked := false
	for i, m := range ms {
		slug := localSlug(m)
		if !strings.HasPrefix(slug, "gpt-") {
			continue
		}
		if !asked {
			asked = true
			prompts = localPrompts()
			if len(prompts) == 0 {
				return
			}
			own = CacheEntries()
		}
		e, ok := entries[i].(*model)
		if !ok || exactMember(own, m) {
			continue
		}
		if text := prompts[slug]; text != "" {
			e.Instructions = text
			e.Messages = nil
		}
	}
}
