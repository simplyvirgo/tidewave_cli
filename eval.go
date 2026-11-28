package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// By default eval wraps the user's code so the exit code reflects whether it
// raised. The code travels as data, the first element of `arguments`, and is
// evaluated on its own with Code.eval_string, so it is never spliced into
// Elixir source. It gets Tidewave's environment (IEx helpers imported) with
// file "tidewave_cli" and line 1, so frames and diagnostics read
// tidewave_cli:<line of the user's code>. Its binding is only `arguments`,
// the user's --args.
//
// The value is inspected inside Elixir with Tidewave's default inspect
// options, and the request uses project_eval's `json: true`, which returns
// {"result", "success", "stdout", "stderr"}. `success` comes from Tidewave's
// own try/catch around the evaluation.
const evalWrapper = `[tidewave_cli_code | tidewave_cli_args] = arguments
Code.eval_string(tidewave_cli_code, [arguments: tidewave_cli_args], %{__ENV__ | file: "tidewave_cli", line: 1})
|> elem(0)
|> then(fn :"do not show this result in output" -> nil; value -> Kernel.inspect(value, INSPECT_OPTS) end)`

// evalWrapperCode returns the wrapper with the inspect limit filled in:
// a positive integer, or "infinity", which also lifts the string limit.
func evalWrapperCode(limit string) string {
	opts := "charlists: :as_lists, limit: " + limit + ", pretty: true"
	if limit == "infinity" {
		opts = "charlists: :as_lists, limit: :infinity, printable_limit: :infinity, pretty: true"
	}
	return strings.Replace(evalWrapper, "INSPECT_OPTS", opts, 1)
}

func cmdEval(e env, args []string) int {
	fs, c := newFlagSet(e, "eval")
	argsJSON := fs.String("args", "", "a JSON `array` the code can read as the variable arguments")
	timeout := fs.Int("timeout", 0, "evaluation timeout in `ms` (server default 30000)")
	limit := fs.String("limit", "", "items shown per collection, `n` or infinity (default 50); only infinity also lifts the 4096-character string limit")
	plain := fs.Bool("plain", false, "send the code unwrapped and print Tidewave's raw output (exit 0 even when the code raises)")
	pos, code, ok := parseCommand(e, fs, args, 1)
	if !ok {
		return code
	}

	source, err := readInput(e, "code", pos[0])
	if err != nil {
		return usageError(e, fs, "%v", err)
	}
	var userArgs []any
	if flagGiven(fs, "args") {
		if userArgs, err = parseJSONArray("args", *argsJSON); err != nil {
			return usageError(e, fs, "%v", err)
		}
	}
	if *timeout < 0 || *timeout > maxTimeoutMS {
		return usageError(e, fs, "--timeout must be between 0 and %d milliseconds", maxTimeoutMS)
	}
	inspectLimit := "50"
	if flagGiven(fs, "limit") {
		if *plain {
			return usageError(e, fs, "--limit can't be combined with --plain (plain eval uses the app's inspect options)")
		}
		n, err := strconv.Atoi(*limit)
		if *limit != "infinity" && (err != nil || n <= 0) {
			return usageError(e, fs, "--limit must be a positive integer or infinity, got %q", *limit)
		}
		inspectLimit = *limit
		if *limit != "infinity" {
			inspectLimit = strconv.Itoa(n) // canonical, e.g. for +5 or 05
		}
	}

	var arguments map[string]any
	if *plain {
		arguments = map[string]any{"code": source}
		if userArgs != nil {
			arguments["arguments"] = userArgs
		}
	} else {
		arguments = map[string]any{
			"code":      evalWrapperCode(inspectLimit),
			"arguments": append([]any{source}, userArgs...),
			"json":      true,
		}
	}
	if *timeout > 0 {
		arguments["timeout"] = *timeout
	}

	result, err := CallToolResult(c.url(), "project_eval", arguments, evalHTTPTimeout(*timeout))
	if *plain || err != nil || result.IsError {
		return printToolResult(e, result, err)
	}
	return printWrappedEval(e, result.Text())
}

// wrappedEvalResult is project_eval's json: true response for the wrapper.
type wrappedEvalResult struct {
	Success bool
	Result  *string // nil when the value is IEx's hidden result
	Stdout  string
}

// parseWrappedEval accepts only an object with a boolean success, a string
// or null result and an optional string stdout. JSON null is rejected for
// success and stdout (Go would otherwise leave the zero value).
func parseWrappedEval(text string) (wrappedEvalResult, bool) {
	var fields map[string]json.RawMessage
	var r wrappedEvalResult
	if json.Unmarshal([]byte(text), &fields) != nil {
		return r, false
	}
	switch string(fields["success"]) {
	case "true":
		r.Success = true
	case "false":
	default:
		return r, false
	}
	rawResult, ok := fields["result"]
	if !ok {
		return r, false
	}
	if string(rawResult) != "null" {
		var s string
		if !isJSONString(rawResult) || json.Unmarshal(rawResult, &s) != nil {
			return r, false
		}
		r.Result = &s
	}
	if rawStdout, ok := fields["stdout"]; ok {
		if !isJSONString(rawStdout) || json.Unmarshal(rawStdout, &r.Stdout) != nil {
			return r, false
		}
	}
	if !r.Success && r.Result == nil {
		return r, false
	}
	return r, true
}

func isJSONString(raw json.RawMessage) bool {
	return len(raw) > 0 && raw[0] == '"'
}

// printWrappedEval prints a success in Tidewave's own text format. On failure
// the captured IO goes to stdout and the exception to stderr, exit 1.
func printWrappedEval(e env, text string) int {
	r, ok := parseWrappedEval(text)
	if !ok {
		fmt.Fprintf(e.stderr, "Error: unexpected response from project_eval; retry with --plain. The response was:\n%s\n", text)
		return 1
	}
	if !r.Success {
		fmt.Fprint(e.stdout, r.Stdout)
		fmt.Fprint(e.stderr, withNewline(*r.Result))
		return 1
	}
	switch {
	case r.Result == nil && r.Stdout == "":
	case r.Result == nil:
		fmt.Fprint(e.stdout, withNewline(r.Stdout))
	case r.Stdout == "":
		fmt.Fprint(e.stdout, withNewline(*r.Result))
	default:
		fmt.Fprintf(e.stdout, "IO:\n\n%s\n\nResult:\n\n%s", r.Stdout, withNewline(*r.Result))
	}
	return 0
}

func withNewline(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}
