package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// Integration tests run against a live Tidewave server (see docs/TESTING.md).
// They are skipped when the server is unreachable, unless
// TIDEWAVE_REQUIRE_SERVER=1 is set, in which case they fail.

var (
	testServerURL  string
	serverOnce     sync.Once
	serverReachErr error
)

func requireServer(t *testing.T) {
	t.Helper()
	serverOnce.Do(func() {
		testServerURL = resolveServerURL("", "", "")
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Post(testServerURL, "application/json",
			strings.NewReader(`{"jsonrpc":"2.0","id":0,"method":"tools/list","params":{}}`))
		if err != nil {
			serverReachErr = err
			return
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			serverReachErr = fmt.Errorf("tools/list returned HTTP %d", resp.StatusCode)
		}
	})
	if serverReachErr != nil {
		msg := fmt.Sprintf("Tidewave server not usable at %s: %v (start a Phoenix app with Tidewave, or set TIDEWAVE_PORT)", testServerURL, serverReachErr)
		if os.Getenv("TIDEWAVE_REQUIRE_SERVER") == "1" {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
}

// runLive runs the CLI against the live server and captures its output.
func runLive(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	requireServer(t)
	var out, errOut bytes.Buffer
	code = run(args, noStdin, &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestEval(t *testing.T) {
	requireServer(t)
	tests := []struct {
		name     string
		args     map[string]any
		contains string
		isError  bool
	}{
		{
			name:     "basic arithmetic",
			args:     map[string]any{"code": "1 + 1"},
			contains: "2",
		},
		{
			name:     "with arguments",
			args:     map[string]any{"code": "Enum.sum(arguments)", "arguments": []any{1, 2, 3}},
			contains: "6",
		},
		{
			name:     "with timeout",
			args:     map[string]any{"code": "Process.sleep(100); :ok", "timeout": 5000},
			contains: ":ok",
		},
		{
			name:     "raise returns stacktrace",
			args:     map[string]any{"code": `raise "boom"`},
			contains: "RuntimeError",
		},
		{
			name:     "string output",
			args:     map[string]any{"code": `"hello world"`},
			contains: "hello world",
		},
		{
			name:     "server-side timeout is a tool error",
			args:     map[string]any{"code": "Process.sleep(1000)", "timeout": 50},
			contains: "timed out",
			isError:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, isError, err := CallTool(testServerURL, "project_eval", tt.args)
			if err != nil {
				t.Fatalf("CallTool error: %v", err)
			}
			if isError != tt.isError {
				t.Errorf("isError = %v, want %v (result: %s)", isError, tt.isError, result)
			}
			if tt.contains != "" && !strings.Contains(result, tt.contains) {
				t.Errorf("result %q does not contain %q", result, tt.contains)
			}
		})
	}
}

func TestEvalCommandFlagsAfterCode(t *testing.T) {
	stdout, stderr, code := runLive(t, "eval", "Enum.sum(arguments)", "--args", "[1,2,3]")
	if code != 0 || strings.TrimSpace(stdout) != "6" {
		t.Errorf("code=%d stdout=%q stderr=%q, want 6", code, stdout, stderr)
	}
}

func TestWrappedEval(t *testing.T) {
	tests := []struct {
		name             string
		args             []string
		stdin            string
		wantCode         int
		wantOut, wantErr string // substrings
		exactOut         string
	}{
		{name: "raise", args: []string{"eval", "x = 1\ny = 2\nraise \"boom\""}, wantCode: 1, wantErr: "tidewave_cli:3"},
		{name: "compile error", args: []string{"eval", "foo + 1"}, wantCode: 1, wantOut: `undefined variable "foo"`, wantErr: "CompileError"},
		{name: "exception-looking string", args: []string{"eval", `"** (RuntimeError) fake"`}, exactOut: "\"** (RuntimeError) fake\"\n"},
		{name: "stdin heredoc", args: []string{"eval", "-"}, stdin: "x = 2\ny = 3\nx * y\n", exactOut: "6\n"},
		{name: "invalid code never runs", args: []string{"eval", `1); IO.puts("ran"); (2`}, wantCode: 1, wantErr: "SyntaxError", exactOut: ""},
		{name: "binding is only arguments", args: []string{"eval", "binding()", "--args", "[1]"}, exactOut: "[arguments: [1]]\n"},
		{name: "hidden result", args: []string{"eval", "IO.puts(File.cwd!()); IEx.dont_display_result()"}, wantOut: "/"},
		{name: "IO and result", args: []string{"eval", `IO.puts("hi"); 3`}, exactOut: "IO:\n\nhi\n\n\nResult:\n\n3\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireServer(t)
			var out, errOut bytes.Buffer
			code := run(tt.args, strings.NewReader(tt.stdin), &out, &errOut)
			if code != tt.wantCode || !strings.Contains(out.String(), tt.wantOut) || !strings.Contains(errOut.String(), tt.wantErr) {
				t.Errorf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
			}
			if tt.exactOut != "" || tt.name == "invalid code never runs" {
				if out.String() != tt.exactOut {
					t.Errorf("stdout = %q, want %q", out.String(), tt.exactOut)
				}
			}
			if tt.name == "raise" && strings.Count(errOut.String(), "\n") < 3 {
				t.Errorf("stacktrace not multi-line: %q", errOut.String())
			}
		})
	}
}

func TestEvalLimit(t *testing.T) {
	stdout, stderr, code := runLive(t, "eval", "Enum.to_list(1..200)")
	if code != 0 || strings.Count(stdout, ",") != 50 {
		t.Errorf("default limit: code=%d commas=%d stderr=%q", code, strings.Count(stdout, ","), stderr)
	}
	stdout, _, _ = runLive(t, "eval", "Enum.to_list(1..200)", "--limit", "infinity")
	if strings.Count(stdout, ",") != 199 || strings.Contains(stdout, "...") {
		t.Errorf("--limit infinity: commas=%d", strings.Count(stdout, ","))
	}
	stdout, _, _ = runLive(t, "eval", `String.duplicate("a", 5000)`)
	if !strings.Contains(stdout, `<> ...`) {
		t.Errorf("default string limit not applied: %d bytes", len(stdout))
	}
	stdout, _, _ = runLive(t, "eval", `String.duplicate("a", 5000)`, "--limit", "infinity")
	if stdout != `"`+strings.Repeat("a", 5000)+"\"\n" {
		t.Errorf("--limit infinity string: %d bytes", len(stdout))
	}
}

func TestEvalPlainMatchesTidewave(t *testing.T) {
	requireServer(t)
	for _, code := range []string{"1 + 1", `raise "x"`, `IO.puts("hi"); :ok`} {
		want, _, err := CallTool(testServerURL, "project_eval", map[string]any{"code": code})
		if err != nil {
			t.Fatal(err)
		}
		stdout, _, exit := runLive(t, "eval", "--plain", code)
		if exit != 0 || stdout != withNewline(want) {
			t.Errorf("%s: exit=%d stdout=%q, want %q", code, exit, stdout, want)
		}
	}
}

func TestSQLStdin(t *testing.T) {
	requireServer(t)
	var out, errOut bytes.Buffer
	code := run([]string{"sql", "-"}, strings.NewReader("SELECT 41 + 1 AS answer\n"), &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "42") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}

func TestLogs(t *testing.T) {
	requireServer(t)
	// Generate a log entry first
	CallTool(testServerURL, "project_eval", map[string]any{
		"code": `require Logger; Logger.info("tidewave_cli_test_marker")`,
	})

	tests := []struct {
		name string
		args map[string]any
	}{
		{
			name: "default tail",
			args: map[string]any{"tail": 5},
		},
		{
			name: "with grep",
			args: map[string]any{"tail": 50, "grep": "tidewave_cli_test_marker"},
		},
		{
			name: "with level",
			args: map[string]any{"tail": 10, "level": "info"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, isError, err := CallTool(testServerURL, "get_logs", tt.args)
			if err != nil {
				t.Fatalf("CallTool error: %v", err)
			}
			if isError {
				t.Errorf("unexpected tool error: %s", result)
			}
		})
	}
}

func TestSourceLocation(t *testing.T) {
	requireServer(t)

	t.Run("dependency module", func(t *testing.T) {
		// Tidewave itself is always a dependency of the app under test.
		result, isError, err := CallTool(testServerURL, "get_source_location", map[string]any{
			"reference": "Tidewave",
		})
		if err != nil {
			t.Fatalf("CallTool error: %v", err)
		}
		if isError {
			t.Errorf("unexpected tool error: %s", result)
		}
		if !strings.Contains(result, "tidewave.ex") {
			t.Errorf("result %q does not contain tidewave.ex", result)
		}
	})

	t.Run("dep: reference", func(t *testing.T) {
		result, isError, err := CallTool(testServerURL, "get_source_location", map[string]any{
			"reference": "dep:tidewave",
		})
		if err != nil {
			t.Fatalf("CallTool error: %v", err)
		}
		if isError || !strings.Contains(result, "tidewave") {
			t.Errorf("isError=%v result=%q, want tidewave dep path", isError, result)
		}
	})

	t.Run("stdlib rejected", func(t *testing.T) {
		_, isError, err := CallTool(testServerURL, "get_source_location", map[string]any{
			"reference": "Enum",
		})
		if err != nil {
			t.Fatalf("CallTool error: %v", err)
		}
		if !isError {
			t.Error("expected tool error for stdlib module")
		}
	})
}

func TestDocs(t *testing.T) {
	requireServer(t)
	tests := []struct {
		name     string
		ref      string
		contains string
	}{
		{
			name:     "module docs",
			ref:      "Enum",
			contains: "enumerable",
		},
		{
			name:     "function with arity",
			ref:      "Enum.map/2",
			contains: "map",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, isError, err := CallTool(testServerURL, "get_docs", map[string]any{
				"reference": tt.ref,
			})
			if err != nil {
				t.Fatalf("CallTool error: %v", err)
			}
			if isError {
				t.Errorf("unexpected tool error: %s", result)
			}
			if !strings.Contains(strings.ToLower(result), tt.contains) {
				t.Errorf("result does not contain %q", tt.contains)
			}
		})
	}
}

func TestSQL(t *testing.T) {
	requireServer(t)
	tests := []struct {
		name     string
		args     map[string]any
		contains string
	}{
		{
			name:     "basic query",
			args:     map[string]any{"query": "SELECT 1 AS test"},
			contains: "1",
		},
		{
			name:     "parameterized query",
			args:     map[string]any{"query": "SELECT $1::int AS val", "arguments": []any{42}},
			contains: "42",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, isError, err := CallTool(testServerURL, "execute_sql_query", tt.args)
			if err != nil {
				t.Fatalf("CallTool error: %v", err)
			}
			if isError {
				t.Errorf("unexpected tool error: %s", result)
			}
			if !strings.Contains(result, tt.contains) {
				t.Errorf("result %q does not contain %q", result, tt.contains)
			}
		})
	}
}

