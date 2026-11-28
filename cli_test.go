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
	code := run(full, &out, &errOut)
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
	srv, calls := fakeServer(t, 200, "application/json", textResult("6", false))
	stdout, stderr, code := runFake(t, srv, "eval", "Enum.sum(arguments)", "--args", "[1,2,3]", "--timeout", "90000")
	if code != 0 || stdout != "6\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	args := (*calls)[0].Params["arguments"].(map[string]any)
	if args["code"] != "Enum.sum(arguments)" || args["timeout"] != float64(90000) {
		t.Errorf("arguments = %v", args)
	}
	if got := args["arguments"].([]any); len(got) != 3 {
		t.Errorf("arguments.arguments = %v", got)
	}
}

func TestLocalFlagOverridesGlobal(t *testing.T) {
	srv, calls := fakeServer(t, 200, "application/json", textResult("ok", false))
	u, _ := url.Parse(srv.URL)
	var out, errOut bytes.Buffer
	code := run([]string{"--port", "1", "--host", u.Hostname(), "logs", "--port", u.Port()}, &out, &errOut)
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
	code := run([]string{"search", "genserver"}, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "removed Hex docs search") {
		t.Errorf("code=%d stderr=%q", code, errOut.String())
	}
}

func TestUsageListsOnlyCurrentCommands(t *testing.T) {
	var out bytes.Buffer
	run([]string{"--help"}, &out, io.Discard)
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
		code := run([]string{c.name, "--help"}, &out, &errOut)
		if code != 0 || !strings.Contains(out.String(), "Usage: tidewave_cli "+c.name) || errOut.Len() != 0 {
			t.Errorf("%s --help: code=%d stdout=%q stderr=%q", c.name, code, out.String(), errOut.String())
		}
	}
}

func TestMissingPositional(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"source"}, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "Error: missing <reference>") {
		t.Errorf("code=%d stderr=%q", code, errOut.String())
	}
}

func TestUnknownFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"logs", "--nope"}, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "flag provided but not defined") || !strings.Contains(errOut.String(), "Usage:") {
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
	if code := run([]string{"logs"}, &out, &errOut); code != 0 || len(*calls) != 1 {
		t.Fatalf("env: code=%d calls=%d stderr=%q", code, len(*calls), errOut.String())
	}

	// A flag beats the env var.
	t.Setenv("TIDEWAVE_PORT", "1")
	if code := run([]string{"logs", "--port", u.Port()}, &out, &errOut); code != 0 || len(*calls) != 2 {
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
