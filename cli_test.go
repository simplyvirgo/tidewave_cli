package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Offline tests: these run without a Tidewave server, using a fake one.

type fakeCall struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
	Body   string         `json:"-"`
}

// fakeServer replies to every request with the given status and body and
// records the decoded requests.
func fakeServer(t *testing.T, status int, contentType, body string) (*httptest.Server, *[]fakeCall) {
	t.Helper()
	var calls []fakeCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c fakeCall
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &c); err != nil {
			t.Errorf("fake server got invalid JSON: %s", data)
		}
		c.Body = string(data)
		calls = append(calls, c)
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// noStdin is an empty stdin for commands that don't read it.
var noStdin = strings.NewReader("")

func textResult(text string, isError bool) string {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1,
		"result": map[string]any{
			"content": []any{map[string]any{"type": "text", "text": text}},
			"isError": isError,
		},
	})
	return string(b)
}

// runFake runs the CLI against srv, passing its host and port as flags.
func runFake(t *testing.T, srv *httptest.Server, args ...string) (string, string, int) {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	var out, errOut bytes.Buffer
	full := append([]string{"--host", u.Hostname(), "--port", u.Port(), "--path", "/tidewave/mcp"}, args...)
	code := run(full, noStdin, &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestClientUnknownToolHTTP400(t *testing.T) {
	srv, _ := fakeServer(t, 400, "application/json",
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found","data":{"name":"get_ecto_schemas"}}}`)
	_, _, err := CallTool(srv.URL, "get_ecto_schemas", nil)

	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("err = %v, want *RPCError", err)
	}
	if rpcErr.HTTPStatus != 400 || rpcErr.Code != -32601 || rpcErr.ToolName != "get_ecto_schemas" {
		t.Errorf("got %+v", rpcErr)
	}
	if !strings.Contains(err.Error(), `tool "get_ecto_schemas" is not available`) {
		t.Errorf("message = %q", err)
	}
}

func TestClientInvalidArgumentsHTTP400(t *testing.T) {
	srv, _ := fakeServer(t, 400, "application/json",
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Invalid arguments for tool"}}`)
	_, _, err := CallTool(srv.URL, "get_docs", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "Invalid arguments for tool") {
		t.Errorf("err = %v", err)
	}
}

func TestClientPlainText403(t *testing.T) {
	msg := "For security reasons, Tidewave only accepts requests to the same host your web app is running on."
	srv, _ := fakeServer(t, 403, "text/plain", msg+"\n")
	_, _, err := CallTool(srv.URL, "project_eval", map[string]any{"code": "1"})

	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 403 {
		t.Fatalf("err = %v, want *HTTPError 403", err)
	}
	if !strings.Contains(err.Error(), msg) {
		t.Errorf("message %q does not include the server's explanation", err)
	}
}

func TestClientErrorBodyTruncated(t *testing.T) {
	srv, _ := fakeServer(t, 500, "text/plain", strings.Repeat("x", 10_000))
	_, _, err := CallTool(srv.URL, "project_eval", nil)
	if err == nil || len(err.Error()) > maxErrorBodyBytes+100 {
		t.Errorf("error not truncated: %d bytes", len(err.Error()))
	}
}

func TestClientMissingResult(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json", `{"jsonrpc":"2.0","id":1}`)
	if _, _, err := CallTool(srv.URL, "project_eval", nil); err == nil {
		t.Error("expected error for response without result")
	}
}

func TestClientToolError(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json", textResult("Package foo not found.", true))
	text, isError, err := CallTool(srv.URL, "get_source_location", map[string]any{"reference": "dep:foo"})
	if err != nil || !isError || text != "Package foo not found." {
		t.Errorf("text=%q isError=%v err=%v", text, isError, err)
	}
}

func TestToolResultNonTextContent(t *testing.T) {
	r := ToolResult{Content: []json.RawMessage{
		json.RawMessage(`{"type":"text","text":"screenshot taken"}`),
		json.RawMessage(`{"type":"image","data":"iVBORw0KGgo=","mimeType":"image/png"}`),
	}}
	got := r.Text()
	if !strings.Contains(got, "screenshot taken") || !strings.Contains(got, "[image, image/png content not shown") {
		t.Errorf("Text() = %q", got)
	}
}

func TestRequestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()
	if _, err := Request(srv.URL, "tools/list", map[string]any{}, 50*time.Millisecond); err == nil {
		t.Error("expected client timeout")
	}
}

func TestEvalHTTPTimeout(t *testing.T) {
	if got := evalHTTPTimeout(0); got != defaultHTTPTimeout {
		t.Errorf("evalHTTPTimeout(0) = %v", got)
	}
	if got := evalHTTPTimeout(30_000); got != defaultHTTPTimeout {
		t.Errorf("evalHTTPTimeout(30s) = %v", got)
	}
	if got := evalHTTPTimeout(120_000); got != 135*time.Second {
		t.Errorf("evalHTTPTimeout(120s) = %v, want 135s", got)
	}
}

func TestParseArgsInterleaved(t *testing.T) {
	tests := []struct {
		args     []string
		wantPos  []string
		wantArgs string
		wantPort string
	}{
		{[]string{"--args", "[1]", "code"}, []string{"code"}, "[1]", ""},
		{[]string{"code", "--args", "[1]", "--port", "4001"}, []string{"code"}, "[1]", "4001"},
		{[]string{"--port=4002", "code"}, []string{"code"}, "", "4002"},
		{[]string{"--", "-1 + 2"}, []string{"-1 + 2"}, "", ""},
		{[]string{"--args", "[2]", "--", "--not-a-flag"}, []string{"--not-a-flag"}, "[2]", ""},
		{[]string{"--args", "--", "code", "--port", "4003"}, []string{"code"}, "--", "4003"},
		{[]string{"--args=--", "code", "--port", "4004"}, []string{"code"}, "--", "4004"},
	}
	for _, tt := range tests {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		a := fs.String("args", "", "")
		p := fs.String("port", "", "")
		pos, err := parseArgs(fs, tt.args)
		if err != nil {
			t.Errorf("%v: %v", tt.args, err)
			continue
		}
		if strings.Join(pos, "|") != strings.Join(tt.wantPos, "|") || *a != tt.wantArgs || *p != tt.wantPort {
			t.Errorf("%v: pos=%q args=%q port=%q", tt.args, pos, *a, *p)
		}
	}
}

func TestGlobalFlagsBeforeCommand(t *testing.T) {
	var c conn
	rest, err := parseGlobalFlags([]string{"--port", "4001", "-host=example.localhost", "eval", "1", "--port", "4002"}, &c)
	if err != nil {
		t.Fatal(err)
	}
	if c.port != "4001" || c.host != "example.localhost" || strings.Join(rest, " ") != "eval 1 --port 4002" {
		t.Errorf("conn=%+v rest=%q", c, rest)
	}
	if _, err := parseGlobalFlags([]string{"--port"}, &c); err == nil {
		t.Error("expected error for --port without value")
	}
}

func TestEvalCommandSendsFlagsAfterCode(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult(evalJSON("6", true), false))
	stdout, stderr, code := runFake(t, srv, "eval", "Enum.sum(arguments)", "--args", "[1,2,3]", "--timeout", "90000")
	if code != 0 || stdout != "6\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	args := (*calls)[0].Params["arguments"].(map[string]any)
	if args["code"] != evalWrapperCode("50") || args["json"] != true || args["timeout"] != float64(90000) {
		t.Errorf("arguments = %v", args)
	}
	// The user's code travels as data, ahead of the user's --args.
	got := args["arguments"].([]any)
	if len(got) != 4 || got[0] != "Enum.sum(arguments)" || got[1] != float64(1) || got[3] != float64(3) {
		t.Errorf("arguments.arguments = %v", got)
	}
}

func TestLocalFlagOverridesGlobal(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("ok", false))
	u, _ := url.Parse(srv.URL)
	var out, errOut bytes.Buffer
	code := run([]string{"--port", "1", "--host", u.Hostname(), "logs", "--port", u.Port()}, noStdin, &out, &errOut)
	if code != 0 || len(*calls) != 1 {
		t.Errorf("code=%d calls=%d stderr=%q", code, len(*calls), errOut.String())
	}
}

