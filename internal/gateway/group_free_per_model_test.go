package gateway

import (
	"net/http"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #9827 (novcky): a group mixing a free and a paid model of one account or
// key told both rows the same thing: the preview's free word was kept per
// rest, so the last member of the account won and the other's row said the
// opposite of what its vendor's list says (provider.FreeModel). Each row
// is of a model, so each keeps its own word whatever the order.
func TestGroupPreviewKeepsFreeWordPerModel(t *testing.T) {
	fresh(t)
	if err := provider.Save(provider.Provider{
		ID: "mixed", Name: "Mixed", Key: "diagnosis-key",
		Chat:   "http://127.0.0.1:9/v1",
		Models: []string{"hy4-flash-free", "hy4-flash-paid"},
	}); err != nil {
		t.Fatal(err)
	}
	liveModels(t, "mixed", `{"models":[
		{"id":"hy4-flash-free","free":true},
		{"id":"hy4-flash-paid"}
	]}`)
	p, err := provider.Find("mixed")
	if err != nil {
		t.Fatal(err)
	}
	if !p.FreeModel("hy4-flash-free") || p.FreeModel("hy4-flash-paid") {
		t.Fatal("provider must distinguish the free and paid models")
	}
	for _, routing := range []string{provider.FreeFirst, provider.FreeExpiring, provider.FreeCheapest} {
		for _, reverse := range []bool{false, true} {
			members := []string{"mixed/hy4-flash-free", "mixed/hy4-flash-paid"}
			if reverse {
				slices.Reverse(members)
			}
			got := PlanGroup(provider.Group{ID: "diagnosis", Members: members, Routing: routing})
			if len(got.Rows) != 2 || len(got.Out) != 0 {
				t.Fatalf("unexpected preview: %+v", got)
			}
			for _, row := range got.Rows {
				want := row.Model == "hy4-flash-free"
				if row.Free != want {
					t.Errorf("routing=%s reverse=%v model=%s preview.free=%v want=%v",
						routing, reverse, row.Model, row.Free, want)
				}
			}
		}
	}
}

// The same word, told of an account's two models as the routing trace
// says them (weighed): one account, two models, one free.
func TestAccountTraceKeepsFreeWordPerModel(t *testing.T) {
	fresh(t)
	liveModels(t, "acct", `{"models":[
		{"id":"m-free","free":true},
		{"id":"m-paid"}
	]}`)
	p := provider.Provider{ID: "acct", Name: "Acct", Account: &provider.Account{Agent: "plugin:acct", User: "me@x.com"}}
	if !p.FreeModel("m-free") || p.FreeModel("m-paid") {
		t.Fatal("provider must distinguish the free and paid models")
	}
	cs := []candidate{{p: p, model: "m-free", rest: p.ID}, {p: p, model: "m-paid", rest: p.ID}}
	g := provider.Provider{ID: provider.GroupPrefix + "trace", Routing: provider.FreeFirst}
	for _, reverse := range []bool{false, true} {
		order := slices.Clone(cs)
		if reverse {
			slices.Reverse(order)
		}
		got, wg := weigh(g, order, "", provider.Chat)
		if len(got) != 2 {
			t.Fatalf("unexpected candidates: %+v", got)
		}
		for _, c := range got {
			w := weighed(c, p, wg, false, provider.Chat)
			want := c.model == "m-free"
			if w.Free != want {
				t.Errorf("reverse=%v model=%s trace.free=%v want=%v", reverse, c.model, w.Free, want)
			}
		}
	}
}

// The same word on a real request: the group's mixed members posted to the
// gateway as it is, the trace's rows saying each model its own word
// whatever order the members are listed in.
func TestGatewayForwardSaysFreePerModel(t *testing.T) {
	fresh(t)
	vendor := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"ok","choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	})
	serveOn(t, "mixedv", "sk-mixed", []string{"hy4-flash-free", "hy4-flash-paid"}, vendor)
	liveModels(t, "mixedv", `{"models":[
		{"id":"hy4-flash-free","free":true},
		{"id":"hy4-flash-paid"}
	]}`)
	for _, members := range [][]string{
		{"mixedv/hy4-flash-free", "mixedv/hy4-flash-paid"},
		{"mixedv/hy4-flash-paid", "mixedv/hy4-flash-free"},
	} {
		if err := provider.SaveGroup(provider.Group{
			Name: "mixed", Members: members, Routing: provider.FreeFirst,
		}); err != nil {
			t.Fatal(err)
		}
		s := New()
		code, body := postAs(t, s, "", `{"model":"group/mixed","messages":[{"role":"user","content":"x"}]}`)
		if code != 200 {
			t.Fatalf("code %d: %s", code, body)
		}
		last := s.trace.routes[len(s.trace.routes)-1]
		if len(last.Order) < 2 {
			t.Fatalf("the trace should weigh both members: %+v", last.Order)
		}
		for _, w := range last.Order {
			want := w.Model == "hy4-flash-free"
			if w.Free != want {
				t.Errorf("members %v model=%s trace.free=%v want=%v", members, w.Model, w.Free, want)
			}
		}
	}
}
