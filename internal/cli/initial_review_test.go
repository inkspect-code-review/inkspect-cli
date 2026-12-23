package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func newCheckout(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_DEFAULT_HASH", "sha1")
	t.Setenv("GIT_DEFAULT_REF_FORMAT", "files")
	if b, err := exec.Command("git", "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, b)
	}
}

func writeFixture(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestInitialReviewUntrackedRequiresOptIn(t *testing.T) {
	newCheckout(t)
	writeFixture(t, "cart.js", "example")
	writeFixture(t, ".env", "private")
	writeFixture(t, ".gitignore", "generated.js\n")
	writeFixture(t, "generated.js", "generated")
	writeFixture(t, ".inkspectignore", "ignored.js\n")
	writeFixture(t, "ignored.js", "ignored")
	if _, err := collectSnapshot(options{}); !errors.Is(err, errInitialFiles) {
		t.Fatalf("untracked files must require opt-in: %v", err)
	}
	if _, err := collectSnapshot(options{"staged": "true"}); !errors.Is(err, errNoStagedFiles) {
		t.Fatalf("empty index: %v", err)
	}
	var out, log bytes.Buffer
	if err := Run([]string{"review", "local", "--include-untracked", "--dry-run", "--format=json"}, strings.NewReader(""), &out, &log); err != nil {
		t.Fatal(err)
	}
	var dry struct {
		Files      []string
		Uploads    *bool
		SnapshotID string `json:"snapshot_id"`
		Baseline   map[string]string
		Omissions  []Omission
	}
	if err := json.Unmarshal(out.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if log.Len() != 0 || dry.Uploads == nil || *dry.Uploads || strings.Join(dry.Files, ",") != ".gitignore,.inkspectignore,cart.js" ||
		len(dry.Omissions) != 2 || dry.Omissions[0].Path != ".env" || dry.Omissions[1].Path != "ignored.js" {
		t.Fatalf("unexpected preview: %s %s", out.String(), log.String())
	}
	if dry.Baseline["reference"] != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("wrong empty tree: %v", dry.Baseline)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var s Snapshot
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			t.Error(err)
		}
		if r.Method != "POST" || r.URL.Path != "/api/cli/reviews/local" || s.SnapshotID == "" || s.SnapshotID != dry.SnapshotID ||
			s.Baseline["reference"] != dry.Baseline["reference"] || len(s.Files) != len(dry.Files) {
			t.Error("submission does not match preview")
		}
		for i, f := range s.Files {
			if i >= len(dry.Files) || f.Path != dry.Files[i] || f.Before != nil || f.After == nil || f.Role != "changed" {
				t.Errorf("unexpected initial file: %+v", f)
			}
		}
		_, _ = w.Write([]byte(`{"id":"local","status":"completed"}`))
	}))
	defer server.Close()
	out.Reset()
	err := reviewCommand(&Client{Config{server.URL, "test"}, server.Client()}, []string{"local"}, options{"format": "json", "include-untracked": "true"}, &out, &log)
	if err != nil || requests != 1 || log.Len() != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"local_freshness": "current"`) {
		t.Fatalf("submit: %v %d %s %s", err, requests, out.String(), log.String())
	}
	if _, err := os.Stat(filepath.Join(".git", "index")); !os.IsNotExist(err) {
		t.Fatal("review changed the index")
	}
}

func TestInitialReviewRespectsStagedFilesAndExclusions(t *testing.T) {
	newCheckout(t)
	writeFixture(t, "cart.js", "staged")
	writeFixture(t, ".inkspectignore", "private.js\n")
	writeFixture(t, "private.js", "excluded")
	if b, err := exec.Command("git", "add", "--", "cart.js", "private.js", ".inkspectignore").CombinedOutput(); err != nil {
		t.Fatalf("staging fixture: %v %s", err, b)
	}
	writeFixture(t, "cart.js", "working")
	writeFixture(t, ".inkspectignore", "")
	writeFixture(t, "new.js", "new")
	for _, staged := range []bool{false, true} {
		opts, want := options{}, "working"
		if staged {
			opts["staged"], want = "true", "staged"
		}
		s, err := collectSnapshot(opts)
		if err != nil || len(s.Files) != 2 || s.Files[1].Path != "cart.js" || s.Files[1].Before != nil ||
			s.Files[1].After == nil || *s.Files[1].After != want || len(s.Omissions) != 1 || s.Omissions[0].Path != "private.js" {
			t.Fatalf("staged=%v: %v %+v", staged, err, s)
		}
	}
}

func TestInitialReviewDoesNotMaskGitErrors(t *testing.T) {
	newCheckout(t)
	writeFixture(t, "cart.js", "example")
	for _, base := range []string{"absent", "", "HEAD"} {
		if _, err := collectSnapshot(options{"base": base, "include-untracked": "true"}); !errors.Is(err, errBase) {
			t.Fatalf("bad base %q was ignored: %v", base, err)
		}
	}
	writeFixture(t, filepath.Join(".git", "refs", "heads", "main"), strings.Repeat("a", 40)+"\n")
	if _, err := collectSnapshot(options{"include-untracked": "true"}); !errors.Is(err, errHead) {
		t.Fatalf("broken HEAD treated as an empty tree: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := collectSnapshot(options{}); !errors.Is(err, errGitMissing) {
		t.Fatalf("missing Git: %v", err)
	}
}

func TestReviewErrorFormats(t *testing.T) {
	for _, args := range [][]string{
		{"review", "local", "--format", "json"},
		{"review", "local", "--format=json"},
	} {
		var out bytes.Buffer
		WriteError(&out, args, errInitialFiles)
		var response struct{ Error commandError }
		if json.Unmarshal(out.Bytes(), &response) != nil || response.Error.Code != "no_eligible_changes" || !strings.Contains(response.Error.Message, "--include-untracked") {
			t.Fatalf("unexpected error: %s", out.String())
		}
	}
	for _, args := range [][]string{{"review", "local"}, {"ask", "--", "--format=json"}, {"review", "local", "--task", "--format=json"}} {
		var out bytes.Buffer
		WriteError(&out, args, errHead)
		if !strings.HasPrefix(out.String(), "inkspect: ") {
			t.Fatalf("unexpected text error: %s", out.String())
		}
	}
}

func TestLocalReviewJSONKeepsJobIDOnPollFailure(t *testing.T) {
	newCheckout(t)
	writeFixture(t, "cart.js", "example")
	var posts, polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts++
			_, _ = w.Write([]byte(`{"id":"previously-accepted","status":"queued"}`))
			return
		}
		polls++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"unavailable"}`))
	}))
	defer server.Close()
	var out, log bytes.Buffer
	err := reviewCommand(&Client{Config{server.URL, "test"}, server.Client()}, []string{"local"}, options{"format": "json", "include-untracked": "true"}, &out, &log)
	var state map[string]any
	if err == nil || posts != 1 || polls != 1 || log.Len() != 0 || json.Unmarshal(out.Bytes(), &state) != nil || reviewID(state) != "previously-accepted" {
		t.Fatalf("poll failure: %v posts=%d polls=%d stdout=%s stderr=%s", err, posts, polls, out.String(), log.String())
	}
}
