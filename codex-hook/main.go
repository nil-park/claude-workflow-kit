// Command codex-hook implements settings synchronization for Codex.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usage = "Usage: codex-hook settings-sync {pull|push} [--local PATH] [--tracked PATH]"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	if len(args) < 2 || args[0] != "settings-sync" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if args[1] == "-h" || args[1] == "--help" {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	if args[1] != "pull" && args[1] != "push" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	flags := flag.NewFlagSet("settings-sync", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	local := flags.String("local", "", "local settings path")
	tracked := flags.String("tracked", "", "tracked settings path")
	if err := flags.Parse(args[2:]); err == flag.ErrHelp {
		fmt.Fprintln(stdout, usage)
		return 0
	} else if err != nil || flags.NArg() != 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err := defaultPaths(local, tracked); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	source, destination := *local, *tracked
	pull := args[1] == "pull"
	if pull {
		source, destination = destination, source
	}
	if err := syncSettings(source, destination, pull); err != nil {
		fmt.Fprintln(stderr, "codex-hook settings-sync:", err)
		return 1
	}
	fmt.Fprintln(stdout, "{}")
	return 0
}

func defaultPaths(local, tracked *string) error {
	if *local != "" && *tracked != "" {
		return nil
	}
	dir := os.Getenv("CODEX_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".codex")
	}
	if *local == "" {
		*local = filepath.Join(dir, "config.toml")
	}
	if *tracked == "" {
		*tracked = filepath.Join(dir, "tracked.config.toml")
	}
	return nil
}
