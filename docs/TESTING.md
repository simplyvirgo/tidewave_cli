# Testing Guide

## Running Tests

```sh
go test -v
```

There are two kinds of tests:

- **Offline tests** (`cli_test.go`) run against a fake server (`httptest`) and always run. They cover error handling, flag parsing, output and the commands' request payloads.
- **Integration tests** (`integration_test.go`) run against a live Tidewave server. They are skipped when the server is unreachable.

## Integration Test Prerequisites

- A running Phoenix application with Tidewave 0.9.x at `localhost:4000/tidewave/mcp`

To use a different port:

```sh
TIDEWAVE_PORT=4001 go test -v
```

To fail instead of skip when the server is unreachable:

```sh
TIDEWAVE_REQUIRE_SERVER=1 go test -v
```

The integration tests evaluate harmless code, run `SELECT` queries, read docs and source locations, and write one `Logger.info` marker line to the app's log. If the app's code doesn't compile, its server can return errors or stale results and these tests fail; run `mix compile` in the app first.

## What's Covered

| Test | What it verifies |
|------|------------------|
| `TestClient*`, `TestToolResultNonTextContent`, `TestRequestTimeout`, `TestOversizedResponse` | JSON-RPC errors on HTTP 400, plain-text 403s, truncated error bodies, tool errors, non-text content, client timeout, 10 MB response cap |
| `TestParseArgsInterleaved`, `TestGlobalFlagsBeforeCommand`, `TestLocalFlagOverridesGlobal`, `TestExtraPositionalRejected` | Flags before/after arguments and commands, `--`, extra arguments |
| `TestEvalCommandSendsFlagsAfterCode`, `TestJSONArrayArgsStrict`, `TestEmptyArgsRejected`, `TestEvalHTTPTimeout`, `TestCommandHTTPTimeouts`, `TestTimeoutValidation`, `TestToolErrorExitCode` | Eval/SQL payloads, exact large integers, strict JSON, HTTP timeouts per command, timeout bounds, exit codes |
| `TestCallCommand`, `TestCallRejectsNonObjectJSON`, `TestCallRawToolError`, `TestToolsCommand`, `TestToolsJSON` | `call` and `tools` commands |
| `TestSchemasCommandSendsSnippet`, `TestAshCommandSendsSnippet`, `TestSnippetCommandErrors`, `TestSnippetOutput` | `schemas`/`ash` snippet payloads, error paths and output parsing |
| `TestWrappedEvalOutput`, `TestEvalLimitAndPlain`, `TestStdinInput` | Wrapped eval output and exit codes, rejected responses with no retry, `--limit`, `--plain` payloads, stdin input and its limits |
| `TestCommandHelpContents`, `TestUsageErrorsAreShort` | Per-command help (flags, connection line, examples), top-level help, short usage errors |
| `TestCommandHelp`, `TestMissingPositional`, `TestUnknownFlag`, `TestEnvFallbackAndFlagPrecedence`, `TestTruncateKeepsUTF8Valid`, `TestTripleDashNotAGlobalFlag` | Help output, usage errors, env vars, error truncation |
| `TestRemovedSearchCommand`, `TestUsageListsOnlyCurrentCommands` | Removed commands stay out of the help text |
| `TestEval`, `TestEvalCommandFlagsAfterCode` | Live `project_eval`: arguments, timeout, exceptions, server-side timeout |
| `TestWrappedEval` | Live wrapped eval: exit 1 and `tidewave_cli:<line>` on raise, compile errors, exception-looking strings, stdin, invalid code never runs, binding, hidden result, IO format |
| `TestEvalLimit`, `TestEvalPlainMatchesTidewave`, `TestSQLStdin` | `--limit` on lists and long strings, `--plain` equals raw `project_eval`, `sql -` |
| `TestLogs` | Default tail, grep filtering, level filtering |
| `TestSourceLocation` | Dependency module, `dep:` reference, stdlib rejection |
| `TestDocs` | Module docs, function/arity docs |
| `TestSQL` | Basic query, parameterized query |
| `TestSchemasShortcut` | Output format; every listed module is a real schema and its location matches `source` (skipped if the app has no schemas) |
| `TestAshShortcut` | Domain/resource listing (skipped if the app doesn't use Ash) |
| `TestTools`, `TestCall` | Live `tools/list`, `call` with and without `--raw` |
| `TestUnknownTool` | A removed tool surfaces as "not available" |
| `TestConnectionOverride` | `--host`/`--port` reach a closed port and produce a connection error |

## Tidewave Compatibility Check

If tests start failing after a Tidewave update, compare the server's tools with the mapping in `CLAUDE.md`:

```sh
tidewave_cli tools
```

Common breaking changes:
- Tool removed or renamed (the CLI reports `tool "x" is not available on this Tidewave server`)
- Parameter renamed or its type changed (`Invalid arguments for tool`)
- New required parameters added
- Endpoint path changed (e.g. `/tidewave/mcp` → `/mcp`)
- `project_eval` stops accepting `json: true`, which `eval`, `schemas` and `ash` rely on (`eval` reports `unexpected response from project_eval; retry with --plain`, the others `unexpected project_eval output`)
