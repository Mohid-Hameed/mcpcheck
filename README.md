# mcpcheck

Headless checker for MCP servers: runs the stdio handshake, lints tool schemas, and exits non-zero on problems.

## The problem

Many people now write MCP servers, but there is no quick offline way to confirm that a server finishes the `initialize` / `tools/list` handshake and that its tool schemas will be accepted by clients. Authors usually find out when Claude Desktop or Cursor fails to connect and shows a vague error, or they click through the Node-based Inspector UI. Neither works in a pre-commit hook or a CI job.

mcpcheck is a single Go binary. It starts the server as a child process over stdio, runs the handshake with timeouts, lists every tool (following pagination), applies static lint rules to each `inputSchema`, and prints a text or JSON report with an exit code CI can use. It can also lint a saved `tools/list` JSON file without starting anything, and it can check every server in an `mcpServers` config file.

## How it works

The Go module is split into small internal packages. The standard library is the only dependency.

- `internal/jsonrpc`: newline-delimited JSON-RPC 2.0 framing over an `io.Reader` / `io.Writer`. It writes requests, reads responses, matches ids, and records any non-JSON lines it skips.
- `internal/client`: runs the MCP session on top of the framing: `initialize`, then `notifications/initialized`, then `tools/list` with cursor pagination, with a timeout on each step. It returns a session result (serverInfo, protocolVersion, tools, protocol findings).
- `internal/proc`: starts the server command with `os/exec`, wires stdin/stdout to the client, captures the last lines of stderr, and kills the process when the session ends or times out.
- `internal/lint`: takes a list of tools and returns findings (`Level`, `Rule`, `Tool`, `Message`), with one function per rule. It does no I/O, so it serves both live runs and offline file lint.
- `internal/report`: turns findings plus the session into text or JSON and works out the exit code.
- `internal/config`: parses `mcpServers` JSON files.
- `cmd/mcpcheck`: the CLI, with the subcommands `run`, `lint` and `config`.
- `internal/fakemcp`: a fake MCP server with modes `good`, `warn`, `bad`, `noisy`, `paged`, `hang` and `crash`. Tests call its `Serve(mode, r, w)` function in-process through `io.Pipe`, and `cmd/fakemcp` wraps it as a real binary for demos.

```mermaid
flowchart LR
  CLI[cmd/mcpcheck] -->|run| P[proc: spawn child]
  CLI -->|config| C[config: mcpServers file] --> P
  CLI -->|lint file| L[lint rules]
  P --> CL[client: initialize / tools/list / paging]
  CL --> J[jsonrpc framing]
  J <-->|stdio| S[(MCP server / fakemcp)]
  CL --> L
  CL --> R[report: text / json / exit code]
  L --> R
```

### Data flow

1. `run` (or each entry in `config`) starts the server command through `proc`.
2. `client` sends `initialize`, then `notifications/initialized`, then `tools/list`, following `nextCursor` until the list is complete. Each step has its own timeout (`--timeout`).
3. `jsonrpc` matches response ids and records stdout lines that are not JSON.
4. The collected tools go to `lint`, which returns findings. The client adds protocol findings (stdout noise, mismatched ids, unknown protocol version, missing serverInfo).
5. `report` prints text or JSON and computes the exit code. The child process is killed when the session ends or times out.

`lint <file>` skips steps 1 to 3 and feeds the tools from the file straight into the same rules.

### Exit codes

| Code | Meaning |
| ---- | ------- |
| 0 | The server was checked and lint found no errors (warnings do not change the code). |
| 1 | The server was checked and lint found at least one error. |
| 2 | The server could not be checked: bad usage, the command did not start, or the handshake failed or timed out. |

### Trade-offs

- It only speaks stdio. It does not connect to HTTP servers.
- The lint rules are static. They check schema shape, not whether a tool behaves correctly when called.
- Each step has a timeout, so a slow server can fail a check on a loaded CI machine. Raise `--timeout` if needed.
- Warnings never change the exit code, so a server with only warnings passes.

## What's different

| | mcpcheck | `@modelcontextprotocol/inspector` | Client logs (Claude Desktop, Cursor) | Ad hoc JSON-RPC scripts |
| --- | --- | --- | --- | --- |
| Runtime | One Go binary | Node | The client app | Whatever the script uses |
| Interface | CLI, text or JSON | Interactive browser UI | Log files | Per project |
| Usable in pre-commit or CI | Yes, with exit codes | No | No | Only if the script sets exit codes |
| When you see problems | Before publishing | While you click through it | After a failed connect | Depends on the script |
| Schema lint rules | Fixed set, run automatically | Not run automatically | None | Usually none |
| Per-step timeouts and pagination | Yes | Not part of this comparison | Not applicable | Written per script, often skipped |
| Lint a saved `tools/list` file with no process | Yes | No | No | Not by default |
| Check every server in an `mcpServers` file | Yes | No | Not applicable | Not by default |

