package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/gregmushen/mergetop/internal/config"
	"github.com/gregmushen/mergetop/internal/tui"
)

func writeUsage(out io.Writer, flags *flag.FlagSet) {
	fmt.Fprint(out, `mergetop shows GitHub pull request throughput for groups of repositories.

Usage:
  mergetop [--config PATH] [--once [-v] | --repos | --check-config]
  mergetop --demo [--once [-v]]
  mergetop --help | --version

Flags:
  -h, --help      Show this help.
`)
	flags.VisitAll(func(f *flag.Flag) {
		name := "--" + f.Name
		if len(f.Name) == 1 {
			name = "-" + f.Name
		}
		arg, description := flag.UnquoteUsage(f)
		if arg != "" {
			name += " " + arg
		}
		fmt.Fprintf(out, "  %-16s%s\n", name, description)
	})
	if path, err := config.DefaultPath(); err == nil {
		fmt.Fprintf(out, "\nDefault config: %s\n", path)
	} else {
		fmt.Fprintf(out, "\nDefault config unavailable: %s\n", err)
	}
	fmt.Fprintf(out, "Example config: %s\n", config.ExampleURL)
	fmt.Fprint(out, `
Getting started:
  Try mergetop --demo.
  Copy config.example.yaml to the config path above and edit the repositories.
  Run mergetop after signing in with gh auth login --hostname github.com.

Optional queue: https://github.com/gregmushen/mergetop#optional-queue
Queue format: https://github.com/gregmushen/mergetop/blob/main/docs/queue-format.md
`)
	fmt.Fprintln(out, tui.CodexHelp)
	fmt.Fprint(out, "\nDashboard keys:\n")
	fmt.Fprintln(out, tui.KeyHelp)
}