func TestExtraPositionalRejected(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("2", false))
	_, stderr, code := runFake(t, srv, "eval", "1 +", "1")
	if code != 2 || len(*calls) != 0 || !strings.Contains(stderr, `unexpected argument "1"`) {
		t.Errorf("code=%d calls=%d stderr=%q", code, len(*calls), stderr)
	}
}

func TestToolErrorExitCode(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json", textResult("Evaluation timed out after 50 milliseconds.", true))
	stdout, stderr, code := runFake(t, srv, "eval", "Process.sleep(1000)")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "timed out") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestRemovedSearchCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"search", "genserver"}, noStdin, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "removed Hex docs search") {
		t.Errorf("code=%d stderr=%q", code, errOut.String())
	}
}

func TestUsageListsOnlyCurrentCommands(t *testing.T) {
	var out bytes.Buffer
	run([]string{"--help"}, noStdin, &out, io.Discard)
	usage := out.String()
	for _, c := range commands {
		if !strings.Contains(usage, "  "+c.name+" ") {
			t.Errorf("usage missing %q", c.name)
		}
	}
	if strings.Contains(usage, "search") {
		t.Error("usage still mentions search")
	}
}

func TestCallCommand(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json",
		`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"done"},{"type":"image","data":"AAAA","mimeType":"image/png"}],"isError":false}}`)

	stdout, stderr, code := runFake(t, srv, "call", "browser_eval", "--json", `{"action":"help","big":12345678901234567890}`)
	if code != 0 || !strings.Contains(stdout, "done") || !strings.Contains(stdout, "image/png content not shown") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains((*calls)[0].Body, "12345678901234567890") {
		t.Errorf("large integer not passed through exactly: %s", (*calls)[0].Body)
	}
	p := (*calls)[0].Params
	if p["name"] != "browser_eval" || p["arguments"].(map[string]any)["action"] != "help" {
		t.Errorf("params = %v", p)
	}

	stdout, _, code = runFake(t, srv, "call", "browser_eval", "--raw", "--json", `{"action":"help"}`)
	if code != 0 || !strings.Contains(stdout, `"data": "AAAA"`) {
		t.Errorf("--raw: code=%d stdout=%q", code, stdout)
	}
}

