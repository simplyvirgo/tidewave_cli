package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// conn holds connection flags. Values left empty fall back to env vars and
// defaults in resolveServerURL.
type conn struct {
	host, port, path string
}

func (c *conn) register(fs *flag.FlagSet, defaults conn) {
	fs.StringVar(&c.host, "host", defaults.host, "server host")
	fs.StringVar(&c.port, "port", defaults.port, "server port")
	fs.StringVar(&c.path, "path", defaults.path, "MCP endpoint path")
}

func (c conn) url() string { return resolveServerURL(c.host, c.port, c.path) }

// env is what every command runs with.
type env struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	global         conn // connection flags given before the subcommand
}

type command struct {
	name    string
	args    string // positional args, for usage text
	summary string
	details string // examples and notes for --help (help.go)
	run     func(e env, args []string) int
}

// commands is set in init to avoid an initialization cycle
// (command funcs look themselves up for usage text).
var commands []command

func init() {
	commands = []command{
		{"eval", "<code>", "Evaluate Elixir code in the running application", evalHelp, cmdEval},
		{"logs", "", "Fetch recent application logs", logsHelp, cmdLogs},
		{"source", "<reference>", "Find the source location of a module, function, or dependency", sourceHelp, cmdSource},
		{"docs", "<reference>", "Look up documentation for a module, function, or callback", docsHelp, cmdDocs},
		{"sql", "<query>", "Execute a SQL query via Ecto", sqlHelp, cmdSQL},
		{"schemas", "", "List Ecto schemas in the application (runs eval)", schemasHelp, cmdSchemas},
		{"ash", "", "List Ash domains and their resources (runs eval)", ashHelp, cmdAsh},
		{"tools", "", "List the tools the Tidewave server provides", toolsHelp, cmdTools},
		{"call", "<tool>", "Call any Tidewave tool with JSON arguments", callHelp, cmdCall},
	}
}

func findCommand(name string) *command {
	for i := range commands {
		if commands[i].name == name {
			return &commands[i]
		}
	}
	return nil
}

func newFlagSet(e env, name string) (*flag.FlagSet, *conn) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	// parseCommand prints parse errors itself, with an "Error:" prefix.
	fs.SetOutput(io.Discard)
	// parseCommand prints usage itself: to stdout for --help, stderr otherwise.
	fs.Usage = func() {}
	c := &conn{}
	c.register(fs, e.global)
	return fs, c
}

func usageLine(cmd *command) string {
	usage := "tidewave_cli " + cmd.name + " [flags]"
	if cmd.args != "" {
		usage += " " + cmd.args
	}
	return usage
}

// printCommandUsage prints a command's full help: its own flags first, then
// the connection flags on one line, then examples and notes.
func printCommandUsage(w io.Writer, fs *flag.FlagSet) {
	cmd := findCommand(fs.Name())
	fmt.Fprintf(w, "Usage: %s\n\n%s.\n\n", usageLine(cmd), cmd.summary)

	type row struct{ left, usage string }
	var rows []row
	width := 0
	fs.VisitAll(func(f *flag.Flag) {
		switch f.Name {
		case "host", "port", "path":
			return
		}
		name, usage := flag.UnquoteUsage(f)
		left := "--" + f.Name
		if name != "" {
			left += " " + name
		}
		switch f.DefValue {
		case "", "0", "false":
		default:
			usage += " (default " + f.DefValue + ")"
		}
		rows = append(rows, row{left, usage})
		width = max(width, len(left))
	})
	if len(rows) > 0 {
		fmt.Fprintln(w, "Flags:")
		for _, r := range rows {
			fmt.Fprintf(w, "  %-*s  %s\n", width, r.left, r.usage)
		}
	}
	fmt.Fprintln(w, connectionLine)
	if cmd.details != "" {
		fmt.Fprintf(w, "\n%s", cmd.details)
	}
}

// printShortUsage follows a usage error.
func printShortUsage(w io.Writer, cmd *command) {
	fmt.Fprintf(w, "Usage: %s\nRun 'tidewave_cli %s --help' for flags and examples.\n", usageLine(cmd), cmd.name)
}

