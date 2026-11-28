# tidewave_cli

A Go CLI for [Tidewave](https://github.com/tidewave-ai/tidewave_phoenix) MCP tools. Wraps Tidewave's Elixir/Phoenix runtime introspection tools as simple shell commands.

Tracks Tidewave 0.9.x.

## Why?

Tidewave exposes MCP tools for interacting with a running Elixir application — eval, logs, docs, source location and SQL. These are normally accessed via MCP (Model Context Protocol) integration in editors and coding agents.

This CLI exists for situations where MCP isn't available:

- **Worktree agents** — the MCP port changes per worktree and can't be preconfigured
- **Non-MCP setups** — tools or agents that can run shell commands but don't support MCP
- **Quick terminal access** — faster than setting up an MCP client for a one-off query

Each command POSTs a JSON-RPC 2.0 request to the Tidewave server and prints the result.

## Install

Requires Go 1.24+.

```sh
git clone <repo-url>
cd tidewave_cli
go build -o tidewave_cli    # binary in the repo directory
# or
go install .                # installs to $(go env GOPATH)/bin
```

Put the binary on your `PATH` so agents can run `tidewave_cli`, for example `ln -s "$PWD/tidewave_cli" ~/.local/bin/tidewave_cli`.

## Skill Install (symlink workflow)

The repo ships a usage skill at `skills/tidewave-cli-usage/`. Symlink it so it stays in sync with the repo.

Claude Code:

```sh
ln -sfn /path/to/tidewave_cli/skills/tidewave-cli-usage ~/.claude/skills/tidewave-cli-usage
```

Codex:

```sh
mkdir -p ~/.codex/skills
ln -s ~/.codex/tidewave_cli/skills ~/.codex/skills/tidewave
```

Then restart Codex so it refreshes skill discovery. Detailed steps: [`.codex/INSTALL.md`](.codex/INSTALL.md).

## Usage

```
tidewave_cli [connection flags] <command> [flags] <arg>
```

Flags can go before or after the argument. Quote code and queries as a single argument; put `--` before an argument that starts with `-`.

### Commands

| Command | Description | Example |
|---------|-------------|---------|
| `eval` | Evaluate Elixir code | `tidewave_cli eval 'Enum.map(1..5, &(&1*2))'` |
| `logs` | Get application logs | `tidewave_cli logs --tail 20 --grep error` |
| `source` | Find source file location | `tidewave_cli source MyApp.Worker` |
| `docs` | Get module/function docs | `tidewave_cli docs "Phoenix.Controller.render/3"` |
| `sql` | Execute SQL via Ecto | `tidewave_cli sql 'SELECT * FROM users LIMIT 10'` |
| `schemas` | List Ecto schemas | `tidewave_cli schemas` |
| `ash` | List Ash domains and resources | `tidewave_cli ash` |
| `tools` | List the server's tools and parameters | `tidewave_cli tools` |
| `call` | Call any tool with JSON arguments | `tidewave_cli call project_eval --json '{"code": "1 + 1"}'` |

Tidewave 0.9 removed the tools behind `schemas` and `ash`, so the CLI runs the same discovery through `project_eval`. `call` reaches tools without a dedicated command, such as `browser_eval` (which needs a browser connected to the app), and any tools Tidewave adds later.

### Connection flags

All commands accept these, before or after the command:

| Flag | Env var | Default | Description |
|------|---------|---------|-------------|
| `--host` | `TIDEWAVE_HOST` | `localhost` | Server host |
| `--port` | `TIDEWAVE_PORT` | `4000` | Server port |
| `--path` | `TIDEWAVE_PATH` | `/tidewave/mcp` | MCP endpoint path |

IP addresses, `localhost` and `*.localhost` always work. Other hostnames must be allowed by the app: by default that is the Phoenix endpoint's configured host, or the hosts in Tidewave's `allowed_origins` when that option is set. Tidewave rejects anything else with HTTP 403, and the CLI prints the server's explanation.

### Timeouts

The CLI waits 60 seconds for a response. `eval --timeout <ms>` waits for the eval timeout plus 15 seconds, never less than 60 seconds. `call --timeout <ms>` sets the wait directly. Both accept up to one day.

### Exit codes

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | Tool error, server error or connection failure (message on stderr) |
| `2` | Usage error |

`eval` exits `0` when the evaluated code raises: the formatted exception is the result, as Tidewave returns it.

### Examples

```sh
# Evaluate Elixir code
tidewave_cli eval 'Enum.sum(1..100)'

# Evaluate with arguments
tidewave_cli eval 'Enum.map(arguments, &(&1 * 2))' --args '[1,2,3]'

# Get recent error logs
tidewave_cli logs --tail 50 --level error

# Find where a module or dependency is defined
tidewave_cli source MyApp.Accounts.User
tidewave_cli source dep:phoenix

# Look up documentation
tidewave_cli docs "Ecto.Changeset.cast/4"

# Run a parameterized SQL query
tidewave_cli sql 'SELECT * FROM users WHERE id = $1' --args '[1]'

# List all Ecto schemas
tidewave_cli schemas

# See which tools this Tidewave version has, then call one directly
tidewave_cli tools
tidewave_cli call get_docs --json '{"reference": "Enum.map/2"}'
tidewave_cli call browser_eval --json '{"action": "help"}' --raw

# Connect to a different port (e.g. worktree)
tidewave_cli --port 4001 eval '1 + 1'
# or
TIDEWAVE_PORT=4001 tidewave_cli eval '1 + 1'
```

## Testing

```sh
go test -v
```

Offline tests use a fake server. Integration tests need a running app and are skipped without one. See [`docs/TESTING.md`](docs/TESTING.md).

## Skill Contents

This repository ships the skill at:

- `skills/tidewave-cli-usage/SKILL.md`

Optional UI metadata is in:

- `skills/tidewave-cli-usage/agents/openai.yaml`

## Requirements

- A running Elixir/Phoenix application with [Tidewave](https://github.com/tidewave-ai/tidewave_phoenix) installed
- Go 1.24+ (build only — the binary has zero runtime dependencies)

## License

MIT