func TestCallRejectsNonObjectJSON(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("x", false))
	for _, bad := range []string{`[1]`, `null`, `{`, `{} {}`, `{"code":"1"}]`, `{"code":"1"} x`} {
		_, stderr, code := runFake(t, srv, "call", "project_eval", "--json", bad)
		if code != 2 || !strings.Contains(stderr, "must be a JSON object") {
			t.Errorf("--json %s: code=%d stderr=%q", bad, code, stderr)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("made %d requests for invalid input", len(*calls))
	}
}

func TestToolsCommand(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json",
		`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"project_eval","inputSchema":{"type":"object","required":["code"],"properties":{"timeout":{"type":"integer"},"code":{"type":"string"},"arguments":{"type":"array"}}}}]}}`)
	stdout, stderr, code := runFake(t, srv, "tools")
	if code != 0 || strings.TrimSpace(stdout) != "project_eval(code: string, arguments: array?, timeout: integer?)" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func evalJSON(result any, success bool) string {
	b, _ := json.Marshal(map[string]any{"result": result, "success": success, "stdout": "", "stderr": ""})
	return string(b)
}

func TestSchemasCommandSendsSnippet(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json",
		textResult(evalJSON(map[string]any{"ok": true, "text": "* MyApp.User at lib/my_app/user.ex:1"}, true), false))
	stdout, stderr, code := runFake(t, srv, "schemas")
	if code != 0 || stdout != "* MyApp.User at lib/my_app/user.ex:1\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	p := (*calls)[0].Params
	args := p["arguments"].(map[string]any)
	if p["name"] != "project_eval" || args["json"] != true || !strings.Contains(args["code"].(string), "__changeset__") {
		t.Errorf("params = %v", p)
	}
}