// parseArgs parses flags anywhere on the command line (the standard flag
// package stops at the first positional argument) and returns positionals.
// Everything after a literal "--" is treated as positional.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positionals []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if endedWithTerminator(fs, args[:len(args)-len(rest)]) {
			return append(positionals, rest...), nil
		}
		if len(rest) == 0 {
			return positionals, nil
		}
		positionals = append(positionals, rest[0])
		args = rest[1:]
	}
}

// endedWithTerminator reports whether the flag package stopped parsing
// consumed at a "--" terminator, as opposed to a "--" that was a flag's value
// (e.g. --path --).
func endedWithTerminator(fs *flag.FlagSet, consumed []string) bool {
	for i := 0; i < len(consumed); i++ {
		a := consumed[i]
		if a == "--" {
			return i == len(consumed)-1
		}
		name, _, hasValue := strings.Cut(trimFlagDashes(a), "=")
		if hasValue {
			continue
		}
		if f := fs.Lookup(name); f != nil {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
				continue
			}
			i++ // skip the flag's value
		}
	}
	return false
}

// decodeJSONStrict decodes exactly one JSON value, keeping numbers exact
// (json.Number) so large integers survive re-encoding.
func decodeJSONStrict(value string, v any) error {
	dec := json.NewDecoder(strings.NewReader(value))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(&json.RawMessage{}); err != io.EOF {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

// parseCommand parses args and checks the positional count.
func parseCommand(e env, fs *flag.FlagSet, args []string, wantPositional int) ([]string, int, bool) {
	positionals, err := parseArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		printCommandUsage(e.stdout, fs)
		return nil, 0, false
	}
	cmd := findCommand(fs.Name())
	if err != nil {
		fmt.Fprintf(e.stderr, "Error: %v\n", err)
		printShortUsage(e.stderr, cmd)
		return nil, 2, false
	}
	if len(positionals) != wantPositional {
		if len(positionals) > wantPositional {
			fmt.Fprintf(e.stderr, "Error: unexpected argument %q (quote code and queries as a single argument)\n", positionals[wantPositional])
		} else {
			fmt.Fprintf(e.stderr, "Error: missing %s\n", cmd.args)
		}
		printShortUsage(e.stderr, cmd)
		return nil, 2, false
	}
	return positionals, 0, true
}

// usageError reports an invalid flag value or argument, followed by the
// short usage, and returns exit code 2.
func usageError(e env, fs *flag.FlagSet, format string, a ...any) int {
	fmt.Fprintf(e.stderr, "Error: "+format+"\n", a...)
	printShortUsage(e.stderr, findCommand(fs.Name()))
	return 2
}

// maxStdinBytes bounds input read with "-".
const maxStdinBytes = 1 << 20 // 1 MB

// readInput returns value, or stdin when value is "-". It rejects empty or
// whitespace-only input and invalid UTF-8, so nothing is sent for them.
func readInput(e env, what, value string) (string, error) {
	source := what
	if value == "-" {
		data, err := io.ReadAll(io.LimitReader(e.stdin, maxStdinBytes+1))
		if err != nil {
			return "", fmt.Errorf("reading stdin: %v", err)
		}
		if len(data) > maxStdinBytes {
			return "", errors.New("stdin input is larger than the 1 MB limit")
		}
		value = string(data)
		source = what + " on stdin"
	}
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("%s is not valid UTF-8", source)
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%s is empty", source)
	}
	return value, nil
}

// flagGiven reports whether the flag was set on the command line, so an
// explicitly empty value is validated rather than treated as omitted.
func flagGiven(fs *flag.FlagSet, name string) bool {
	given := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			given = true
		}
	})
	return given
}

// trimFlagDashes strips the one or two leading dashes the flag package accepts.
func trimFlagDashes(a string) string {
	if strings.HasPrefix(a, "--") {
		return a[2:]
	}
	return strings.TrimPrefix(a, "-")
}