// schemasNotFound and ashNotFound are the messages the shortcuts print when
// the app has no Ecto schemas or doesn't use Ash; both are valid outcomes.
const (
	schemasNotFound = "No Ecto schemas found in the project"
	ashNotFound     = "Ash is not loaded in this project"
	ashEmpty        = "No Ash domains or resources found in the project"
)

func TestSchemasShortcut(t *testing.T) {
	stdout, stderr, code := runLive(t, "schemas")
	if code == 1 && strings.Contains(stderr, schemasNotFound) {
		t.Skip("app under test has no Ecto schemas")
	}
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}

	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	for _, line := range lines {
		if !strings.HasPrefix(line, "* ") || !strings.Contains(line, " at ") {
			t.Fatalf("unexpected line format: %q", line)
		}
	}

	// Each listed module must be a real schema, and its location must match
	// what `source` reports.
	for _, line := range lines {
		fields := strings.Fields(line) // "*", Module, "at", path:line, ...
		if len(fields) < 4 {
			t.Fatalf("unexpected line format: %q", line)
		}
		module, location := fields[1], fields[3]

		check, _, err := CallTool(testServerURL, "project_eval", map[string]any{
			"code": fmt.Sprintf("function_exported?(%s, :__changeset__, 0)", module),
		})
		if err != nil || strings.TrimSpace(check) != "true" {
			t.Errorf("%s is not an Ecto schema: %q %v", module, check, err)
		}
		out, errOut, code := runLive(t, "source", module)
		if code != 0 || strings.TrimSpace(out) != location {
			t.Errorf("source %s = %q (exit %d, %q), schemas says %q", module, strings.TrimSpace(out), code, errOut, location)
		}
	}
}