func TestSnippetOutput(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{"found", evalJSON(map[string]any{"ok": true, "text": "* A"}, true), "* A", true},
		{"not found", evalJSON(map[string]any{"ok": false, "text": "No Ecto schemas found in the project"}, true), "No Ecto schemas found in the project", false},
		{"exception", evalJSON("** (UndefinedFunctionError) boom", false), "** (UndefinedFunctionError) boom", false},
		{"json flag ignored", `%{"ok" => true, "text" => "* A"}`, "unexpected project_eval output", false},
		{"unexpected result", evalJSON(42, true), "unexpected snippet result", false},
	}
	for _, tt := range tests {
		got, ok := snippetOutput(tt.in)
		if ok != tt.wantOK || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got (%q, %v)", tt.name, got, ok)
		}
	}
}

func TestJSONArrayArgsStrict(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("ok", false))

	// Large integers reach the server exactly.
	if _, stderr, code := runFake(t, srv, "sql", "SELECT $1", "--args", "[9007199254740993]"); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if !strings.Contains((*calls)[0].Body, "[9007199254740993]") {
		t.Errorf("large integer not passed through exactly: %s", (*calls)[0].Body)
	}

	for _, bad := range []string{`null`, `[1]]`, `[1] [2]`, `{}`, `[`} {
		_, stderr, code := runFake(t, srv, "eval", "arguments", "--args", bad)
		if code != 2 || !strings.Contains(stderr, "invalid JSON array for --args") {
			t.Errorf("--args %s: code=%d stderr=%q", bad, code, stderr)
		}
	}
	if len(*calls) != 1 {
		t.Errorf("made %d requests, want 1 (invalid input must not be sent)", len(*calls))
	}
}

func TestAshCommandSendsSnippet(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json",
		textResult(evalJSON(map[string]any{"ok": true, "text": "* MyApp.Core\n    - MyApp.Core.Post"}, true), false))
	stdout, stderr, code := runFake(t, srv, "ash")
	if code != 0 || stdout != "* MyApp.Core\n    - MyApp.Core.Post\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	args := (*calls)[0].Params["arguments"].(map[string]any)
	if args["json"] != true || !strings.Contains(args["code"].(string), "domains_and_resources") {
		t.Errorf("arguments = %v", args)
	}
}

func TestSnippetCommandErrors(t *testing.T) {
	tests := []struct {
		name, status, body, want string
	}{
		{"not found", "200", textResult(evalJSON(map[string]any{"ok": false, "text": "No Ecto schemas found in the project"}, true), false), "No Ecto schemas found"},
		{"tool error", "200", textResult("Evaluation timed out after 30000 milliseconds.", true), "timed out"},
		{"rpc error", "400", `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found","data":{"name":"project_eval"}}}`, `tool "project_eval" is not available`},
	}
	for _, tt := range tests {
		status := 200
		if tt.status == "400" {
			status = 400
		}
		srv, _ := fakeServer(t, status, "application/json", tt.body)
		stdout, stderr, code := runFake(t, srv, "schemas")
		if code != 1 || stdout != "" || !strings.Contains(stderr, tt.want) {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tt.name, code, stdout, stderr)
		}
	}
}

func TestToolsJSON(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json",
		`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"x","inputSchema":{"type":"object","properties":{"n":{"type":["string","null"]}}}}]}}`)
	stdout, _, code := runFake(t, srv, "tools", "--json")
	if code != 0 || !strings.Contains(stdout, `"name": "x"`) {
		t.Errorf("--json: code=%d stdout=%q", code, stdout)
	}
	stdout, _, code = runFake(t, srv, "tools")
	if code != 0 || strings.TrimSpace(stdout) != "x(n: string|null?)" {
		t.Errorf("type array: code=%d stdout=%q", code, stdout)
	}
}

