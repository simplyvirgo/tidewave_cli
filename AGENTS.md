# tidewave_cli

Go CLI wrapping Tidewave's MCP tools as shell subcommands via JSON-RPC 2.0. Tracks Tidewave 0.9.x; assume apps are on the latest Tidewave rather than keeping compatibility with old versions.

## Maintenance notes

How past updates went, why `eval` is wrapped the way it is, and gotchas (every worktree naming the same port, the undocumented `json: true`, live-app safety, testing against a spare app) are in Maru's homelab workspace: `/Users/maru/code/homelab_workspace/docs/maintenance/tidewave_cli.md`. Read it before updating for a new Tidewave release, and add what you learn to it afterwards.

## Build

```sh
go build -o tidewave_cli
```

Zero external dependencies — stdlib only.

## Testing

Run `go test -v` after any change. Offline tests (`cli_test.go`) use a fake server and always run. Integration tests (`integration_test.go`) need a running Phoenix app with Tidewave at `localhost:4000/tidewave/mcp` and skip otherwise (`TIDEWAVE_REQUIRE_SERVER=1` makes them fail). See `docs/TESTING.md`.

## Architecture

- `client.go` — JSON-RPC 2.0 HTTP client (`Request`, `CallToolResult`, `CallTool`), error types (`RPCError`, `HTTPError`), URL resolution (`resolveServerURL`)
- `commands.go` — the command table and each subcommand, with flag parsing that allows flags after positional arguments, stdin input (`-`) and the help printer
- `eval.go` — `eval`: the wrapper that evaluates the user's code with `Code.eval_string` and reports failures through exit codes, plus `--plain` and `--limit`
- `help.go` — each command's examples and notes for `--help`
- `shortcuts.go` — Elixir snippets behind `schemas` and `ash`, run through `project_eval`
- `main.go` — entry point (`run`), connection flags before the subcommand, usage text

## MCP Tool Name Mapping

| CLI command | MCP tool name |
|-------------|---------------|
| `eval` | `project_eval` |
| `logs` | `get_logs` |
| `source` | `get_source_location` |
| `docs` | `get_docs` |
| `sql` | `execute_sql_query` |
| `schemas` | `project_eval` (snippet; `get_ecto_schemas` was removed in Tidewave 0.9.0) |
| `ash` | `project_eval` (snippet; `get_ash_resources` was removed in Tidewave 0.9.0) |
| `tools` | `tools/list` |
| `call <tool>` | any tool |

Tidewave also provides `browser_eval` and `create_design_canvas`, reachable through `call`. When Tidewave removes a tool, remove its command from the help and docs; `removedCommands` in `main.go` keeps a hint for anyone who types the old name.

If Tidewave renames or changes tool parameter schemas, check with `tidewave_cli tools` (or `tidewave_cli tools --json`).

## Commit Conventions

This repo uses [Conventional Commits](https://www.conventionalcommits.org/). Format:

```
<type>: <short summary>
```

Types: `feat`, `fix`, `docs`, `test`, `refactor`, `chore`

- Keep the subject line under 72 characters
- Use imperative mood ("add", "fix", not "added", "fixes")
- Body is optional — use it for context on *why*, not *what*

## Key Details

- Default path is `/tidewave/mcp` (not `/mcp`)
- No `initialize` handshake is needed; each command is one stateless POST
- Tidewave returns JSON-RPC errors (unknown tool `-32601`, invalid arguments `-32602`) with HTTP 400, and its host/origin/remote-IP rejections as plain-text HTTP 403. The client decodes both before checking the status.
- Tool errors come back as HTTP 200 with `isError: true`; the CLI prints them to stderr and exits 1
- `project_eval` returns exceptions as normal results (not `isError`). `eval` therefore sends the user's code as the first element of `arguments` to a wrapper (`eval.go`) with the undocumented `json: true`, which returns `{result, success, stdout, stderr}`, and exits 1 when `success` is false. Anything else in the response is an error with a pointer to `--plain`; the CLI never retries, since the code may have run. `eval --plain` and `call project_eval` send code unwrapped.
- `schemas` and `ash` also use `json: true` to get `{result, success, stdout, stderr}`
- Response body is capped at 10 MB; error bodies are truncated to 4 KB in messages
- Subcommand `--help` prints the full help to stdout and exits 0; usage errors print the error and a short usage line to stderr and exit 2
- `-` as the code, query or `--json` value reads stdin: at most 1 MB, and empty, whitespace-only or invalid UTF-8 input is a usage error that sends nothing
- HTTP client timeout is 60s; `eval --timeout` makes it the eval timeout + 15s (never below 60s), `call --timeout` sets it; both cap at one day
- Optional params are only included in the JSON payload when explicitly set
