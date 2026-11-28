---
name: tidewave-cli-usage
description: For Elixir/Phoenix/Ash development in worktree or non-MCP contexts. Provides CLI commands (via tidewave_cli) for live code evaluation, module navigation, SQL execution, schema introspection, and documentation access. Use when MCP tools are unavailable or port changes per worktree.
---

## Tidewave CLI — Elixir Runtime Tools

### When to Use

Use `tidewave_cli` when Tidewave MCP tools are not available in the session (worktree agents, non-MCP setups, or when the port changes per worktree). It talks to the Tidewave server inside the running Phoenix app.

### Preflight

- `command -v tidewave_cli`
- `tidewave_cli --version`
- Connectivity check: `tidewave_cli tools --port 4001` (lists the tools this server provides)

### Command Syntax

`tidewave_cli [connection flags] <command> [flags] <arg>`

- Flags can go before or after the argument: `tidewave_cli eval 'Enum.sum(arguments)' --args '[1,2,3]'`
- Connection flags can go before or after the command: `tidewave_cli --port 4001 schemas` or `tidewave_cli schemas --port 4001`
- Quote code and queries as one argument. If code starts with `-`, put `--` before it: `tidewave_cli eval -- '-1 + 2'`

### Available Commands

| Command | Description | Usage |
|---------|-------------|-------|
| `eval` | Evaluate Elixir code | `tidewave_cli eval '<code>' [--args '[1,2]'] [--timeout 5000]` |
| `logs` | Get application logs | `tidewave_cli logs [--tail 20] [--grep pattern] [--level error]` |
| `source` | Find module source location | `tidewave_cli source MyApp.Worker` |
| `docs` | Get module/function docs | `tidewave_cli docs "Phoenix.Controller.render/3"` |
| `sql` | Execute SQL queries | `tidewave_cli sql 'SELECT * FROM users' [--args '[1]'] [--repo MyApp.Repo]` |
| `schemas` | List Ecto schemas | `tidewave_cli schemas` |
| `ash` | List Ash domains and resources | `tidewave_cli ash` |
| `tools` | List the server's tools and parameters | `tidewave_cli tools [--json]` |
| `call` | Call any tool with JSON arguments | `tidewave_cli call <tool> --json '{...}' [--raw] [--timeout 60000]` |

`schemas` and `ash` run a discovery snippet through `eval`; Tidewave no longer has dedicated tools for them.

### Connection Flags

All commands accept `--port` (default: 4000 or `TIDEWAVE_PORT`), `--host` (default: localhost or `TIDEWAVE_HOST`), `--path` (default: /tidewave/mcp or `TIDEWAVE_PATH`).

### Exit Codes

- `0` success
- `1` tool error, server error, or connection failure (message on stderr)
- `2` usage error

`eval` exits `0` even when the evaluated code raises; the exception and stacktrace are the output. Check the output, not just the exit code.

### Tool Usage Hierarchy

#### 1. Code Evaluation — ALWAYS Use tidewave_cli eval

**NEVER use Bash to run Elixir code!** Instead:

- WRONG: `bash: mix run -e "IO.inspect(MyModule.function())"`
- RIGHT: `bash: tidewave_cli eval 'IO.inspect(MyModule.function())'`

Test function behavior, explore modules, access IEx helpers, capture IO output, pass arguments with `--args`, set a custom timeout for long-running operations with `--timeout` (milliseconds; the CLI waits that long plus 15s, at least 60s).

#### 2. Source Code Navigation — tidewave_cli source First

Before using Grep/Glob/Read for Elixir code:

- `tidewave_cli source MyApp.Worker` — find exact file path
- `tidewave_cli source "dep:phoenix"` — find dependency source
- `tidewave_cli docs MyModule.function/2` — get docs without reading files
- `tidewave_cli docs "c:GenServer.init/1"` — get callback docs

- WRONG: `grep: pattern: "defmodule Worker"`
- RIGHT: `bash: tidewave_cli source MyApp.Worker`

#### 3. Database Operations — Direct SQL

- `tidewave_cli schemas` — list all Ecto schemas first
- `tidewave_cli sql 'SELECT * FROM users LIMIT 10'` — run SQL directly
- `tidewave_cli sql 'SELECT * FROM users WHERE id = $1' --args '[1]'` — parameterized
- Uses the first configured Ecto repo; use `--repo` only to target a specific one

#### 4. Ash Resources

- `tidewave_cli ash` — list domains and their resources
- Then introspect with eval: `tidewave_cli eval 'Ash.Resource.Info.attributes(MyApp.MyResource)'`, `Ash.Resource.Info.actions/1`, `Ash.Resource.Info.relationships/1`, `Spark.extensions/1`

#### 5. Error Diagnosis

- `tidewave_cli logs --tail 20 --grep "error"` — recent error logs

#### 6. Other Tools

- `tidewave_cli tools` — see what this Tidewave version provides
- `tidewave_cli call <tool> --json '{...}'` — call a tool that has no dedicated command
- `--raw` prints the full MCP result as JSON, including non-text content such as images

### Workflow Patterns

#### Understanding a Module
1. `tidewave_cli docs MyModule`
2. `tidewave_cli source MyModule`
3. `tidewave_cli eval 'exports(MyModule)'`
4. Read file if needed

#### Testing Code Changes
1. `tidewave_cli eval 'MyModule.new_function(:test) |> IO.inspect()'`
2. Verify behavior
3. Modify file

#### Database Work
1. `tidewave_cli schemas`
2. `tidewave_cli sql 'SELECT * FROM table LIMIT 10'`
3. `tidewave_cli eval 'MyApp.Repo.all(MySchema)'`

#### Debugging Issues
1. `tidewave_cli logs --tail 50 --grep "error"`
2. `tidewave_cli source MyApp.ProblematicModule`
3. `tidewave_cli eval 'reproduce_issue()'`

### IEx Helpers Available in eval

- `h(Module)` — get help for a module
- `exports(Module)` — list all exported functions
- `i(value)` — inspect data structure info
- `t(Module)` — show types defined in module
- `b(Module)` — show behaviours module implements

### Common Mistakes to Avoid

- Don't use `bash` to run `mix` commands for code evaluation — use `tidewave_cli eval`
- Don't use `grep` to find module definitions when you know the module name — use `tidewave_cli source`
- Don't read entire files to find function documentation — use `tidewave_cli docs`
- Don't run `iex` in bash — use `tidewave_cli eval`
- Don't search the file system for Ecto schemas — use `tidewave_cli schemas` first

### Database Query Gotchas

- UUIDs return as 16-byte binaries — cast with `::text` (PostgreSQL)
- Results limited to 50 rows — use LIMIT/OFFSET
- Use parameterized queries: `tidewave_cli sql 'SELECT * FROM users WHERE id = $1' --args '[123]'`

### Port and Host Configuration

In worktree scenarios, the Phoenix server may run on a different port. Set it with:
- `--port 4001` on each command
- `export TIDEWAVE_PORT=4001` for the session
- Optional session defaults: `export TIDEWAVE_HOST=localhost` and `export TIDEWAVE_PATH=/tidewave/mcp`

IP addresses, `localhost` and `*.localhost` always work. Other hostnames get HTTP 403 unless the app allows them (the Phoenix endpoint's host by default, or Tidewave's `allowed_origins` when set); the CLI prints the server's message, which names the option to set.