func TestCallRawToolError(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json", textResult("boom", true))
	stdout, _, code := runFake(t, srv, "call", "project_eval", "--json", `{"code":"x"}`, "--raw")
	if code != 1 || !strings.Contains(stdout, `"isError": true`) {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestTimeoutValidation(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("ok", false))
	for _, args := range [][]string{
		{"call", "project_eval", "--timeout", "0"},
		{"call", "project_eval", "--timeout", "-5"},
		{"eval", "1", "--timeout", "-1"},
		{"eval", "1", "--timeout", "99999999999999"},
	} {
		_, stderr, code := runFake(t, srv, args...)
		if code != 2 || !strings.Contains(stderr, "--timeout must be between") {
			t.Errorf("%v: code=%d stderr=%q", args, code, stderr)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("made %d requests for invalid timeouts", len(*calls))
	}
}

// captureHTTPTimeout records the client timeout of each request.
func captureHTTPTimeout(t *testing.T) *[]time.Duration {
	t.Helper()
	var got []time.Duration
	orig := newHTTPClient
	newHTTPClient = func(timeout time.Duration) *http.Client {
		got = append(got, timeout)
		return orig(timeout)
	}
	t.Cleanup(func() { newHTTPClient = orig })
	return &got
}

func TestCommandHTTPTimeouts(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json", textResult("ok", false))
	got := captureHTTPTimeout(t)

	runFake(t, srv, "eval", "1")
	runFake(t, srv, "eval", "1", "--timeout", "120000")
	runFake(t, srv, "call", "project_eval", "--json", `{"code":"1"}`, "--timeout", "5000")
	runFake(t, srv, "logs")

	want := []time.Duration{defaultHTTPTimeout, 135 * time.Second, 5 * time.Second, defaultHTTPTimeout}
	if len(*got) != len(want) {
		t.Fatalf("timeouts = %v, want %v", *got, want)
	}
	for i := range want {
		if (*got)[i] != want[i] {
			t.Errorf("request %d timeout = %v, want %v", i, (*got)[i], want[i])
		}
	}
}

func TestCommandHelp(t *testing.T) {
	for _, c := range commands {
		var out, errOut bytes.Buffer
		code := run([]string{c.name, "--help"}, noStdin, &out, &errOut)
		if code != 0 || !strings.Contains(out.String(), "Usage: tidewave_cli "+c.name) || errOut.Len() != 0 {
			t.Errorf("%s --help: code=%d stdout=%q stderr=%q", c.name, code, out.String(), errOut.String())
		}
	}
}

func TestMissingPositional(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"source"}, noStdin, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "Error: missing <reference>") {
		t.Errorf("code=%d stderr=%q", code, errOut.String())
	}
}

func TestUnknownFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"logs", "--nope"}, noStdin, &out, &errOut)
	if code != 2 || !strings.HasPrefix(errOut.String(), "Error: flag provided but not defined") || !strings.Contains(errOut.String(), "Usage:") {
		t.Errorf("code=%d stderr=%q", code, errOut.String())
	}
}

func TestEnvFallbackAndFlagPrecedence(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("ok", false))
	u, _ := url.Parse(srv.URL)

	t.Setenv("TIDEWAVE_HOST", u.Hostname())
	t.Setenv("TIDEWAVE_PORT", u.Port())
	t.Setenv("TIDEWAVE_PATH", "/tidewave/mcp")
	var out, errOut bytes.Buffer
	if code := run([]string{"logs"}, noStdin, &out, &errOut); code != 0 || len(*calls) != 1 {
		t.Fatalf("env: code=%d calls=%d stderr=%q", code, len(*calls), errOut.String())
	}

	// A flag beats the env var.
	t.Setenv("TIDEWAVE_PORT", "1")
	if code := run([]string{"logs", "--port", u.Port()}, noStdin, &out, &errOut); code != 0 || len(*calls) != 2 {
		t.Errorf("flag over env: code=%d calls=%d stderr=%q", code, len(*calls), errOut.String())
	}
}

func TestTruncateKeepsUTF8Valid(t *testing.T) {
	got := truncate("aé", 2) // "é" is 2 bytes; cutting at 2 would split it
	if !utf8.ValidString(got) || got != "a…" {
		t.Errorf("truncate = %q", got)
	}
}

func TestTripleDashNotAGlobalFlag(t *testing.T) {
	var c conn
	rest, _ := parseGlobalFlags([]string{"---host", "x", "eval"}, &c)
	if c.host != "" || rest[0] != "---host" {
		t.Errorf("conn=%+v rest=%q", c, rest)
	}
}

