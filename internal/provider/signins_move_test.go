package provider

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
)

func TestMoveSignInsTakesTheRotatingOnes(t *testing.T) {
	signIn(t)
	declaresRotating(t)
	writePluginAuth(t, map[string]any{
		"minimax-code": map[string]any{"type": "oauth", "access": "m", "refresh": "r1", "expires": 3000, "accountId": "k@x.com"},
		"kiro":         map[string]any{"type": "oauth", "access": "k", "refresh": "r", "expires": 3000, "accountId": "k2@x.com"},
	})
	before, _ := os.ReadFile(plugin.AuthPath())
	s, err := CollectSignIns()
	if err != nil {
		t.Fatal(err)
	}
	mv, err := MoveSignIns(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Moved["minimax-code"]; !ok || len(s.Moved) != 1 {
		t.Fatalf("moved %v", s.Moved)
	}
	if len(s.Stay) != 0 {
		t.Fatalf("a moved sign-in is named as left here: %v", s.Stay)
	}
	if _, ok := s.Plugins["minimax-code"]; ok {
		t.Fatal("a moved sign-in is carried as a copy too")
	}
	if _, ok := s.Plugins["kiro"]; !ok {
		t.Fatal("a plain sign-in stopped being carried")
	}
	// the file wasn't written: nothing here changes
	if names, err := mv.Done(false); err != nil || len(names) != 0 {
		t.Fatalf("Done(false) = %v, %v", names, err)
	}
	if after, _ := os.ReadFile(plugin.AuthPath()); string(after) != string(before) {
		t.Fatalf("plugin-auth.json changed by a move not written:\n%s\n%s", before, after)
	}
}

// A sign-in renewed on the importing computer after the file was made is
// newer than the file's, and stays.
func TestRestoreMovedKeepsOneRenewedHere(t *testing.T) {
	signIn(t)
	declaresRotating(t)
	here := map[string]any{"type": "oauth", "access": "m3", "refresh": "r3", "expires": 9000, "accountId": "k@x.com"}
	writePluginAuth(t, map[string]any{"minimax-code": here})
	s := &SignIns{Moved: map[string]json.RawMessage{
		"minimax-code":   json.RawMessage(`{"type":"oauth","access":"m2","refresh":"r2","expires":5000,"accountId":"k@x.com"}`),
		"minimax-code#b": json.RawMessage(`{"type":"oauth","access":"mb","refresh":"rb","expires":5000,"accountId":"b@x.com"}`),
	}}
	r, err := RestoreSignIns(s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Added != 1 || r.Kept != 1 {
		t.Fatalf("restore: %+v", r)
	}
	m, _ := plugin.AuthEntries()
	var got map[string]any
	json.Unmarshal(m["minimax-code"], &got)
	if got["refresh"] != "r3" {
		t.Fatalf("the sign-in renewed here was written over: %s", m["minimax-code"])
	}
	if _, ok := m["minimax-code#b"]; !ok {
		t.Fatalf("the moved sign-in wasn't put in: %v", m)
	}
}

// An export that moves the rotating sign-ins leaves a manual API key be:
// it rides the carried sign-ins (#7624), and the computer that made the
// file keeps it.
func TestMoveSignInsLeavesARotatingProvidersAPIKeyBe(t *testing.T) {
	signIn(t)
	workbuddyRotating(t)
	writePluginAuth(t, map[string]any{
		"workbuddy":    workbuddyAPIKey(),
		"workbuddy-ai": map[string]any{"type": "oauth", "access": "w", "refresh": "r2", "expires": 3000, "accountId": "k3@x.com"},
	})
	s, err := CollectSignIns()
	if err != nil {
		t.Fatal(err)
	}
	mv, err := MoveSignIns(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Moved["workbuddy-ai"]; !ok || len(s.Moved) != 1 {
		t.Fatalf("moved %v, want workbuddy-ai alone", s.Moved)
	}
	if _, ok := s.Plugins["workbuddy"]; !ok {
		t.Fatal("a manual API key stopped being carried (#7624)")
	}
	if len(s.Stay) != 0 {
		t.Fatalf("a moved sign-in is named as left here: %v", s.Stay)
	}
	// written: the OAuth sign-in is let go here, the manual API key stays
	if names, err := mv.Done(true); err != nil || len(names) != 1 || names[0] != "workbuddy-ai" {
		t.Fatalf("Done(true) = %v, %v", names, err)
	}
	m, err := plugin.AuthEntries()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m["workbuddy"]; !ok {
		t.Fatal("the manual API key was taken off the computer that made the file (#7624)")
	}
	if _, ok := m["workbuddy-ai"]; ok {
		t.Fatal("the moved OAuth sign-in wasn't let go here")
	}
}

// A parked set is for the sign-ins a copy can't carry; a manual API key
// rides the carried sign-ins (#7624), so it isn't parked and a take can't
// take it off the computer that keeps the set.
func TestParkableLeavesARotatingProvidersAPIKeyBe(t *testing.T) {
	signIn(t)
	workbuddyRotating(t)
	writePluginAuth(t, map[string]any{
		"workbuddy":    workbuddyAPIKey(),
		"workbuddy-ai": map[string]any{"type": "oauth", "access": "w", "refresh": "r2", "expires": 3000, "accountId": "k3@x.com"},
	})
	got, err := Parkable(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["workbuddy-ai"]; !ok {
		t.Fatal("a rotating sign-in stopped being parked")
	}
	if _, ok := got["workbuddy"]; ok {
		t.Fatal("a manual API key is parked: it is carried as any sign-in (#7624)")
	}
}
