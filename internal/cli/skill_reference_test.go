package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Validate the examples without logging in, uploading source or executing them.
func TestSkillCoversCLI(t *testing.T) {
	data, err := os.ReadFile("../../skills/inkspect/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("(?m)(?:^|`)inkspect ([^`\\r\\n]+)")
	words := regexp.MustCompile(`"[^"]*"|[^\s]+`)
	commands := map[string]bool{}
	flags := map[string]bool{}
	for _, match := range examples.FindAllStringSubmatch(string(data), -1) {
		pos, opts, err := parse(words.FindAllString(match[1], -1))
		if err != nil {
			t.Errorf("%s: %v", match[1], err)
			continue
		}
		for flag := range opts {
			flags[flag] = true
		}
		if len(pos) == 0 {
			if opts["version"] == "" && opts["help"] == "" {
				t.Errorf("missing command in %q", match[1])
			}
			continue
		}
		if err := validateOptions(pos, opts); err != nil {
			t.Errorf("%s: %v", match[1], err)
		}
		commands[commandName(pos)] = true
	}
	for name := range commandOptions {
		if !commands[name] {
			t.Errorf("missing skill example for inkspect %s", name)
		}
	}
	for _, group := range []map[string]bool{booleanFlags, valueFlags} {
		for flag := range group {
			if !flags[flag] {
				t.Errorf("missing skill example with --%s", flag)
			}
		}
	}
	for _, lookup := range []string{"status", "show"} {
		if !strings.Contains(string(data), "inkspect review "+lookup+" <review-id> --format json") {
			t.Errorf("missing repository-independent JSON lookup for review %s", lookup)
		}
	}
}

// Exercise the documented resume commands outside a checkout, without a
// credential, GitHub connection or real Cloud job.
func TestSkillReviewLookupsAreReadOnly(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct{ name, id, repo string }{
		{"local", "01234567-89ab-4cde-8123-456789abcdef", ""},
		{"pr", "J-0123456789abcdef0123456789abcdef", "owner/name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.Method != http.MethodGet || q.Get("id") != tc.id || q.Get("repository") != tc.repo {
					t.Errorf("unexpected review request: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var status string
				switch r.URL.Path {
				case "/api/cli/reviews/status":
					status = "running"
				case "/api/cli/reviews/show":
					status = "completed"
				default:
					t.Errorf("unexpected endpoint: %s", r.URL)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				job := map[string]any{"id": tc.id, "status": status}
				report := map[string]any{"decision": "needs_changes", "findings": []string{"fixture"}}
				if tc.repo == "" {
					report = map[string]any{"review": report}
				} else {
					job = map[string]any{"job": job}
				}
				if status == "completed" {
					job["report"] = report
				}
				_ = json.NewEncoder(w).Encode(job)
			}))
			defer server.Close()
			client := &Client{Config{server.URL, "test"}, server.Client()}
			for _, op := range []string{"status", "show"} {
				var out, log bytes.Buffer
				opts := options{"format": "json"}
				if tc.repo != "" {
					opts["repo"] = tc.repo
				}
				if err := reviewCommand(client, []string{op, tc.id}, opts, &out, &log); err != nil {
					t.Fatal(err)
				}
				var result map[string]any
				if json.Unmarshal(out.Bytes(), &result) != nil || reviewID(result) != tc.id || log.Len() > 0 {
					t.Fatalf("invalid response: %s %s", out.String(), log.String())
				}
				if op == "status" && !pendingReview(result) {
					t.Fatalf("pending status lost: %v", result)
				}
				if op == "show" {
					report, _ := result["report"].(map[string]any)
					if tc.repo == "" {
						report, _ = report["review"].(map[string]any)
					}
					if reviewState(result) != "completed" || report["decision"] != "needs_changes" || len(array(report["findings"])) != 1 {
						t.Fatalf("review decision or findings lost: %v", result)
					}
				}
			}
		})
	}
}
