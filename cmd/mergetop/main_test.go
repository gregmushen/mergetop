package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflineModes(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("PATH", t.TempDir())
	credential := func() (string, error) {
		t.Fatal("offline command attempted GitHub login")
		return "", nil
	}
	var stdout, stderr bytes.Buffer
	runArgs := func(args ...string) int {
		stdout.Reset()
		stderr.Reset()
		return run(args, &stdout, &stderr, credential)
	}
	missing := func(path string) {
		t.Helper()
		for _, want := range []string{path, "config.example.yaml", "mergetop --demo"} {
			if !strings.Contains(stderr.String(), want) {
				t.Fatalf("expected %q in %q", want, stderr.String())
			}
		}
	}
	const minimal = `# Replace example-org/widgets with your GitHub repository.
# timezone: UTC  # Omit to use your system timezone.
projects:
  Example:
    repositories:
      - example-org/widgets`
	if runArgs("--once") == 0 || stdout.Len() != 0 {
		t.Fatal(stdout.String(), stderr.String())
	}
	missing(filepath.Join(xdg, "mergetop", "config.yaml"))
	if !strings.Contains(stderr.String(), "\n\n"+minimal+"\n\n") {
		t.Fatalf("expected a six-line config in %q", stderr.String())
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	if runArgs() == 0 {
		t.Fatal("missing home config accepted")
	}
	missing(filepath.Join(home, ".config", "mergetop", "config.yaml"))
	explicit := filepath.Join(home, "explicit.yaml")
	if runArgs("--config", explicit, "--check-config") == 0 {
		t.Fatal("missing explicit config accepted")
	}
	missing(explicit)
	if runArgs("--config", explicit, "--demo", "--once", "-v") != 0 ||
		!strings.Contains(stdout.String(), "[Platform]") || strings.Contains(stdout.String(), "Queue") ||
		!strings.Contains(stdout.String(), "Codex tokens today 12800") {
		t.Fatal(stdout.String(), stderr.String())
	}
	if err := os.WriteFile(explicit, []byte(minimal), 0600); err != nil {
		t.Fatal(err)
	}
	if runArgs("--config", explicit, "--check-config") != 0 || stdout.String() != "config ok: 1 projects, 1 repositories\n" {
		t.Fatal(stdout.String(), stderr.String())
	}
	const sample = "../../config.example.yaml"
	if runArgs("--config", sample, "--check-config") != 0 || stdout.String() != "config ok: 2 projects, 3 repositories\n" {
		t.Fatal(stdout.String(), stderr.String())
	}
	if runArgs("--config", sample, "--repos") != 0 || stdout.String() != "example-org/widgets\nexample-org/gateway\nexample-org/desktop\n" {
		t.Fatal(stdout.String(), stderr.String())
	}
	if runArgs("--version") != 0 || stdout.String() != "mergetop dev\n" {
		t.Fatal(stdout.String(), stderr.String())
	}
}

func TestOnceCodexOptIn(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	path := filepath.Join(dir, "config.yaml")
	for _, tc := range []struct {
		config string
		want   bool
	}{
		{"", false},
		{"codex: {}\n", true},
	} {
		if err := os.WriteFile(path, []byte(tc.config+"projects: {Example: {repositories: [org/repo]}}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		status := run([]string{"--config", path, "--once"}, &out, &stderr, func() (string, error) { return "", nil })
		if status != 1 || stderr.Len() != 0 ||
			strings.Contains(out.String(), "Codex usage unavailable: cannot open sessions directory") != tc.want {
			t.Fatal(status, out.String(), stderr.String())
		}
	}
}

func TestHelpGolden(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	credential := func() (string, error) {
		t.Fatal("help attempted GitHub login")
		return "", nil
	}
	golden, err := os.ReadFile("testdata/help.txt")
	if err != nil {
		t.Fatal(err)
	}
	homePath := filepath.Join(home, ".config", "mergetop", "config.yaml")
	for _, tc := range []struct {
		name, xdg, path string
	}{
		{"xdg", xdg, filepath.Join(xdg, "mergetop", "config.yaml")},
		{"home", "", homePath},
		{"relative xdg", "relative", homePath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", tc.xdg)
			want := strings.ReplaceAll(string(golden), "{{CONFIG_PATH}}", tc.path)
			for _, arg := range []string{"--help", "-h"} {
				var stdout, stderr bytes.Buffer
				exit := run([]string{arg}, &stdout, &stderr, credential)
				if exit != 0 || stderr.Len() != 0 || stdout.String() != want {
					t.Fatalf("%s returned %d with stderr %q\ngot:\n%s\nwant:\n%s", arg, exit, stderr.String(), stdout.String(), want)
				}
			}
		})
	}
}
