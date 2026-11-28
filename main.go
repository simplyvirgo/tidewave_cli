package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

var version = "0.3.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	e := env{stdin: stdin, stdout: stdout, stderr: stderr}

	// Connection flags may also come before the subcommand.
	args, err := parseGlobalFlags(args, &e.global)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 2
	}

	// "help <command>" is the same as "<command> --help"; an unknown
	// command then gets the unknown-command error below.
	if len(args) == 2 && args[0] == "help" {
		args = []string{args[1], "--help"}
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printUsage(stdout)
		return 0
	}
	if args[0] == "--version" || args[0] == "-v" {
		fmt.Fprintln(stdout, version)
		return 0
	}

	cmd := findCommand(args[0])
	if cmd == nil {
		fmt.Fprintf(stderr, "unknown command: %s\n", args[0])
		if hint, ok := removedCommands[args[0]]; ok {
			fmt.Fprintln(stderr, hint)
		}
		fmt.Fprintln(stderr, "Run `tidewave_cli --help` for the list of commands.")
		return 2
	}
	return cmd.run(e, args[1:])
}

// removedCommands explains commands dropped when Tidewave removed their tools.
var removedCommands = map[string]string{
	"search": "Tidewave removed Hex docs search (search_package_docs) in v0.6.0. Search https://hexdocs.pm or use the Hex CLI instead.",
}

// parseGlobalFlags consumes --host/--port/--path flags that appear before the
// subcommand and returns the remaining arguments.
func parseGlobalFlags(args []string, c *conn) ([]string, error) {
	for len(args) > 0 {
		if !strings.HasPrefix(args[0], "-") {
			return args, nil
		}
		name, value, hasValue := strings.Cut(trimFlagDashes(args[0]), "=")
		var target *string
		switch name {
		case "host":
			target = &c.host
		case "port":
			target = &c.port
		case "path":
			target = &c.path
		default:
			return args, nil
		}
		if !hasValue {
			if len(args) < 2 {
				return nil, fmt.Errorf("flag --%s needs a value", name)
			}
			value = args[1]
			args = args[1:]
		}
		*target = value
		args = args[1:]
	}
	return args, nil
}

func printUsage(w io.Writer) {
	var b strings.Builder
	b.WriteString(`tidewave_cli - command line client for Tidewave, the MCP server inside a running Phoenix app

Usage:
  tidewave_cli [connection flags] <command> [flags] [args]

Commands:
`)
	for _, c := range commands {
		fmt.Fprintf(&b, "  %-9s %s\n", c.name, c.summary)
	}
	b.WriteString(`
Connection flags (before or after the command):
  --host     server host (env TIDEWAVE_HOST, default localhost)
  --port     server port (env TIDEWAVE_PORT, default 4000)
  --path     MCP endpoint path (env TIDEWAVE_PATH, default /tidewave/mcp)

Examples:
  export TIDEWAVE_PORT=4001
  tidewave_cli eval 'Enum.sum(arguments)' --args '[1, 2, 3]'
  tidewave_cli source MyApp.Accounts.get_user/1
  tidewave_cli sql 'SELECT id::text, email FROM users LIMIT 5'
  tidewave_cli logs --level error --tail 50

Exit codes: 0 success, 1 tool/server/connection error (eval: the code raised), 2 usage error.

Run 'tidewave_cli <command> --help' for a command's flags, examples and notes.

  -h, --help       show this help
  -v, --version    show the version
`)
	fmt.Fprint(w, b.String())
}
