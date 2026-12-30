package cli

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed connector/inkspect.png
var botAvatar []byte

const botGuide = `Manual bot setup
1. Ask the Git server administrator to create a non-admin account named inkspect (display name Inkspect). Verify ownership before using an existing account.
2. Export the official avatar with "inkspect connector bot-guide --avatar-out inkspect.png" and upload it in the account profile.
3. Grant access only to the configured repositories. For Forgejo and Gitea grant read access. Create a bot token with read:repository and read:issue, replacing read:issue with write:issue for publishing. On Forgejo select the specific repositories. Other providers require repository and PR read access and permission to comment if publishing.
4. Set User in config.json to the actual bot login. Save the bot token in a private file. Repeat setup with --git-token-file PATH and --pair-code-file PATH. Never supply an administrator token as the bot token.
`

func exportBotAvatar(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return errors.New("choose an unused path for --avatar-out")
	}
	if _, err = f.Write(botAvatar); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

type botSettings struct {
	Server, Provider, Mode, Model string
	Repositories                  []string
	Publish, AllowHTTP            bool
}
type botIdentity struct {
	ID         int64
	Login      string
	Name       string `json:"full_name"`
	Admin      bool   `json:"is_admin"`
	Restricted bool   `json:"restricted"`
}
type botRepo struct {
	ID          int64
	Name        string `json:"full_name"`
	Permissions struct{ Admin, Pull, Push bool }
}
type botAPI struct {
	url, auth string
	client    *http.Client
}

func setupAPI(cfg botSettings, token string) (botAPI, error) {
	u, err := url.Parse(cfg.Server)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Path, "\\\r\n") {
		return botAPI{}, errors.New("invalid Git server address")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && cfg.AllowHTTP && net.ParseIP(u.Hostname()).IsLoopback()) {
		return botAPI{}, errors.New("automatic setup requires HTTPS except for an explicitly enabled loopback test")
	}
	return botAPI{strings.TrimRight(cfg.Server, "/") + "/api/v1", "token " + token, &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// The installation credential stays in this short-lived host process. Never
// include provider bodies, headers or credentials in CLI diagnostics.
func (a botAPI) call(method, path string, data, result any) (int, error) {
	var input io.Reader
	if data != nil {
		body, err := json.Marshal(data)
		if err != nil {
			return 0, errors.New("invalid request")
		}
		input = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, a.url+path, input)
	if err != nil {
		return 0, errors.New("invalid request")
	}
	req.Header.Set("Authorization", a.auth)
	req.Header.Set("Accept", "application/json")
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.client.Do(req)
	if err != nil {
		return 0, errors.New("could not reach the Git server from the CLI host")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("Git server returned HTTP %d", res.StatusCode)
	}
	if result != nil && json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(result) != nil {
		return res.StatusCode, errors.New("invalid Git server response")
	}
	return res.StatusCode, nil
}

var botRepoName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

func botRepos(api botAPI, cfg botSettings, admin bool) (map[int64]string, error) {
	repos := map[int64]string{}
	for _, name := range cfg.Repositories {
		if !botRepoName.MatchString(name) {
			return nil, errors.New("invalid repository name")
		}
		var repo botRepo
		if _, err := api.call("GET", "/repos/"+name, nil, &repo); err != nil {
			return nil, fmt.Errorf("cannot read repository %s: %w", name, err)
		}
		if repo.ID < 1 || !strings.EqualFold(repo.Name, name) || !repo.Permissions.Pull || repo.Permissions.Admin != admin || (!admin && repo.Permissions.Push) {
			return nil, fmt.Errorf("insufficient access or unexpected repository for %s", name)
		}
		repos[repo.ID] = repo.Name
	}
	if len(repos) == 0 || len(repos) != len(cfg.Repositories) {
		return nil, errors.New("choose distinct repositories for the bot")
	}
	return repos, nil
}

// Provision a fresh service account only. An existing username never proves
// ownership, even when the caller has site administration privileges.
func provisionBot(cfg botSettings, adminToken string) (string, error) {
	if cfg.Provider != "forgejo" && cfg.Provider != "gitea" {
		return "", errors.New("this provider requires manual setup")
	}
	admin, err := setupAPI(cfg, adminToken)
	if err != nil {
		return "", err
	}
	var who botIdentity
	if _, err = admin.call("GET", "/user", nil, &who); err != nil {
		return "", fmt.Errorf("cannot verify setup identity: %w", err)
	}
	if who.ID < 1 || !who.Admin {
		return "", errors.New("site administrator access is required for automatic setup")
	}
	status, err := admin.call("GET", "/users/inkspect", nil, nil)
	if err == nil {
		return "", errors.New("the inkspect login is taken; existing account and permissions were left unchanged")
	}
	if status != http.StatusNotFound {
		return "", fmt.Errorf("cannot check the inkspect login: %w", err)
	}
	repos, err := botRepos(admin, cfg, true)
	if err != nil {
		return "", err
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return "", err
	}
	password := "Ic1!" + hex.EncodeToString(secret[:])
	var created botIdentity
	_, err = admin.call("POST", "/admin/users", map[string]any{
		"username": "inkspect", "full_name": "Inkspect", "email": "inkspect-bot@example.invalid",
		"password": password, "must_change_password": false, "restricted": true, "send_notify": false,
	}, &created)
	if err != nil {
		return "", fmt.Errorf("could not confirm account creation: %w", err)
	}
	bot := admin
	bot.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte("inkspect:"+password))
	if err = setupNewBot(admin, bot, created, cfg, repos); err != nil {
		return "", fmt.Errorf("new inkspect account needs administrator attention before reuse: %w", err)
	}
	key, err := createBotKey(bot, cfg, repos)
	if err != nil {
		return "", fmt.Errorf("account created but token setup failed; have an administrator finish setup: %w", err)
	}
	return key, nil
}

