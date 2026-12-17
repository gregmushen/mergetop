package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gregmushen/mergetop/internal/codex"
	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/demo"
	"github.com/gregmushen/mergetop/internal/ghauth"
	"github.com/gregmushen/mergetop/internal/github"
	"github.com/gregmushen/mergetop/internal/tui"
)

var version = "dev"

func buildVersion() string {
	if version == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}
	}
	return version
}

func live(credential func() (string, error)) tui.Source {
	return func() (tui.Fetcher, error) {
		value, err := credential()
		if err != nil || value == "" {
			return nil, errors.New("GitHub auth: could not read the CLI login. Run gh auth login --hostname github.com")
		}
		return github.NewClient(value), nil
	}
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, ghauth.Credential)) }

func run(args []string, out, errOut io.Writer, credential func() (string, error)) int {
	flags := flag.NewFlagSet("mergetop", flag.ContinueOnError)
	flags.SetOutput(errOut)
	// Select the usage output stream after parsing.
	flags.Usage = func() {}
	path := flags.String("config", "", "Read the config from `PATH`.")
	check := flags.Bool("check-config", false, "Validate the config offline.")
	repos := flags.Bool("repos", false, "List the unique configured repositories offline.")
	once := flags.Bool("once", false, "Print one report and exit.")
	verbose := flags.Bool("v", false, "With --once, list PRs opened or merged today.")
	synthetic := flags.Bool("demo", false, "Run offline with sample data.")
	showVersion := flags.Bool("version", false, "Print the build version.")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		writeUsage(out, flags)
		return 0
	} else if err != nil {
		writeUsage(errOut, flags)
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "mergetop takes no positional arguments")
		return 2
	}
	if *showVersion {
		fmt.Fprintln(out, "mergetop", buildVersion())
		return 0
	}
	var cfg config.Config
	var usage codex.Source
	source := live(credential)
	if *synthetic && !*check && !*repos {
		cfg.Location = time.Local
		cfg.RefreshInterval = 30 * time.Second
		cfg.StaleAfter = 3 * cfg.RefreshInterval
		cfg.Projects, _ = demo.Data(time.Now(), cfg.Location)
		f := &demo.Fetcher{Now: time.Now, Location: cfg.Location}
		source = func() (tui.Fetcher, error) { return f, nil }
		usage = demo.CodexUsage
	} else {
		var err error
		if *path == "" {
			*path, err = config.DefaultPath()
			if err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}
		}
		cfg, err = config.Load(*path)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		if cfg.Codex != nil {
			usage = func(now time.Time, loc *time.Location) codex.Usage {
				return codex.Read(cfg.Codex.SessionsDir, now, loc)
			}
		}
	}
	if *check {
		fmt.Fprintf(out, "config ok: %d projects, %d repositories\n", len(cfg.Projects), len(cfg.AllRepos()))
		return 0
	}
	if *repos {
		for _, r := range cfg.AllRepos() {
			fmt.Fprintln(out, r)
		}
		return 0
	}
	if *once {
		return report(out, cfg, source, usage, time.Now(), *verbose)
	}
	_, err := tea.NewProgram(tui.New(cfg, time.Now, source, usage), tea.WithAltScreen(), tea.WithOutput(out)).Run()
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	return 0
}
