package provider

import (
	"context"
	"slices"
	"testing"
	"time"
)

// roiding (#5325): a provider of the user's own moved to another endpoint
// kept serving the list the old endpoint left under the same id, until a
// scheduled fetch hours later asked the new one — the models it served
// were the old endpoint's alone, and only a delete and an add again had
// them right. A list left by an endpoint the provider no longer asks is
// served by no read, and the schedule asks the new endpoint at once,
// schedule or none, as a list saved by an older reading is (#5339).
func TestAListLeftByAnOldEndpointIsNotServed(t *testing.T) {
	autolistHome(t)
	t.Cleanup(forgetListsTried)
	a := newRelayList(t, "a-1", "a-2")
	if err := Save(Provider{ID: "home", Name: "Home", Chat: a.srv.URL + "/v1", Key: "sk-home"}); err != nil {
		t.Fatal(err)
	}
	refetchRelay(t, "home")
	if got := servedIDs(t, "home"); !slices.Contains(got, "a-1") || !slices.Contains(got, "a-2") {
		t.Fatalf("as fetched from the first endpoint: %v", got)
	}

	// the same provider, moved to another endpoint
	b := newRelayList(t, "b-1")
	if err := Save(Provider{ID: "home", Name: "Home", Chat: b.srv.URL + "/v1", Key: "sk-home"}); err != nil {
		t.Fatal(err)
	}
	if got := servedIDs(t, "home"); slices.Contains(got, "a-1") || slices.Contains(got, "a-2") {
		t.Fatalf("the first endpoint's list still served: %v", got)
	}
	// the schedule asks the new endpoint at once, schedule or none
	asked := b.asked.Load()
	forgetListsTried()
	if got := refreshDueLists(context.Background(), time.Now()); !slices.Equal(got, []string{"home"}) || b.asked.Load() != asked+1 {
		t.Fatalf("not asked after the move: %v (%d times)", got, b.asked.Load()-asked)
	}
	if got := servedIDs(t, "home"); !slices.Equal(got, []string{"b-1"}) {
		t.Fatalf("after the fetch: %v", got)
	}
}
