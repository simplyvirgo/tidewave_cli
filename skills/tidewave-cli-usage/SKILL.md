---
name: tidewave-cli-usage
description: For Elixir/Phoenix/Ash development against a running dev server, from the shell. Provides tidewave_cli commands for live code evaluation, module navigation, SQL execution, schema introspection, and documentation access. Use when Tidewave MCP tools are unavailable, or in a worktree, where the port and the server behind it may belong to another checkout.
---

# tidewave_cli

`tidewave_cli` talks to Tidewave, the MCP server inside a running Phoenix app. `tidewave_cli <command> --help` shows each command's flags, examples and notes.

## 1. Find the app's server

The app you are working in tells you its port. Check, in order: the Tidewave URL in `.mcp.json`; a port in `CLAUDE.md`/`AGENTS.md`; `grep -E '^(export )?PORT=' .env .envrc` (read nothing else from those files: they hold credentials) or the `PORT=` you started the server with; `http: [port: ...]` in `config/dev.exs`/`config/runtime.exs`; otherwise 4000.

Pass the port on every command, `tidewave_cli --port <port> ...`: many agent shells don't keep an `export TIDEWAVE_PORT` between commands, and without it the CLI uses 4000. The examples below leave `--port` out.

**Confirm the server runs your checkout.** These files are committed, so every worktree names the same port, which may be serving another checkout:

```sh
server_dir=$(tidewave_cli --port <port> eval 'IO.puts(File.cwd!()); IEx.dont_display_result()') &&
  [ -n "$server_dir" ] &&
  server_root=$(git -C "$server_dir" rev-parse --show-toplevel) &&
  my_root=$(git rev-parse --show-toplevel) &&
  [ "$server_root" = "$my_root" ] && echo "server runs this checkout"
```

If it doesn't print that, start a server for your checkout on a free port as the project's docs say, or ask the user. Outside git, compare `server_dir` with `pwd -P` of the project root. If the repository holds several apps, also check that `server_dir` is your app's directory.

Connection refused: check the address, then start the server per the project's docs or ask the user. Tidewave MCP tools in your session are fine to use instead, but only if their URL is this server.

## 2. Commands

| Command | Use |
|---------|-----|
| `eval '<code>'` | Evaluate Elixir in the running app; `--args '[...]'` becomes `arguments`; `eval -` reads stdin |
| `source <ref>` | File and line of `Module`, `Module.fun/arity`, or `dep:package` |
| `docs <ref>` | Docs for `Module`, `Module.fun/arity` or `c:Mod.callback/arity` |
| `sql '<query>'` | Run SQL on the app's repo; `$1` params via `--args`; `sql -` reads stdin |
| `logs` | Recent log entries; `--tail`, `--level error`, `--grep <regex>` |
| `schemas` / `ash` | List Ecto schemas / Ash domains and resources |
| `tools` / `call <tool> --json '{...}'` | List the server's tools; call one without a dedicated command; `--json -` reads stdin |

Quote code as one argument; code starting with `-` goes after `--`. For multi-line code use a quoted heredoc:

```sh
tidewave_cli eval - <<'EOF'
user = MyApp.Accounts.get_user!(1)
MyApp.Accounts.change_user(user).valid?
EOF
```

Exit codes: `0` success; `1` the code raised, or a tool, server or connection error; `2` usage error.

## 3. When to use it

- Use `eval` instead of `mix run -e`, `iex` or scratch scripts to explore and check behaviour. Tests, compile, format, migrations and deps stay as `mix` in the shell.
- Use `source` when you know the name; grep for usages and text. Use `docs` rather than reading source for documentation.
- IEx helpers work in eval: `exports/1`, `h/1`, `i/1`, `t/1`, `b/1`. For Ash, inspect with `Ash.Resource.Info.attributes/1`, `actions/1`, `relationships/1`.

## 4. Safety

This is the developer's live dev environment and database. Stay read-only unless the task needs a write; ask before deletes, mass updates, sending email or jobs, or anything hard to undo. Avoid long-blocking code; eval times out after 30 seconds unless you pass `--timeout <ms>`. Modules and processes you define stay in the app until it restarts.

## 5. Reading eval output

- The result is inspected: collections are cut at 50 items, strings print quoted and are cut at 4096 characters (`"..." <> ...`), and non-text binaries show as `<<...>>`. `--limit <n>` raises the item limit; `--limit infinity` lifts both limits.
- For text without quotes and escapes, such as a long multi-line string, print it and hide the result: `IO.puts(text); IEx.dont_display_result()`. Otherwise, when the code prints, the output has an `IO:` section followed by `Result:` (`:ok` after `IO.puts`). Avoid `IO.inspect`: it prints the value under `IO:` and again, truncated, as `Result:`.
- If the code raises, throws or doesn't compile, eval exits 1 with the error on stderr; earlier output, including a compile error's diagnostic (`undefined variable "foo"`), stays on stdout.
- `tidewave_cli:<N>` in a trace or diagnostic is line N of your code; frames below the first `deps/tidewave/.../eval.ex` frame are Tidewave's evaluator.
- Rarely, a result Tidewave can't encode (such as an exception message that isn't valid UTF-8) comes back as an error alone, and earlier output is lost.
- `--plain` shows exactly what an MCP client would get: the code is sent as written and Tidewave's raw output is printed with the app's inspect settings. It exits 0 even when the code raises.

## 6. Code reloading

Before each eval, Tidewave recompiles changed files. If that fails, the error goes to the server's console, not to eval, and eval runs the old code or finds the module missing. If a result looks stale or a module is missing after an edit, run `mix compile` to see the error.

## 7. SQL

- Only 50 rows are shown, but the query runs in full: put a `LIMIT` in the SQL.
- UUIDs come back as 16-byte binaries: select `id::text` (PostgreSQL).
- Pass values as parameters: `sql 'SELECT * FROM users WHERE id = $1' --args '[42]'`. `--repo` picks a repo other than the first.

## 8. Connection details

- `--port`, `--host` and `--path` override `TIDEWAVE_PORT`, `TIDEWAVE_HOST` and `TIDEWAVE_PATH`.
- IP addresses, `localhost` and `*.localhost` always work; other hostnames get HTTP 403 unless the app allows them, and the server's message names the setting.
