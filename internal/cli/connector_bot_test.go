package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBotGuide(t *testing.T) {
	var log bytes.Buffer
	for _, args := range [][]string{{"setup"}, {"setup", "--admin-token-file", "a", "--git-token-file", "b"}} {
		log.Reset()
		if connectorCommand(args, &log, &log) == nil || !strings.Contains(log.String(), "Manual bot setup") {
			t.Fatal("missing manual guidance")
		}
	}
	path := filepath.Join(t.TempDir(), "logo.png")
	args := []string{"bot-guide", "--avatar-out", path}
	if err := connectorCommand(args, &log, &log); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, botAvatar) {
		t.Fatal("unexpected avatar")
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if connectorCommand(args, &log, &log) == nil {
		t.Fatal("overwrote an existing file")
	}
}
func TestBotPreflight(t *testing.T) {
	for _, origin := range []string{"http://git.example", "https://user@git.example", "https://git.example/?key=foo", "http://localhost"} {
		if _, err := setupAPI(botSettings{Server: origin, AllowHTTP: true}, "setup"); err == nil {
			t.Error(origin)
		}
	}
	for _, scenario := range []string{"ordinary", "taken", "redirect", "missing access", "unsupported", "path"} {
		t.Run(scenario, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || scenario == "unsupported" {
					t.Error("unexpected operation")
				}
				switch r.URL.Path {
				case "/api/v1/user":
					if scenario == "redirect" {
						http.Redirect(w, r, "/unexpected", 302)
						return
					}
					fmt.Fprintf(w, `{"id":3,"is_admin":%t}`, scenario != "ordinary")
				case "/api/v1/users/inkspect":
					if scenario == "ordinary" {
						t.Error("continued without admin")
					}
					if scenario != "taken" {
						http.NotFound(w, r)
					}
				case "/api/v1/repos/org/repo":
					http.Error(w, "setup-secret", 403)
				default:
					t.Error("unexpected path")
				}
			}))
			defer server.Close()
			cfg := botSettings{Provider: "forgejo", Server: server.URL, AllowHTTP: true, Repositories: []string{"org/repo"}}
			if scenario == "unsupported" {
				cfg.Provider = "ghes"
			}
			if scenario == "path" {
				cfg.Repositories = []string{"../admin"}
			}
			if key, err := provisionBot(cfg, "setup-secret"); err == nil || key != "" || strings.Contains(err.Error(), "setup-secret") {
				t.Fatal("unsafe fallback")
			}
		})
	}
}