func TestEmptyArgsRejected(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("ok", false))
	for _, args := range [][]string{
		{"eval", "1", "--args", ""},
		{"eval", "1", "--args="},
		{"sql", "SELECT 1", "--args", ""},
		{"sql", "SELECT 1", "--args="},
	} {
		_, stderr, code := runFake(t, srv, args...)
		if code != 2 || !strings.Contains(stderr, "invalid JSON array for --args: empty value") {
			t.Errorf("%v: code=%d stderr=%q", args, code, stderr)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("made %d requests for empty --args", len(*calls))
	}
}

func TestOversizedResponse(t *testing.T) {
	srv, _ := fakeServer(t, 200, "application/json", `{"result":"`+strings.Repeat("x", maxResponseBytes)+`"}`)
	_, _, err := CallTool(srv.URL, "project_eval", nil)
	if err == nil || !strings.Contains(err.Error(), "larger than the 10 MB limit") {
		t.Errorf("err = %v", err)
	}
}

// runFakeStdin is runFake with the given stdin.
func runFakeStdin(t *testing.T, srv *httptest.Server, stdin string, args ...string) (string, string, int) {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	var out, errOut bytes.Buffer
	full := append([]string{"--host", u.Hostname(), "--port", u.Port(), "--path", "/tidewave/mcp"}, args...)
	code := run(full, strings.NewReader(stdin), &out, &errOut)
	return out.String(), errOut.String(), code
}

func wrappedEvalJSON(result any, success bool, stdout string) string {
	b, _ := json.Marshal(map[string]any{"result": result, "success": success, "stdout": stdout, "stderr": ""})
	return string(b)
}

func TestStdinInput(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult(wrappedEvalJSON("6", true, ""), false))

	code := "x = 2\ny = 3\nx * y\n"
	if stdout, stderr, exit := runFakeStdin(t, srv, code, "eval", "-"); exit != 0 || stdout != "6\n" {
		t.Fatalf("eval -: exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	if got := (*calls)[0].Params["arguments"].(map[string]any)["arguments"].([]any)[0]; got != code {
		t.Errorf("eval - sent %q", got)
	}

	runFakeStdin(t, srv, "SELECT 1\n", "sql", "-")
	if got := (*calls)[1].Params["arguments"].(map[string]any)["query"]; got != "SELECT 1\n" {
		t.Errorf("sql - sent %q", got)
	}

	runFakeStdin(t, srv, `{"tail": 3}`, "call", "get_logs", "--json", "-")
	if got := (*calls)[2].Params["arguments"].(map[string]any)["tail"]; got != float64(3) {
		t.Errorf("call --json - sent %v", (*calls)[2].Params)
	}

	exactlyMax := strings.Repeat("1", maxStdinBytes)
	if _, stderr, exit := runFakeStdin(t, srv, exactlyMax, "eval", "-"); exit != 0 {
		t.Errorf("1 MB of stdin: exit=%d stderr=%q", exit, stderr)
	}
	sent := len(*calls)

	for _, tt := range []struct {
		name, stdin, want string
		args              []string
	}{
		{"empty", "", "code on stdin is empty", []string{"eval", "-"}},
		{"whitespace", " \n\t\n", "code on stdin is empty", []string{"eval", "-"}},
		{"invalid utf-8", "\xff\xfe", "not valid UTF-8", []string{"eval", "-"}},
		{"over 1 MB", exactlyMax + "1", "larger than the 1 MB limit", []string{"eval", "-"}},
		{"sql empty", "", "query on stdin is empty", []string{"sql", "-"}},
		{"sql over 1 MB", exactlyMax + "1", "larger than the 1 MB limit", []string{"sql", "-"}},
		{"call over 1 MB", exactlyMax + "1", "larger than the 1 MB limit", []string{"call", "get_logs", "--json", "-"}},
		{"call empty", "", "--json on stdin is empty", []string{"call", "get_logs", "--json", "-"}},
		{"call invalid utf-8", "\xff", "not valid UTF-8", []string{"call", "get_logs", "--json", "-"}},
		{"call not an object", "[1]", "must be a JSON object", []string{"call", "get_logs", "--json", "-"}},
		{"blank code", "", "code is empty", []string{"eval", "  "}},
		{"blank query", "", "query is empty", []string{"sql", ""}},
	} {
		_, stderr, exit := runFakeStdin(t, srv, tt.stdin, tt.args...)
		if exit != 2 || !strings.Contains(stderr, tt.want) {
			t.Errorf("%s: exit=%d stderr=%q", tt.name, exit, stderr)
		}
	}
	if len(*calls) != sent {
		t.Errorf("made %d requests for invalid input", len(*calls)-sent)
	}
}

