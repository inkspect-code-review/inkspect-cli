package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Keep origin and the active token at the top level for older clients.
// Only explicitly added workspaces share a credential file and account.
type credentials struct {
	Config
	revision [32]byte         // Digest of the complete file when read. Never persisted.
	UserID   string           `json:"user_id,omitempty"`
	Active   *workspaceInfo   `json:"active,omitempty"`
	Others   []savedWorkspace `json:"others,omitempty"`
}

type workspaceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type savedWorkspace struct {
	workspaceInfo
	Token string `json:"token"`
}

func workspaceProfile(c *Client) (string, workspaceInfo, error) {
	v, err := c.request("GET", "/api/cli/whoami", nil)
	if err != nil {
		return "", workspaceInfo{}, err
	}
	user, _ := v["user"].(map[string]any)
	ws, _ := v["workspace"].(map[string]any)
	uid, _ := user["id"].(string)
	id, _ := ws["id"].(string)
	name, _ := ws["name"].(string)
	slug, _ := ws["slug"].(string)
	if uid == "" || id == "" || name == "" || slug == "" {
		return "", workspaceInfo{}, errors.New("invalid workspace response")
	}
	return uid, workspaceInfo{id, name, slug}, nil
}

func (s credentials) entries() []savedWorkspace {
	return append([]savedWorkspace{{*s.Active, s.Token}}, s.Others...)
}

func (s credentials) activate(c *Client, expected *workspaceInfo, out io.Writer) error {
	uid, ws, err := workspaceProfile(c)
	if err != nil {
		return err
	}
	if uid != s.UserID || c.Config.Origin != s.Origin {
		return errors.New("choose a workspace from the same account and API origin, or run inkspect logout to clear saved workspaces")
	}
	if expected != nil && (ws.ID != expected.ID || ws.Slug != expected.Slug) {
		return errors.New("workspace identity changed; run inkspect workspace add to refresh it")
	}
	next := credentials{Config: c.Config, UserID: uid, Active: &ws}
	for _, entry := range s.entries() {
		if entry.ID == ws.ID {
			continue
		}
		if entry.Slug == ws.Slug {
			return errors.New("workspace slug conflicts with another saved workspace")
		}
		next.Others = append(next.Others, entry)
	}
	if err := s.replace(&next); err != nil {
		return err
	}
	fmt.Fprintf(out, "Active workspace: %s\n", ws.label())
	return nil
}

func (w workspaceInfo) label() string {
	return strings.Join(strings.Fields(terminalText(w.Name+" ("+w.Slug+")")), " ")
}

func workspaceCommand(pos []string, o options, in io.Reader, out, log io.Writer) error {
	if os.Getenv("INKSPECT_API_KEY") != "" {
		return errors.New("INKSPECT_API_KEY overrides saved workspaces; unset it first")
	}
	if o["no-browser"] != "" && o["token-stdin"] != "" {
		return errors.New("choose --token-stdin or --no-browser")
	}
	s, err := readCredentials()
	if err != nil {
		return err
	}
	if s.Token == "" {
		return errors.New("sign in with inkspect login first")
	}
	if err := validateOrigin(s.Origin); err != nil {
		return err
	}
	if origin := cloudOrigin(os.Getenv("INKSPECT_API_URL")); origin != "" && strings.TrimRight(origin, "/") != strings.TrimRight(s.Origin, "/") {
		return errors.New("INKSPECT_API_URL differs from the saved workspace origin; unset it first")
	}
	// A single-workspace login has no cached identity. Resolve it before adding
	// a second key, without changing the saved login on cancellation.
	if s.Active == nil {
		uid, ws, err := workspaceProfile(&Client{s.Config, httpClient()})
		if err != nil {
			return err
		}
		s.UserID, s.Active = uid, &ws
	}
	entries := s.entries()
	command := commandName(pos)
	if command == "workspace list" && o["format"] == "json" {
		workspaces := make([]workspaceInfo, len(entries))
		for i, entry := range entries {
			workspaces[i] = entry.workspaceInfo
		}
		return output(out, map[string]any{"active": s.Active.Slug, "workspaces": workspaces}, "json")
	}
	var selected *savedWorkspace
	switch command {
	case "workspace list", "workspace":
		for i, entry := range entries {
			mark := " "
			if i == 0 {
				mark = "*"
			}
			fmt.Fprintf(out, "%s %d. %s\n", mark, i+1, entry.label())
		}
		if command == "workspace list" || !isTerminal(in) {
			fmt.Fprintln(out, "Use inkspect workspace use <slug> or inkspect workspace add.")
			return nil
		}
		choice, err := chooseWorkspace(in, log, len(entries))
		if err != nil || choice == 0 {
			return err
		}
		if choice > 0 {
			selected = &entries[choice-1]
		}
	case "workspace use":
		i := slices.IndexFunc(entries, func(w savedWorkspace) bool { return w.Slug == pos[2] })
		if i < 0 {
			return errors.New("workspace not saved; run inkspect workspace add")
		}
		selected = &entries[i]
	}
	if selected != nil {
		return s.activate(&Client{Config{s.Origin, selected.Token}, httpClient()}, &selected.workspaceInfo, out)
	}
	return s.add(o, in, out, log)
}

func (s credentials) add(o options, in io.Reader, out, log io.Writer) error {
	if o["token-stdin"] != "" {
		token, err := readToken(in)
		if err != nil {
			return err
		}
		return s.activate(&Client{Config{s.Origin, token}, httpClient()}, nil, out)
	}
	o["api-url"] = s.Origin
	return browserLogin(o, in, out, log, s)
}

// Zero cancels, -1 starts approval, and positive choices are one-based.
func chooseWorkspace(in io.Reader, log io.Writer, count int) (int, error) {
	fmt.Fprint(log, "Choose a number, a to add, or Enter to cancel: ")
	scanner := bufio.NewScanner(in)
	if !scanner.Scan() {
		return 0, scanner.Err()
	}
	choice := strings.TrimSpace(scanner.Text())
	switch choice {
	case "":
		return 0, nil
	case "a":
		return -1, nil
	}
	n, err := strconv.Atoi(choice)
	if err != nil || n < 1 || n > count {
		return 0, errors.New("invalid workspace number")
	}
	return n, nil
}
