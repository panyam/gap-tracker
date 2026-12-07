package socialtrackcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/panyam/gap-tracker/internal/socialtrack"
	"github.com/spf13/cobra"
)

// closedReddit answers every feed with the 404 Reddit gives a logged-out
// client, and points the CLI at a fresh tracking root.
func closedReddit(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `<feed xmlns="http://www.w3.org/2005/Atom"><title>Not Found</title></feed>`)
	}))
	t.Cleanup(srv.Close)
	old := socialtrack.RedditBase
	socialtrack.RedditBase = srv.URL
	t.Cleanup(func() { socialtrack.RedditBase = old })

	root := t.TempDir()
	cfg := "reddit:\n  user_agent: test\ntopics:\n  - name: agni\n    subreddits:\n      - name: TestSub\n    keywords: [pull-up]\n"
	if err := os.WriteFile(filepath.Join(root, socialtrack.ConfigFile), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	rootDir = root
	t.Cleanup(func() { rootDir = "" })
}

func run(c *cobra.Command, args ...string) (stdout, stderr string, err error) {
	var out, errb bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&errb)
	c.SetArgs(args)
	err = c.ExecuteContext(context.Background())
	return out.String(), errb.String(), err
}

func TestAddStoresARedditThreadByTitleWhenItsFeedIsClosed(t *testing.T) {
	closedReddit(t)
	url := "https://www.reddit.com/r/TestSub/comments/abc123/pullup_question/"
	if _, stderr, err := run(addCmd(), url, "--title", "Does SDA need a pull-up?"); err != nil {
		t.Fatalf("add failed: %v\n%s", err, stderr)
	}
	out, _, err := run(lsCmd())
	if err != nil || !strings.Contains(out, "Does SDA need a pull-up?") {
		t.Errorf("ls after add (%v):\n%s", err, out)
	}
	if _, _, err := run(addCmd(), "https://www.reddit.com/r/TestSub/comments/def456/other/"); err == nil {
		t.Error("add without --title succeeded with no way to read the thread")
	}
}

func TestTodayKeepsJSONOnStdoutWhenEveryFeedFails(t *testing.T) {
	closedReddit(t)
	var stdout, stderr bytes.Buffer
	c := todayCmd()
	c.SetOut(&stdout)
	c.SetErr(&stderr)
	c.SetArgs([]string{"-o", "json"})
	if err := c.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("today failed outright: %v; it should warn and still print the stored digest", err)
	}
	var v any
	if err := json.Unmarshal(stdout.Bytes(), &v); err != nil {
		t.Errorf("stdout is not JSON (%v):\n%s", err, stdout.String())
	}
	if !strings.Contains(stderr.String(), "HTTP 404") {
		t.Errorf("stderr does not name the 404:\n%s", stderr.String())
	}
}

func TestRedditNudge(t *testing.T) {
	now := time.Date(2026, 12, 7, 11, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name          string
		sync, browsed time.Time
		want          string
	}{
		{"synced this morning", now.Add(-time.Hour), time.Time{}, ""},
		{"never synced, never browsed", time.Time{}, time.Time{}, "Reddit not read today"},
		{"sync stale, browsed today", now.Add(-72 * time.Hour), now.Add(-2 * time.Hour), ""},
		{"sync stale, browsed yesterday", now.Add(-72 * time.Hour), now.Add(-24 * time.Hour), "Reddit not read today"},
	} {
		if got := redditNudge(tc.sync, tc.browsed, now); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestBrowseRedditPrintsEachSubredditAndRecordsOnRequest(t *testing.T) {
	closedReddit(t)
	out, _, err := run(browseCmd(), "reddit", "--print", "--record")
	if err != nil || strings.TrimSpace(out) != "https://www.reddit.com/r/TestSub/new/" {
		t.Fatalf("browse reddit (%v):\n%s", err, out)
	}
	_, db, err := open()
	if err != nil {
		t.Fatal(err)
	}
	if last, err := socialtrack.LastVisit(db, "reddit"); err != nil || last.IsZero() {
		t.Errorf("--record left no reddit visit (%v)", err)
	}
	if _, _, err := run(browseCmd(), "mastodon", "--print"); err == nil {
		t.Error("browse accepted an unknown source")
	}
}
