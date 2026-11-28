package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Tidewave 0.9 removed the get_ecto_schemas and get_ash_resources tools.
// `schemas` and `ash` run the same discovery through project_eval instead,
// ported from the removed tools (tidewave_phoenix 292c316^).
//
// Each snippet evaluates to %{"ok" => boolean, "text" => string}. The CLI
// sends `json: true`, so project_eval returns
// {"result": <that map>, "success": bool, "stdout": ..., "stderr": ...}.

// projectAppsSnippet binds `apps` to the project's OTP apps, using the same
// discovery Ecto uses for mix tasks (umbrella-aware).
const projectAppsSnippet = `
apps =
  if apps_paths = Mix.Project.apps_paths() do
    Enum.filter(Mix.Project.deps_apps(), &is_map_key(apps_paths, &1))
  else
    [Mix.Project.config()[:app]]
  end
`

const schemasSnippet = projectAppsSnippet + `
apps = Enum.uniq(apps ++ Application.get_env(:tidewave, :extra_apps, []))
build_path = Mix.Project.build_path()
root = Application.get_env(:tidewave, :root, File.cwd!())

listings =
  for app <- apps do
    ebin = Path.join(build_path, "lib/#{app}/ebin")
    {ebin, File.ls(ebin)}
  end

modules =
  for {_ebin, {:ok, files}} <- listings,
      file <- files,
      String.ends_with?(file, ".beam") do
    file |> String.trim_trailing(".beam") |> String.to_atom()
  end

source_location =
  if Code.ensure_loaded?(Tidewave.MCP.Tools.Source) and
       function_exported?(Tidewave.MCP.Tools.Source, :get_source_location, 1) do
    &Tidewave.MCP.Tools.Source.get_source_location(%{"reference" => inspect(&1)})
  else
    fn module ->
      case module.module_info(:compile)[:source] do
        nil -> :error
        source -> {:ok, Path.relative_to(List.to_string(source), root)}
      end
    end
  end

lines =
  for module <- Enum.sort(Enum.uniq(modules)),
      Code.ensure_loaded?(module),
      function_exported?(module, :__changeset__, 0) do
    # Same location format as get_source_location (path:defmodule line),
    # which the removed tool used too.
    location =
      case source_location.(module) do
        {:ok, location} -> " at #{location}"
        _ -> ""
      end

    spark =
      if function_exported?(module, :spark_is, 0),
        do: " (#{inspect(module.spark_is())})",
        else: ""

    "* #{inspect(module)}#{location}#{spark}"
  end

failed =
  for {ebin, {:error, reason}} <- listings,
      do: "  #{Path.relative_to(ebin, root)}: #{:file.format_error(reason)}"

cond do
  failed != [] ->
    %{"ok" => false, "text" => Enum.join(["Could not list compiled modules for every project app:" | failed], "\n")}

  lines == [] ->
    %{"ok" => false, "text" => "No Ecto schemas found in the project"}

  true ->
    %{"ok" => true, "text" => Enum.join(lines, "\n")}
end
`

const ashSnippet = projectAppsSnippet + `
if Code.ensure_loaded?(Ash.Info) do
  results =
    for app <- apps,
        {domain, resources} <- apply(Ash.Info, :domains_and_resources, [app]) do
      resource_list = Enum.map_join(resources, "\n", &"    - #{inspect(&1)}")
      "* #{inspect(domain)}\n#{resource_list}"
    end

  case results do
    [] -> %{"ok" => false, "text" => "No Ash domains or resources found in the project"}
    results -> %{"ok" => true, "text" => Enum.join(results, "\n\n")}
  end
else
  %{"ok" => false, "text" => "Ash is not loaded in this project"}
end
`

// snippetOutput interprets project_eval's json: true response for a snippet.
// It returns the text to print and whether it is a success.
func snippetOutput(text string) (string, bool) {
	var out struct {
		Result  json.RawMessage `json:"result"`
		Success bool            `json:"success"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil || len(out.Result) == 0 {
		return "unexpected project_eval output (does this Tidewave version support `json: true`?):\n" + text, false
	}
	if !out.Success {
		// On an exception, result is the formatted error string.
		var msg string
		if json.Unmarshal(out.Result, &msg) != nil {
			msg = string(out.Result)
		}
		return msg, false
	}
	var r struct {
		OK   bool   `json:"ok"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(out.Result, &r); err != nil {
		return "unexpected snippet result: " + string(out.Result), false
	}
	return r.Text, r.OK
}

func runSnippet(e env, c *conn, snippet string) int {
	result, err := CallToolResult(c.url(), "project_eval", map[string]any{
		"code": strings.TrimSpace(snippet),
		"json": true,
	}, defaultHTTPTimeout)
	if err != nil {
		fmt.Fprintf(e.stderr, "Error: %v\n", err)
		return 1
	}
	if result.IsError {
		fmt.Fprintln(e.stderr, result.Text())
		return 1
	}
	text, ok := snippetOutput(result.Text())
	text = strings.TrimRight(text, "\n") + "\n"
	if !ok {
		fmt.Fprint(e.stderr, text)
		return 1
	}
	fmt.Fprint(e.stdout, text)
	return 0
}