func setupNewBot(admin, bot botAPI, created botIdentity, cfg botSettings, repos map[int64]string) error {
	if created.ID < 1 || created.Login != "inkspect" || created.Admin || !created.Restricted {
		return errors.New("unexpected account privileges")
	}
	var user botIdentity
	if _, err := bot.call("GET", "/user", nil, &user); err != nil || user.ID != created.ID || user.Login != "inkspect" || user.Admin || !user.Restricted || user.Name != "Inkspect" {
		return errors.New("could not verify the new bot identity")
	}
	if _, err := bot.call("POST", "/user/avatar", map[string]string{"image": base64.StdEncoding.EncodeToString(botAvatar)}, nil); err != nil {
		return fmt.Errorf("avatar upload failed: %w", err)
	}
	for _, name := range cfg.Repositories {
		var current botIdentity
		if _, err := admin.call("GET", "/users/inkspect", nil, &current); err != nil || current.ID != created.ID || current.Login != "inkspect" || current.Admin || !current.Restricted {
			return errors.New("bot identity changed")
		}
		var repo botRepo
		if _, err := admin.call("GET", "/repos/"+name, nil, &repo); err != nil || !repo.Permissions.Admin || repos[repo.ID] != repo.Name || !strings.EqualFold(name, repo.Name) {
			return errors.New("repository identity changed")
		}
		if _, err := admin.call("PUT", "/repos/"+name+"/collaborators/inkspect", map[string]string{"permission": "read"}, nil); err != nil {
			return fmt.Errorf("granting read access on %s failed: %w", name, err)
		}
	}
	return nil
}

func createBotKey(bot botAPI, cfg botSettings, repos map[int64]string) (string, error) {
	issue := "read:issue"
	if cfg.Publish {
		issue = "write:issue"
	}
	scopes := []string{"read:repository", issue}
	options := map[string]any{"name": "inkspect-connector", "scopes": scopes}
	if cfg.Provider == "forgejo" {
		targets := make([]map[string]string, 0, len(repos))
		for _, name := range cfg.Repositories {
			owner, project, _ := strings.Cut(name, "/")
			targets = append(targets, map[string]string{"owner": owner, "name": project})
		}
		options["repositories"] = targets
	}
	var access struct {
		ID           int64
		Token        string `json:"sha1"`
		Scopes       []string
		Repositories []botRepo
	}
	const path = "/users/inkspect/tokens"
	if _, err := bot.call("POST", path, options, &access); err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep && access.ID > 0 {
			_, _ = bot.call("DELETE", fmt.Sprintf("%s/%d", path, access.ID), nil, nil)
		}
	}()
	if access.ID <= 0 || access.Token == "" || strings.ContainsAny(access.Token, "\r\n") || len(access.Scopes) != 2 || !slices.Contains(access.Scopes, scopes[0]) || !slices.Contains(access.Scopes, scopes[1]) {
		return "", errors.New("unexpected bot token permissions")
	}
	if cfg.Provider == "forgejo" {
		if len(access.Repositories) != len(repos) {
			return "", errors.New("Forgejo did not confirm the selected repositories")
		}
		seen := map[int64]bool{}
		for _, r := range access.Repositories {
			if r.ID < 1 || seen[r.ID] || repos[r.ID] == "" || !strings.EqualFold(r.Name, repos[r.ID]) {
				return "", errors.New("unexpected token repository")
			}
			seen[r.ID] = true
		}
	}
	api := bot
	api.auth = "token " + access.Token
	granted, err := botRepos(api, cfg, false)
	if err != nil {
		return "", err
	}
	for id, name := range repos {
		if granted[id] != name {
			return "", errors.New("token repository mismatch")
		}
	}
	keep = true
	return access.Token, nil
}
