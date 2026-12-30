package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConnectorNoDockerForHelp(t *testing.T) {
	var out bytes.Buffer
	if err := Run([]string{"connector", "--help"}, strings.NewReader(""), &out, &out); err != nil || !strings.Contains(out.String(), "--pair-code-file") {
		t.Fatal(err)
	}
	if err := connectorCommand([]string{"start", "--name", "../other"}, &out, &out); err == nil {
		t.Fatal("invalid name")
	}
	if bytes.Contains(connectorCompose, []byte("docker.sock")) || bytes.Contains(connectorCompose, []byte("qdrant")) || !bytes.Contains(connectorLocal, []byte("internal: true")) {
		t.Fatal("unsafe runtime boundary")
	}
}

func TestConnectorInstaller(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("PATH", dir)
	log := filepath.Join(dir, "calls")
	t.Setenv("CALLS", log)
	write := func(name, value string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("docker", "#!/bin/sh\necho \"$*\" >> \"$CALLS\"\n")
	var output bytes.Buffer
	token := write("token", "provider-demo")
	pair := write("code", "icp_"+strings.Repeat("1", 64))
	cfg := write("cfg", `{"Mode":"local","Model":"fixture:v1"}`)
	args := []string{"setup", "--config", cfg, "--pair-code-file", pair, "--git-token-file", token, "--name", "sample"}
	if err := connectorCommand(args, &output, &output); err != nil {
		t.Fatal(err)
	}
	if err := connectorCommand(args, &output, &output); err == nil {
		t.Fatal("overwrote installation")
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	trace := string(calls)
	prepare := strings.Index(trace, "bootstrap fixture:v1")
	if prepare < 0 || strings.Index(trace, "up -d --wait") < prepare || strings.Contains(trace, "icp_") || strings.Contains(trace, "provider-demo") {
		t.Fatal(trace)
	}
	root, _ := os.UserConfigDir()
	install := filepath.Join(root, "Inkspect", "connectors", "sample")
	folder, err := os.Stat(install)
	if err != nil || folder.Mode().Perm()&0077 != 0 {
		t.Fatal("installation permissions")
	}
	key, err := os.ReadFile(filepath.Join(install, "vector_key"))
	if err != nil || len(key) != 64 {
		t.Fatal("vector credential")
	}
}
