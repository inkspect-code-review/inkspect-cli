package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkspaceSelection(t *testing.T) {
	t.Setenv("INKSPECT_API_KEY", "")
	t.Setenv("INKSPECT_API_URL", "")
	oldPath, oldWait := configPath, waitLoginPoll
	t.Cleanup(func() { configPath, waitLoginPoll = oldPath, oldWait })
	path := filepath.Join(t.TempDir(), "config", "credentials.json")
	configPath = func() (string, error) { return path, nil }
	waitLoginPoll = func(context.Context, time.Duration) error { return nil }
	key := func(letter string) string { return "isk_live_" + strings.Repeat(letter, 64) }
	first, second, other, refreshed := key("a"), key("b"), key("c"), key("d")
	var expired, denied, legacy atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(r.URL.Path, "/api/cli/device/") && auth != "" {
			t.Error("device request included existing key")
		}
		switch r.URL.Path {
		case "/api/cli/device/start":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["expected_user_id"] != "u1" {
				t.Error("workspace approval missing saved account")
			}
			fmt.Fprintf(w, `{"account_bound":%t,"device_code":%q,"user_code":"ABCD-1234-EF56","verification_uri_complete":"http://%s/cli/authorize?code=ABCD-1234-EF56","interval":5,"expires_in":600}`, !legacy.Load(), strings.Repeat("a", 64), r.Host)
		case "/api/cli/device/poll":
			if legacy.Load() {
				t.Error("polled server without account binding")
			}
			if denied.Load() {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"access_denied"}`)
				return
			}
			fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer"}`, second)
		case "/api/cli/whoami":
			user, slug := "u1", "alpha"
			switch auth {
			case "Bearer " + first:
			case "Bearer " + second, "Bearer " + refreshed:
				if expired.Load() {
					w.WriteHeader(401)
					fmt.Fprint(w, `{"error":"expired"}`)
					return
				}
				slug = "beta"
			case "Bearer " + other:
				user = "u2"
			default:
				t.Error("unexpected credential")
				w.WriteHeader(403)
				return
			}
			fmt.Fprintf(w, `{"user":{"id":%q},"workspace":{"id":"id-%s","slug":%q,"name":%q}}`, user, slug, slug, slug)
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	if err := saveConfig(Config{server.URL, first}); err != nil {
		t.Fatal(err)
	}
	run := func(input, command string, ok bool) string {
		t.Helper()
		before, _ := os.ReadFile(path)
		var out, log bytes.Buffer
		err := Run(strings.Fields(command), strings.NewReader(input), &out, &log)
		if (err == nil) != ok {
			t.Fatalf("%s success expected %v, got %v", command, ok, err)
		}
		if strings.Contains(out.String()+log.String()+fmt.Sprint(err), "isk_live_") {
			t.Fatal("exposed credential")
		}
		after, _ := os.ReadFile(path)
		if !ok && !bytes.Equal(before, after) {
			t.Fatalf("%s changed saved credentials", command)
		}
		return out.String()
	}
	active := func(token string) {
		t.Helper()
		client, err := newClient()
		if err != nil || client.Config.Token != token {
			t.Fatal("wrong credential selected")
		}
	}
	if !strings.Contains(run("", "workspace", true), "* 1. alpha") {
		t.Fatal("previous login missing")
	}
	legacy.Store(true)
	run("", "workspace add --no-browser", false)
	legacy.Store(false)
	denied.Store(true)
	run("", "workspace add --no-browser", false)
	denied.Store(false)
	run("", "workspace add --no-browser", true)
	active(second)
	var list struct {
		Active     string
		Workspaces []workspaceInfo
	}
	if err := json.Unmarshal([]byte(run("", "workspace list --format json", true)), &list); err != nil || list.Active != "beta" || len(list.Workspaces) != 2 || list.Workspaces[1].Slug != "alpha" {
		t.Fatal("invalid workspace list")
	}
	run("", "workspace use alpha", true)
	active(first)
	expired.Store(true)
	run("", "workspace use beta", false)
	expired.Store(false)
	run("", "workspace use missing", false)
	run(other, "workspace add --token-stdin", false)
	run(refreshed, "workspace add --token-stdin", true)
	active(refreshed)
	run("", "workspace use alpha", true)
	run("", "workspace use beta", true)
	active(refreshed)
	s, err := readCredentials()
	if err != nil || len(s.Others) != 1 {
		t.Fatal("duplicate profile after refresh")
	}
	run(first, "login --token-stdin --api-url "+server.URL, true)
	active(first)
	run("", "workspace use beta", true)
	active(refreshed)
	run(other, "login --token-stdin --api-url "+server.URL, false)
	run("", "workspace add --no-browser --token-stdin", false)
	t.Setenv("INKSPECT_API_KEY", "override")
	run("", "workspace use alpha", false)
	t.Setenv("INKSPECT_API_KEY", "")
	t.Setenv("INKSPECT_API_URL", "https://example.invalid")
	run("", "workspace use alpha", false)
	t.Setenv("INKSPECT_API_URL", "")
	run("", "logout", true)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("logout retained access")
	}
}

func TestWorkspaceMenuAndArguments(t *testing.T) {
	for input, want := range map[string]int{"": 0, "\n": 0, "a\n": -1, "2\n": 2} {
		got, err := chooseWorkspace(strings.NewReader(input), io.Discard, 2)
		if err != nil || got != want {
			t.Errorf("choice %q: %d %v", input, got, err)
		}
	}
	for _, input := range []string{"0", "-1", "3", "wrong"} {
		if _, err := chooseWorkspace(strings.NewReader(input), io.Discard, 2); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	for _, command := range []string{"workspace use", "workspace use a b", "workspace list extra", "workspace use a --repo test", "workspace add --api-url https://example.invalid", "workspace unknown"} {
		pos, opts, err := parse(strings.Fields(command))
		if err == nil && validateOptions(pos, opts) == nil {
			t.Errorf("accepted %s", command)
		}
	}
}

func saveConfig(c Config) error {
	previous, err := readCredentials()
	if err != nil {
		return err
	}
	return previous.replace(&credentials{Config: c})
}

func TestConcurrentCredentialUpdates(t *testing.T) {
	oldPath := configPath
	t.Cleanup(func() { configPath = oldPath })
	path := filepath.Join(t.TempDir(), "credentials.json")
	configPath = func() (string, error) { return path, nil }
	initial := credentials{Config: Config{DefaultOrigin, "alpha"}, UserID: "user", Active: &workspaceInfo{"a", "Alpha", "alpha"}, Others: []savedWorkspace{{workspaceInfo{"b", "Beta", "beta"}, "old-beta"}}}
	if err := (credentials{}).replace(&initial); err != nil {
		t.Fatal(err)
	}
	read := func() credentials {
		t.Helper()
		s, err := readCredentials()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	stale, fresh := read(), read()
	fresh.Others[0].Token = "renewed-beta"
	if err := fresh.replace(&fresh); err != nil {
		t.Fatal(err)
	}
	if err := stale.replace(&stale); err == nil {
		t.Fatal("stale update accepted")
	}
	if read().Others[0].Token != "renewed-beta" {
		t.Fatal("inactive key overwritten")
	}
	current := read()
	lock, err := lockCredentials(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if err := current.replace(&current); err == nil {
		t.Error("concurrent write accepted")
	}
	if err := (credentials{}).replace(nil); err == nil {
		t.Error("concurrent logout accepted")
	}
	lock.Close()
	if err := (credentials{}).replace(nil); err != nil {
		t.Fatal(err)
	}
	if err := current.replace(&current); err == nil {
		t.Fatal("restored credentials after logout")
	}
}