func TestBotSetup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	for _, scenario := range []string{"forgejo", "gitea", "extra scope", "wrong project", "avatar failed", "push access"} {
		t.Run(scenario, func(t *testing.T) {
			provider := "forgejo"
			issue := "write:issue"
			if scenario == "gitea" {
				provider, issue = "gitea", "read:issue"
			}
			const user = `{"id":2,"login":"inkspect","full_name":"Inkspect","restricted":true}`
			var password string
			var granted, avatar, revoked bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth := r.Header.Get("Authorization")
				isAdmin := auth == "token admin-secret"
				bot := auth == "token bot-secret"
				login, pass, basic := r.BasicAuth()
				isNew := basic && login == "inkspect" && pass == password && len(pass) >= 32
				check := func(ok bool) {
					if !ok {
						t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					}
				}
				decode := func(dst any) { check(json.NewDecoder(r.Body).Decode(dst) == nil) }
				switch r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1") {
				case "GET /user":
					if isAdmin {
						fmt.Fprint(w, `{"id":1,"is_admin":true}`)
						return
					}
					check(isNew)
					fmt.Fprint(w, user)
				case "GET /users/inkspect":
					check(isAdmin)
					if password == "" {
						http.NotFound(w, r)
						return
					}
					fmt.Fprint(w, user)
				case "GET /repos/org/repo":
					check(isAdmin || (bot && granted))
					fmt.Fprintf(w, `{"id":7,"full_name":"org/repo","permissions":{"pull":true,"admin":%t,"push":%t}}`, isAdmin, scenario == "push access")
				case "POST /admin/users":
					var u struct {
						Username, Password string
						Name               string `json:"full_name"`
						Restricted, Admin  bool
					}
					decode(&u)
					check(isAdmin && u.Username == "inkspect" && u.Name == "Inkspect" && u.Restricted && !u.Admin && password == "")
					password = u.Password
					fmt.Fprint(w, user)
				case "POST /user/avatar":
					var data struct{ Image []byte }
					decode(&data)
					check(isNew && bytes.Equal(data.Image, botAvatar))
					if scenario == "avatar failed" {
						http.Error(w, "admin-secret", 403)
						return
					}
					avatar = true
					w.WriteHeader(204)
				case "PUT /repos/org/repo/collaborators/inkspect":
					var grant struct{ Permission string }
					decode(&grant)
					check(avatar && isAdmin && grant.Permission == "read")
					granted = true
					w.WriteHeader(204)
				case "POST /users/inkspect/tokens":
					var tok struct {
						Scopes       []string
						Repositories []struct{ Owner, Name string }
					}
					decode(&tok)
					check(granted && isNew && slices.Equal(tok.Scopes, []string{"read:repository", issue}))
					response := map[string]any{"id": 8, "sha1": "bot-secret", "scopes": tok.Scopes}
					if provider == "forgejo" {
						check(len(tok.Repositories) == 1 && tok.Repositories[0].Owner == "org" && tok.Repositories[0].Name == "repo")
						id := 7
						if scenario == "wrong project" {
							id++
						}
						response["repositories"] = []map[string]any{{"id": id, "full_name": "org/repo"}}
					} else {
						check(tok.Repositories == nil)
					}
					if scenario == "extra scope" {
						response["scopes"] = append(tok.Scopes, "write:admin")
					}
					_ = json.NewEncoder(w).Encode(response)
				case "DELETE /users/inkspect/tokens/8":
					check(isNew)
					revoked = true
					w.WriteHeader(204)
				default:
					check(false)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("XDG_CONFIG_HOME", dir)
			t.Setenv("PATH", dir)
			save := func(name, data string) string {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(data), 0700); err != nil {
					t.Fatal(err)
				}
				return path
			}
			save("docker", "#!/bin/sh\necho \"$*\"\n")
			cfg := fmt.Sprintf(`{"Mode":"cloud","Provider":%q,"Server":%q,"uSer":"old","AllowHTTP":true,"Repositories":["org/repo"],"Publish":%t,"Existing":true}`, provider, server.URL, provider == "forgejo")
			args := []string{"setup", "--config", save("settings", cfg), "--admin-token-file", save("admin", "admin-secret"), "--pair-code-file", save("pair", "icp_"+strings.Repeat("a", 64))}
			var log bytes.Buffer
			err := connectorCommand(args, &log, &log)
			server.Close()
			output := log.String() + fmt.Sprint(err)
			for _, secret := range []string{"admin-secret", "bot-secret", password} {
				if secret == "" || strings.Contains(output, secret) {
					t.Fatal("account missing or credential exposed")
				}
			}
			root, _ := os.UserConfigDir()
			install := filepath.Join(root, "Inkspect", "connectors", "default")
			if scenario != provider {
				if err == nil || !strings.Contains(output, "Manual bot setup") || revoked != (scenario != "avatar failed") {
					t.Fatal("unexpected error recovery")
				}
				if _, e := os.Stat(install); !os.IsNotExist(e) {
					t.Fatal("installation survived failed provisioning")
				}
				return
			}
			if err != nil || revoked {
				t.Fatal(err)
			}
			files, _ := os.ReadDir(install)
			if len(files) != 4 {
				t.Fatal("incomplete installation")
			}
			for _, file := range files {
				data, e := os.ReadFile(filepath.Join(install, file.Name()))
				if e != nil || bytes.Contains(data, []byte("admin-secret")) || bytes.Contains(data, []byte(password)) {
					t.Fatal("unexpected credential")
				}
				if file.Name() == "git_token" && string(data) != "bot-secret" {
					t.Fatal("missing token")
				}
				if file.Name() == "config.json" && (!bytes.Contains(data, []byte(`"User":"inkspect"`)) || !bytes.Contains(data, []byte(`"Existing":true`)) || bytes.Contains(data, []byte("old"))) {
					t.Fatal("unexpected settings")
				}
			}
		})
	}
}