// maxTimeoutMS bounds --timeout values (one day) so they can't overflow.
const maxTimeoutMS = 24 * 60 * 60 * 1000

func parseJSONArray(flagName, value string) ([]any, error) {
	if strings.TrimSpace(value) == "" {
		return nil, fmt.Errorf("invalid JSON array for --%s: empty value", flagName)
	}
	var parsed []any
	if err := decodeJSONStrict(value, &parsed); err != nil {
		return nil, fmt.Errorf("invalid JSON array for --%s: %v", flagName, err)
	}
	if parsed == nil {
		return nil, fmt.Errorf("invalid JSON array for --%s: got null", flagName)
	}
	return parsed, nil
}

// printToolResult prints a tool's text output and returns the exit code.
func printToolResult(e env, result *ToolResult, err error) int {
	if err != nil {
		fmt.Fprintf(e.stderr, "Error: %v\n", err)
		return 1
	}
	text := result.Text()
	if result.IsError {
		fmt.Fprintln(e.stderr, text)
		return 1
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	fmt.Fprint(e.stdout, text)
	return 0
}

func runTool(e env, c *conn, tool string, arguments map[string]any, timeout time.Duration) int {
	result, err := CallToolResult(c.url(), tool, arguments, timeout)
	return printToolResult(e, result, err)
}

// evalHTTPTimeout gives the server time to finish an eval before the client
// gives up: the eval timeout plus a margin, never below the default.
func evalHTTPTimeout(evalTimeoutMS int) time.Duration {
	t := time.Duration(evalTimeoutMS)*time.Millisecond + 15*time.Second
	if t < defaultHTTPTimeout {
		return defaultHTTPTimeout
	}
	return t
}

func cmdLogs(e env, args []string) int {
	fs, c := newFlagSet(e, "logs")
	tail := fs.Int("tail", 20, "return the last `n` log entries")
	grep := fs.String("grep", "", "only entries matching this case-insensitive `regex`")
	level := fs.String("level", "", "only entries at this `level`: emergency, alert, critical, error, warning, notice, info, debug")
	if _, code, ok := parseCommand(e, fs, args, 0); !ok {
		return code
	}

	arguments := map[string]any{"tail": *tail}
	if *grep != "" {
		arguments["grep"] = *grep
	}
	if *level != "" {
		arguments["level"] = *level
	}
	return runTool(e, c, "get_logs", arguments, defaultHTTPTimeout)
}

func cmdSource(e env, args []string) int {
	fs, c := newFlagSet(e, "source")
	pos, code, ok := parseCommand(e, fs, args, 1)
	if !ok {
		return code
	}
	return runTool(e, c, "get_source_location", map[string]any{"reference": pos[0]}, defaultHTTPTimeout)
}

func cmdDocs(e env, args []string) int {
	fs, c := newFlagSet(e, "docs")
	pos, code, ok := parseCommand(e, fs, args, 1)
	if !ok {
		return code
	}
	return runTool(e, c, "get_docs", map[string]any{"reference": pos[0]}, defaultHTTPTimeout)
}

func cmdSQL(e env, args []string) int {
	fs, c := newFlagSet(e, "sql")
	argsJSON := fs.String("args", "", "query parameters as a JSON `array`, for $1, $2... (PostgreSQL) or ? (MySQL)")
	repo := fs.String("repo", "", "Ecto repo `module` (default: the first configured repo)")
	pos, code, ok := parseCommand(e, fs, args, 1)
	if !ok {
		return code
	}

	query, err := readInput(e, "query", pos[0])
	if err != nil {
		return usageError(e, fs, "%v", err)
	}
	arguments := map[string]any{"query": query}
	if flagGiven(fs, "args") {
		parsed, err := parseJSONArray("args", *argsJSON)
		if err != nil {
			return usageError(e, fs, "%v", err)
		}
		arguments["arguments"] = parsed
	}
	if *repo != "" {
		arguments["repo"] = *repo
	}
	return runTool(e, c, "execute_sql_query", arguments, defaultHTTPTimeout)
}

func cmdSchemas(e env, args []string) int {
	fs, c := newFlagSet(e, "schemas")
	if _, code, ok := parseCommand(e, fs, args, 0); !ok {
		return code
	}
	return runSnippet(e, c, schemasSnippet)
}

func cmdAsh(e env, args []string) int {
	fs, c := newFlagSet(e, "ash")
	if _, code, ok := parseCommand(e, fs, args, 0); !ok {
		return code
	}
	return runSnippet(e, c, ashSnippet)
}

func cmdTools(e env, args []string) int {
	fs, c := newFlagSet(e, "tools")
	asJSON := fs.Bool("json", false, "print the full tools/list result as JSON, with descriptions")
	if _, code, ok := parseCommand(e, fs, args, 0); !ok {
		return code
	}

	raw, err := Request(c.url(), "tools/list", map[string]any{}, defaultHTTPTimeout)
	if err != nil {
		fmt.Fprintf(e.stderr, "Error: %v\n", err)
		return 1
	}
	if *asJSON {
		return printJSON(e, raw)
	}

	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties map[string]struct {
					Type json.RawMessage `json:"type"`
				} `json:"properties"`
				Required []string `json:"required"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		fmt.Fprintf(e.stderr, "Error: decoding tools/list: %v\n", err)
		return 1
	}
	for _, t := range list.Tools {
		required := map[string]bool{}
		for _, r := range t.InputSchema.Required {
			required[r] = true
		}
		names := make([]string, 0, len(t.InputSchema.Properties))
		for name := range t.InputSchema.Properties {
			names = append(names, name)
		}
		sort.Slice(names, func(i, j int) bool {
			if required[names[i]] != required[names[j]] {
				return required[names[i]]
			}
			return names[i] < names[j]
		})
		params := make([]string, 0, len(names))
		for _, name := range names {
			p := name
			if typ := schemaType(t.InputSchema.Properties[name].Type); typ != "" {
				p += ": " + typ
			}
			if !required[name] {
				p += "?"
			}
			params = append(params, p)
		}
		fmt.Fprintf(e.stdout, "%s(%s)\n", t.Name, strings.Join(params, ", "))
	}
	return 0
}

func cmdCall(e env, args []string) int {
	fs, c := newFlagSet(e, "call")
	argsJSON := fs.String("json", "{}", "tool arguments as a JSON `object`, or - to read it from stdin")
	raw := fs.Bool("raw", false, "print the full MCP result as JSON, including non-text content")
	timeout := fs.Int("timeout", int(defaultHTTPTimeout/time.Millisecond), "how long to wait for the server, in `ms`")
	pos, code, ok := parseCommand(e, fs, args, 1)
	if !ok {
		return code
	}

	input := *argsJSON
	if input == "-" {
		var err error
		if input, err = readInput(e, "--json", "-"); err != nil {
			return usageError(e, fs, "%v", err)
		}
	}
	var arguments map[string]any
	if err := decodeJSONStrict(input, &arguments); err != nil || arguments == nil {
		return usageError(e, fs, "--json must be a JSON object, e.g. '{\"code\": \"1 + 1\"}'")
	}
	if *timeout <= 0 || *timeout > maxTimeoutMS {
		return usageError(e, fs, "--timeout must be between 1 and %d milliseconds", maxTimeoutMS)
	}

	result, err := CallToolResult(c.url(), pos[0], arguments, time.Duration(*timeout)*time.Millisecond)
	if err != nil || !*raw {
		return printToolResult(e, result, err)
	}
	if code := printJSON(e, result.Raw); code != 0 {
		return code
	}
	if result.IsError {
		return 1
	}
	return 0
}

// schemaType renders a JSON Schema "type", which is a string or an array of
// strings (e.g. ["string", "null"]).
func schemaType(raw json.RawMessage) string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return strings.Join(many, "|")
	}
	return ""
}

func printJSON(e env, raw json.RawMessage) int {
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		fmt.Fprintf(e.stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintln(e.stdout, out.String())
	return 0
}
