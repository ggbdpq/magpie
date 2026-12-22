package davsync

import (
	"context"
	"strings"
	"testing"
	"time"
)

// GitHub drops an upload still in flight after about a minute and answers
// 401 Bad credentials to the body it dropped (issue 11025): on an uplink
// slower than a 16 MiB part per minute, every part of a backup fails, and
// the error read as a dead token, sending users to regenerate one that
// works. A 401 a long upload earned is checked against the token itself:
// the cheap repository read still working names the uplink, not the token,
// and a token GitHub refuses keeps the token error.
func TestGitHubDroppedUpload(t *testing.T) {
	// The fixture's uploads answer after uploadDelay, far under GitHub's
	// minute; the checked threshold is injected to match, so the test
	// sleeps milliseconds, not a minute.
	old := githubSlowWrite
	githubSlowWrite = 10 * time.Millisecond
	t.Cleanup(func() { githubSlowWrite = old })

	ctx := context.Background()

	t.Run("a part dropped after a long upload", func(t *testing.T) {
		f := newGithubFixture(t)
		f.uploadDrop, f.uploadDelay = 401, 50*time.Millisecond
		g, err := newGitHub(githubConfig())
		if err != nil {
			t.Fatal(err)
		}
		_, err = g.put(ctx, filled(githubPart+1, 3), "")
		if err == nil {
			t.Fatal("the upload should fail")
		}
		if !strings.Contains(err.Error(), "dropped the upload") || !strings.Contains(err.Error(), "slow") {
			t.Fatalf("a 401 from a long upload should name the slow uplink, not the token: %v", err)
		}
		if strings.Contains(err.Error(), "expired or been revoked") {
			t.Fatalf("the token works, so the error must not send the user to replace it: %v", err)
		}
	})

	t.Run("a first write dropped after a long upload", func(t *testing.T) {
		f := newGithubFixture(t)
		f.empty = true
		f.uploadDrop, f.uploadDelay = 401, 50*time.Millisecond
		g, err := newGitHub(githubConfig())
		if err != nil {
			t.Fatal(err)
		}
		_, err = g.put(ctx, filled(4096, 4), "")
		if err == nil {
			t.Fatal("the upload should fail")
		}
		if !strings.Contains(err.Error(), "dropped the upload") || !strings.Contains(err.Error(), "slow") {
			t.Fatalf("a 401 from a long first write should name the slow uplink, not the token: %v", err)
		}
		if strings.Contains(err.Error(), "expired or been revoked") {
			t.Fatalf("the token works, so the error must not send the user to replace it: %v", err)
		}
	})

	t.Run("a token revoked while the part uploads keeps the token error", func(t *testing.T) {
		f := newGithubFixture(t)
		f.uploadDrop, f.uploadDelay = 401, 50*time.Millisecond
		f.repoRefuse, f.repoRefuseAfter = 401, 1
		g, err := newGitHub(githubConfig())
		if err != nil {
			t.Fatal(err)
		}
		_, err = g.put(ctx, filled(githubPart+1, 5), "")
		if err == nil {
			t.Fatal("the upload should fail")
		}
		if !strings.Contains(err.Error(), "expired or been revoked") {
			t.Fatalf("a token GitHub refuses must keep the token error: %v", err)
		}
		if strings.Contains(err.Error(), "dropped the upload") {
			t.Fatalf("a refused token must not read as a dropped upload: %v", err)
		}
	})

	t.Run("a fast refusal keeps the token error", func(t *testing.T) {
		// A 401 a fast write earned is the token's, whatever the token
		// itself answers: the threshold here dwarfs any roundtrip.
		githubSlowWrite = time.Hour
		f := newGithubFixture(t)
		f.uploadDrop = 401
		g, err := newGitHub(githubConfig())
		if err != nil {
			t.Fatal(err)
		}
		_, err = g.put(ctx, filled(4096, 6), "")
		if err == nil {
			t.Fatal("the upload should fail")
		}
		if !strings.Contains(err.Error(), "expired or been revoked") {
			t.Fatalf("a 401 a fast write earned is the token's: %v", err)
		}
		if strings.Contains(err.Error(), "dropped the upload") {
			t.Fatalf("a fast refusal must not read as a dropped upload: %v", err)
		}
	})
}