func TestAshShortcut(t *testing.T) {
	stdout, stderr, code := runLive(t, "ash")
	if code == 1 && (strings.Contains(stderr, ashNotFound) || strings.Contains(stderr, ashEmpty)) {
		t.Skip("app under test does not use Ash")
	}
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.HasPrefix(stdout, "* ") || !strings.Contains(stdout, "\n    - ") {
		t.Errorf("unexpected ash output: %q", stdout)
	}
}

func TestTools(t *testing.T) {
	stdout, stderr, code := runLive(t, "tools")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	for _, want := range []string{"project_eval(code: string", "get_logs(", "get_docs(", "get_source_location("} {
		if !strings.Contains(stdout, want) {
			t.Errorf("tools output missing %q:\n%s", want, stdout)
		}
	}
}

func TestCall(t *testing.T) {
	stdout, stderr, code := runLive(t, "call", "project_eval", "--json", `{"code": "1 + 41"}`)
	if code != 0 || strings.TrimSpace(stdout) != "42" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	stdout, _, code = runLive(t, "call", "get_docs", "--json", `{"reference": "Enum"}`, "--raw")
	if code != 0 || !strings.Contains(stdout, `"content"`) {
		t.Errorf("--raw: code=%d stdout=%q", code, stdout)
	}
}

func TestUnknownTool(t *testing.T) {
	requireServer(t)
	_, _, err := CallTool(testServerURL, "get_ecto_schemas", map[string]any{})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("err = %v, want *RPCError", err)
	}
	if rpcErr.Code != -32601 || rpcErr.ToolName != "get_ecto_schemas" {
		t.Errorf("got %+v, want code -32601 for get_ecto_schemas", rpcErr)
	}
	if !strings.Contains(err.Error(), "not available") {
		t.Errorf("error message %q does not explain the missing tool", err)
	}
}

func TestConnectionOverride(t *testing.T) {
	// A port nothing listens on: bind one, then close it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()

	var out, errOut bytes.Buffer
	code := run([]string{"--host", "127.0.0.1", "--port", port, "eval", "1 + 1"}, noStdin, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "127.0.0.1:"+port) {
		t.Errorf("code=%d stderr=%q, want a connection error naming the port", code, errOut.String())
	}
}
