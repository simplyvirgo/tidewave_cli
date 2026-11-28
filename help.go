package main

// Help text shown by `tidewave_cli <command> --help`, after the flags.

const connectionLine = "Connection: --host, --port, --path (env TIDEWAVE_HOST, TIDEWAVE_PORT, TIDEWAVE_PATH; default localhost:4000/tidewave/mcp)"

const evalHelp = `Examples:
  tidewave_cli eval 'Enum.sum(arguments)' --args '[1, 2, 3]'
  tidewave_cli eval 'MyApp.Repo.aggregate(MyApp.Accounts.User, :count)'
  tidewave_cli eval - <<'EOF'
  user = MyApp.Accounts.get_user!(1)
  MyApp.Accounts.change_user(user).valid?
EOF

Notes:
  - Pass - as the code to read it from stdin, e.g. from a quoted heredoc.
  - The result is inspected: lists and maps are cut at 50 items, strings at
    4096 characters, and strings print quoted. --limit <n> changes only the
    item limit; --limit infinity shows it all. IO.puts prints text as is.
  - If the code raises, throws or fails to compile, eval exits 1, prints the
    error to stderr and keeps any earlier output on stdout.
    tidewave_cli:<N> in a stacktrace or diagnostic is line N of your code.
  - Before each eval Tidewave recompiles changed files. If that fails, the
    compile error goes to the server's console and eval runs the old code;
    run mix compile to see it.
  - Code that starts with - goes after --: tidewave_cli eval -- '-1 + 2'
`

const logsHelp = `Examples:
  tidewave_cli logs --tail 50
  tidewave_cli logs --level error
  tidewave_cli logs --grep 'timeout|econnrefused'

Notes:
  - Logs caused by Tidewave's own tool calls are left out.
`

const sourceHelp = `Examples:
  tidewave_cli source MyApp.Accounts
  tidewave_cli source MyApp.Accounts.get_user/1
  tidewave_cli source dep:phoenix

Notes:
  - A reference is Module, Module.function or Module.function/arity, or
    dep:package for a dependency's directory.
  - Works for the project and its dependencies, not for Elixir itself.
`

const docsHelp = `Examples:
  tidewave_cli docs Phoenix.Controller.render/3
  tidewave_cli docs Ecto.Changeset
  tidewave_cli docs c:GenServer.handle_call/3

Notes:
  - A reference is Module, Module.function or Module.function/arity; prefix
    c: for a callback.
`

const sqlHelp = `Examples:
  tidewave_cli sql 'SELECT id::text, email FROM users ORDER BY id LIMIT 10'
  tidewave_cli sql 'SELECT * FROM users WHERE id = $1' --args '[42]'
  tidewave_cli sql - < query.sql

Notes:
  - Only the first 50 rows are shown, but the query runs in full: put a
    LIMIT in the SQL, and page with LIMIT and OFFSET.
  - UUID columns come back as 16-byte binaries; select id::text (PostgreSQL).
  - Pass - as the query to read it from stdin.
`

const schemasHelp = `Examples:
  tidewave_cli schemas

Notes:
  - Each line is "* Module at path:line", with the Ash resource type in
    parentheses for Ash resources that are also Ecto schemas.
  - Runs a discovery snippet through project_eval.
`

const ashHelp = `Examples:
  tidewave_cli ash

Notes:
  - Each domain is listed with its resources below it. Inspect a resource
    with eval, e.g. Ash.Resource.Info.attributes(MyApp.Blog.Post).
  - Runs a discovery snippet through project_eval.
`

const toolsHelp = `Examples:
  tidewave_cli tools
  tidewave_cli tools --json

Notes:
  - Each line is tool(param: type, ...); ? marks an optional parameter.
  - Use call to run a tool that has no command of its own.
`

const callHelp = `Examples:
  tidewave_cli call browser_eval --json '{"action": "help"}'
  tidewave_cli call get_logs --json '{"tail": 5}' --raw
  echo '{"code": "1 + 1"}' | tidewave_cli call project_eval --json -

Notes:
  - Run tidewave_cli tools for the tool names and their parameters.
  - Arguments go to the tool exactly as given; call project_eval gets none of
    eval's wrapping.
  - --raw prints the full result, including images and other non-text content.
`