func TestWrappedEvalOutput(t *testing.T) {
	trace := "** (RuntimeError) boom\n    (tidewave 0.9.2) tidewave_cli:3: Tidewave.MCP.Tools.Eval.env/0\n    (elixir) lib/code.ex:649: Code.validated_eval_string/4\n"
	tests := []struct {
		name, body, wantOut, wantErr string
		wantCode                     int
	}{
		{"value", textResult(wrappedEvalJSON("2", true, ""), false), "2\n", "", 0},
		{"value with IO", textResult(wrappedEvalJSON(":ok", true, "hi\n"), false), "IO:\n\nhi\n\n\nResult:\n\n:ok\n", "", 0},
		{"hidden result", textResult(wrappedEvalJSON(nil, true, "docs\n"), false), "docs\n", "", 0},
		{"hidden result, IO without newline", textResult(wrappedEvalJSON(nil, true, "a"), false), "a\n", "", 0},
		{"hidden result, no IO", textResult(wrappedEvalJSON(nil, true, ""), false), "", "", 0},
		{"exception-looking string", textResult(wrappedEvalJSON(`"** (RuntimeError) fake"`, true, ""), false), "\"** (RuntimeError) fake\"\n", "", 0},
		{"raise", textResult(wrappedEvalJSON(trace, false, "before\n"), false), "before\n", trace, 1},
		{"tool error", textResult("Evaluation timed out after 50 milliseconds.", true), "", "timed out", 1},
		{"plain text", textResult("2", false), "", "unexpected response from project_eval; retry with --plain", 1},
		{"no success", textResult(`{"result":"2"}`, false), "", "retry with --plain", 1},
		{"non-string result", textResult(`{"result":2,"success":true}`, false), "", "retry with --plain", 1},
		{"failure without result", textResult(`{"result":null,"success":false}`, false), "", "retry with --plain", 1},
		{"null success", textResult(`{"result":"2","success":null}`, false), "", "retry with --plain", 1},
		{"null stdout", textResult(`{"result":"2","success":true,"stdout":null}`, false), "", "retry with --plain", 1},
		{"numeric stdout", textResult(`{"result":"2","success":true,"stdout":1}`, false), "", "retry with --plain", 1},
	}
	for _, tt := range tests {
		srv, calls := fakeServer(t, 200, "application/json", tt.body)
		stdout, stderr, code := runFake(t, srv, "eval", "x")
		if code != tt.wantCode || stdout != tt.wantOut || !strings.Contains(stderr, tt.wantErr) {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tt.name, code, stdout, stderr)
		}
		if len(*calls) != 1 {
			t.Errorf("%s: made %d requests, want 1 (never retry)", tt.name, len(*calls))
		}
	}
}

