package cli

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed connector/compose.yaml
var connectorCompose []byte

//go:embed connector/local.yaml
var connectorLocal []byte

var connectorModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,80}:[A-Za-z0-9][A-Za-z0-9_.-]{0,64}$`)

const connectorUsage = `connector setup --config config.json (--admin-token-file PATH | --git-token-file PATH) --pair-code-file PATH [--name NAME]
connector bot-guide [--avatar-out inkspect.png]
Use --admin-token-file once for Forgejo or Gitea (read:user, write:admin, write:repository).
Use --git-token-file only for a manually configured bot.
connector doctor|status|rotate|stop|start|upgrade|prepare-model [--name NAME]
Docker Compose, a local inkspect-connector:local image and a scoped pairing code are required.
Use a different name for each installation. Keep secret files outside source checkouts.
`

func connectorCommand(args []string, out, log io.Writer) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Fprint(out, connectorUsage)
		return nil
	}
	fs := flag.NewFlagSet("connector", flag.ContinueOnError)
	fs.SetOutput(log)
	name := fs.String("name", "default", "installation")
	config := fs.String("config", "", "settings")
	pair := fs.String("pair-code-file", "", "pairing code file")
	token := fs.String("git-token-file", "", "bot credential file")
	admin := fs.String("admin-token-file", "", "one-time Forgejo or Gitea administrator credential file")
	avatar := fs.String("avatar-out", "", "export the bot avatar")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || !regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,40}$").MatchString(*name) {
		return errors.New("invalid connector arguments")
	}
	if args[0] == "bot-guide" {
		fmt.Fprint(out, botGuide)
		if *avatar != "" {
			return exportBotAvatar(*avatar)
		}
		return nil
	}
	if args[0] == "setup" && (*admin == "") == (*token == "") {
		fmt.Fprint(log, botGuide)
		return errors.New("choose either --admin-token-file for automatic setup or --git-token-file for a bot")
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "Inkspect", "connectors", *name)
	docker := func(work string, cmd ...string) error {
		c := exec.Command("docker", cmd...)
		c.Dir = work
		c.Stdout = out
		c.Stderr = log
		if c.Run() != nil {
			return errors.New("Docker command failed, check Docker Engine and Compose")
		}
		return nil
	}
	if args[0] == "doctor" || args[0] == "setup" {
		for _, check := range [][]string{{"version", "--format", "{{.Server.Version}}"}, {"compose", "version"}, {"image", "inspect", "--format", "{{.Id}}", "inkspect-connector:local"}} {
			if err = docker("", check...); err != nil {
				return err
			}
		}
		if args[0] == "doctor" {
			return nil
		}
	}
	project := "inkspect-connector-" + *name
	var model string
	if args[0] == "setup" {
		data, e := os.ReadFile(*config)
		if e != nil {
			return errors.New("provide --config")
		}
		var settings botSettings
		if json.Unmarshal(data, &settings) != nil || (settings.Mode != "cloud" && settings.Mode != "local") {
			return errors.New("set Mode to cloud or local")
		}
		if settings.Mode == "local" {
			if !connectorModel.MatchString(settings.Model) {
				return errors.New("provide a local embedding model with an explicit tag")
			}
			model = settings.Model
		}
		if *admin != "" {
			if settings.Provider != "forgejo" && settings.Provider != "gitea" {
				fmt.Fprint(log, botGuide)
				return errors.New("automatic setup is available for Forgejo and Gitea")
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil {
				return err
			}
			for field := range fields {
				if strings.EqualFold(field, "User") {
					delete(fields, field)
				}
			}
			fields["User"] = json.RawMessage(`"inkspect"`)
			data, e = json.Marshal(fields)
			if e != nil || json.Unmarshal(data, &settings) != nil {
				return errors.New("invalid bot settings")
			}
		}
		validate := exec.Command("docker", "run", "--rm", "--pull=never", "--network=none", "--read-only", "-i", "inkspect-connector:local", "check-config")
		validate.Stdin = bytes.NewReader(data)
		validate.Stderr = log
		if validate.Run() != nil {
			return errors.New("invalid connector settings or incompatible local image")
		}
		code, e := os.ReadFile(*pair)
		if e != nil || !regexp.MustCompile("^icp_[a-f0-9]{64}$").MatchString(strings.TrimSpace(string(code))) {
			return errors.New("provide --pair-code-file")
		}
		credential := *token
		if *admin != "" {
			credential = *admin
		}
		key, e := os.ReadFile(credential)
		if e != nil || len(strings.TrimSpace(string(key))) == 0 || strings.ContainsAny(strings.TrimSpace(string(key)), "\n\r") {
			fmt.Fprint(log, botGuide)
			return errors.New("provide a readable credential file containing a single token")
		}
		if e = os.MkdirAll(filepath.Dir(dir), 0700); e != nil {
			return e
		}
		if e = os.Mkdir(dir, 0700); e != nil {
			return errors.New("cannot create installation, choose an unused --name")
		}
		if *admin != "" {
			botKey, err := provisionBot(settings, strings.TrimSpace(string(key)))
			if err != nil {
				_ = os.Remove(dir) // Only the empty installation reservation.
				fmt.Fprint(log, botGuide)
				return err
			}
			key = []byte(botKey)
			fmt.Fprintln(out, "Created @inkspect with the Inkspect avatar. Revoke the temporary setup token.")
		}
		if e = os.WriteFile(filepath.Join(dir, "git_token"), key, 0444); e != nil {
			return fmt.Errorf("cannot store bot token, revoke it before retrying: %w", e)
		}
		secrets := map[string][]byte{"config.json": data, "pair_code": code, "compose.yaml": connectorCompose}
		if settings.Mode == "local" {
			buf := make([]byte, 32)
			if _, e = rand.Read(buf); e != nil {
				return e
			}
			secrets["vector_key"] = []byte(hex.EncodeToString(buf))
			secrets["local.yaml"] = connectorLocal
		}
		// File-backed Compose secrets retain file permissions. Only the owning
		// account can traverse the 0700 parent, container uid 10001 must read mounts.
		for file, value := range secrets {
			if e = os.WriteFile(filepath.Join(dir, file), value, 0444); e != nil {
				return e
			}
		}
	}
	compose := []string{"compose", "-p", project, "-f", "compose.yaml"}
	if _, err := os.Stat(filepath.Join(dir, "local.yaml")); err == nil {
		compose = append(compose, "-f", "local.yaml")
	}
	run := func(parts ...string) error { return docker(dir, append(compose, parts...)...) }
	switch args[0] {
	case "prepare-model":
		data, e := os.ReadFile(filepath.Join(dir, "config.json"))
		var cfg struct{ Mode, Model string }
		if e != nil || json.Unmarshal(data, &cfg) != nil || cfg.Mode != "local" || !connectorModel.MatchString(cfg.Model) {
			return errors.New("invalid local model settings")
		}
		if err = run("stop", "connector", "models"); err != nil {
			return err
		}
		return run("run", "--rm", "--no-deps", "-T", "bootstrap", cfg.Model)
	case "status":
		return run("ps", "--all")
	case "rotate":
		if err = run("exec", "-T", "connector", "/usr/local/bin/connector", "rotate"); err != nil {
			return err
		}
		return run("restart", "connector")
	case "stop":
		return run("stop")
	case "setup", "start":
		if model != "" {
			if err = run("run", "--rm", "--no-deps", "-T", "bootstrap", model); err != nil {
				return errors.New("embedding model setup failed, retry with connector prepare-model before start")
			}
		}
		return run("up", "-d", "--wait", "--wait-timeout", "150")
	case "upgrade":
		return run("up", "-d", "--force-recreate", "--wait", "--wait-timeout", "150")
	}
	return errors.New("unknown connector operation")
}