The lint rules cover tool name length and charset, duplicate names, a root type other than `object`, required keys missing from `properties`, arrays with no `maxItems`, and missing descriptions. The protocol checks cover non-JSON noise on stdout, responses with mismatched ids, an unknown `protocolVersion`, a missing `serverInfo`, and hangs caught by per-step timeouts.

## Quickstart

### Install

Requires Go. The steps are the same on macOS and Linux.

```
git clone <repository-url> mcpcheck
cd mcpcheck
go mod download
```

Run it from the checkout with `go run ./cmd/mcpcheck ...`, or build the binary with `go build -o mcpcheck ./cmd/mcpcheck`.

### Check a live server

```
mcpcheck run [--timeout 10s] [--format text|json] -- <cmd> [args...]
```

`--timeout` applies to each step. Everything after `--` is the server command and its arguments.

```
$ go run ./cmd/mcpcheck run -- go run ./cmd/fakemcp -mode good
server: fakemcp 0.1.0 (protocol 2025-06-18)
handshake ok: 3 tools
  - echo
  - add
  - search
0 errors, 0 warnings
```

Warnings are listed but do not change the exit code:

```
$ go run ./cmd/mcpcheck run -- go run ./cmd/fakemcp -mode warn
server: fakemcp 0.1.0 (protocol 2025-06-18)
handshake ok: 3 tools
  - echo
  - add
  - search
warning array-unbounded search: array property "tags" has no maxItems
warning description-missing search: property "limit" has no description
0 errors, 2 warnings
```

Output on stdout that is not JSON is reported:

```
$ go run ./cmd/mcpcheck run -- go run ./cmd/fakemcp -mode noisy
server: fakemcp 0.1.0 (protocol 2025-06-18)
handshake ok: 3 tools
  - echo
  - add
  - search
warning stdout-noise -: server wrote non-JSON to stdout: "starting fakemcp..."
0 errors, 1 warnings
```

If the process exits early, a step times out, or the server returns a JSON-RPC error, mcpcheck prints `handshake failed at <step>: <reason>` followed by the last 20 stderr lines, and exits with code 2.

### JSON report

```
$ go run ./cmd/mcpcheck run --format json -- go run ./cmd/fakemcp -mode good
{
  "ok": true,
  "server": {
    "name": "fakemcp",
    "version": "0.1.0",
    "protocolVersion": "2025-06-18"
  },
  "tools": [
    "echo",
    "add",
    "search"
  ],
  "findings": [],
  "failure": null
}
```

`--format json` prints one JSON document on stdout, also when the handshake fails. In that case `ok` is false, `server` has empty fields, and `failure` is `{"step": ..., "reason": ..., "skippedStdout": [...], "stderr": [...]}`. `step` is empty when the error is not tied to one step. `skippedStdout` holds the non-JSON lines the server wrote to stdout, and `stderr` holds its last 20 stderr lines; both are always arrays.

Usage errors (unknown flag, bad `--format`, non-positive `--timeout`, missing command) and a command that fails to start print nothing on stdout. They write a message to stderr and exit with code 2. If the report cannot be written, mcpcheck says so on stderr and exits with code 2.

### Lint a saved tools/list file

No process is started. The same rules run on the file.

```
$ go run ./cmd/mcpcheck lint examples/tools-clean.json
3 tools
  - read_file
  - search_files
  - current_time
0 errors, 0 warnings
```

### Check every server in a config file

```
$ go run ./cmd/mcpcheck config examples/mcp.json
== fake-good ==
server: fakemcp 0.1.0 (protocol 2025-06-18)
handshake ok: 3 tools
  - echo
  - add
  - search
0 errors, 0 warnings

== fake-warn ==
server: fakemcp 0.1.0 (protocol 2025-06-18)
handshake ok: 3 tools
  - echo
  - add
  - search
warning array-unbounded search: array property "tags" has no maxItems
warning description-missing search: property "limit" has no description
0 errors, 2 warnings

2/2 servers ok
```

### Demo server

`cmd/fakemcp` is a fake server for demos and tests. Its `-mode` flag takes `good`, `warn`, `bad`, `noisy`, `paged`, `hang` or `crash`. For example, `hang` never answers `tools/list` and `crash` exits after `initialize`.

### Not yet implemented

Nothing planned for this version is missing.

## Project structure and tests

```
cmd/
  mcpcheck/     CLI: run, lint, config
  fakemcp/      fake MCP server binary for demos
internal/
  jsonrpc/      newline-delimited JSON-RPC framing
  client/       initialize, tools/list, pagination, timeouts
  proc/         child process management
  lint/         schema lint rules
  report/       text and JSON output, exit codes
  config/       mcpServers file parsing
  fakemcp/      in-process fake server with modes
examples/       mcp.json, tools-clean.json, tools-bad.json
```

Run the tests with:

```
go test ./...
```

## About

This project was planned and built by an autonomous multi-agent pipeline (AutonomousLab) under the owner's account.