func TestEvalLimitAndPlain(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult(wrappedEvalJSON("[]", true, ""), false))

	runFake(t, srv, "eval", "x", "--limit", "200")
	if code := (*calls)[0].Params["arguments"].(map[string]any)["code"].(string); !strings.Contains(code, "limit: 200, pretty: true") || strings.Contains(code, "printable_limit") {
		t.Errorf("--limit 200 wrapper: %s", code)
	}
	runFake(t, srv, "eval", "x", "--limit", "+05")
	if code := (*calls)[1].Params["arguments"].(map[string]any)["code"].(string); !strings.Contains(code, "limit: 5, pretty: true") {
		t.Errorf("--limit +05 not canonical: %s", code)
	}
	*calls = (*calls)[:1]
	runFake(t, srv, "eval", "x", "--limit", "infinity")
	if code := (*calls)[1].Params["arguments"].(map[string]any)["code"].(string); !strings.Contains(code, "limit: :infinity, printable_limit: :infinity") {
		t.Errorf("--limit infinity wrapper: %s", code)
	}

	// --plain sends the code as is, without json, and prints Tidewave's text.
	plainSrv, plainCalls := fakeServer(t, 200, "application/json", textResult(`"** (RuntimeError) x"`, false))
	stdout, _, code := runFake(t, plainSrv, "eval", "--plain", `raise "x"`, "--args", "[1]")
	args := (*plainCalls)[0].Params["arguments"].(map[string]any)
	if code != 0 || stdout != "\"** (RuntimeError) x\"\n" || args["code"] != `raise "x"` || args["json"] != nil || len(args["arguments"].([]any)) != 1 {
		t.Errorf("--plain: code=%d stdout=%q arguments=%v", code, stdout, args)
	}

	n := len(*calls)
	for _, bad := range [][]string{
		{"eval", "x", "--plain", "--limit", "10"},
		{"eval", "x", "--limit", "0"},
		{"eval", "x", "--limit", "-1"},
		{"eval", "x", "--limit", "lots"},
		{"eval", "x", "--limit", ""},
	} {
		if _, stderr, code := runFake(t, srv, bad...); code != 2 || !strings.Contains(stderr, "--limit") {
			t.Errorf("%v: code=%d stderr=%q", bad, code, stderr)
		}
	}
	if len(*calls) != n {
		t.Errorf("made %d requests for invalid --limit", len(*calls)-n)
	}
}

func TestCommandHelpContents(t *testing.T) {
	for _, c := range commands {
		var out bytes.Buffer
		run([]string{c.name, "--help"}, noStdin, &out, io.Discard)
		help := out.String()
		for _, want := range []string{"Examples:\n  tidewave_cli", connectionLine} {
			if !strings.Contains(help, want) {
				t.Errorf("%s --help is missing %q:\n%s", c.name, want, help)
			}
		}
		if strings.Contains(help, "\n  -host") || strings.Contains(help, "TIDEWAVE_HOST, default") {
			t.Errorf("%s --help lists connection flags in full:\n%s", c.name, help)
		}
	}
	var out bytes.Buffer
	run([]string{"eval", "--help"}, noStdin, &out, io.Discard)
	// The heredoc example must work when pasted: its delimiter at column one.
	for _, want := range []string{"  --args array", "  --limit n", "  --plain", "  --timeout ms", "tidewave_cli:<N>", "<<'EOF'\n", "\nEOF\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("eval --help is missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	run([]string{"--help"}, noStdin, &out, io.Discard)
	if !strings.Contains(out.String(), "Examples:") || !strings.Contains(out.String(), "Exit codes:") {
		t.Errorf("top-level help:\n%s", out.String())
	}
}

func TestHelpCommand(t *testing.T) {
	var viaHelp, viaFlag bytes.Buffer
	run([]string{"help", "eval"}, noStdin, &viaHelp, io.Discard)
	run([]string{"eval", "--help"}, noStdin, &viaFlag, io.Discard)
	if viaHelp.String() != viaFlag.String() {
		t.Errorf("help eval = %q", viaHelp.String())
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"help", "evla"}, noStdin, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "unknown command: evla") {
		t.Errorf("help evla: code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}

func TestUsageErrorsAreShort(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"eval"}, noStdin, &out, &errOut)
	want := "Error: missing <code>\nUsage: tidewave_cli eval [flags] <code>\nRun 'tidewave_cli eval --help' for flags and examples.\n"
	if code != 2 || errOut.String() != want || out.Len() != 0 {
		t.Errorf("code=%d stderr=%q", code, errOut.String())
	}

	// Invalid values get the same short usage after the error.
	errOut.Reset()
	code = run([]string{"eval", "1", "--limit", "0"}, noStdin, &out, &errOut)
	want = "Error: --limit must be a positive integer or infinity, got \"0\"\nUsage: tidewave_cli eval [flags] <code>\nRun 'tidewave_cli eval --help' for flags and examples.\n"
	if code != 2 || errOut.String() != want {
		t.Errorf("semantic error: code=%d stderr=%q", code, errOut.String())
	}
}
