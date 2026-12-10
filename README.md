# mcpcheck

Headless checker for MCP servers: runs the stdio handshake, lints tool schemas, and exits non-zero on problems.

Many people write MCP servers, but there is no quick offline way to confirm that a server finishes the initialize / tools/list handshake and that its tool schemas will be accepted by clients. Authors usually find out when Claude Desktop or Cursor fails to connect with a vague error, and the Inspector UI cannot run in a pre-commit hook or a CI job.

## Usage

Run the stdio handshake against a server command:

```
mcpcheck run [--timeout 10s] [--format text|json] -- <cmd> [args...]
```

mcpcheck starts the command, sends `initialize` (protocol 2025-06-18), sends `notifications/initialized`, then calls `tools/list` and follows pagination. `--timeout` applies to each step.

```
$ mcpcheck run -- go run ./cmd/fakemcp -mode good
server: fakemcp 0.1.0 (protocol 2025-06-18)
handshake ok: 3 tools
  - echo
  - add
  - search
```

If the process exits early, a step times out, or the server returns a JSON-RPC error, mcpcheck prints `handshake failed at <step>: <reason>` followed by the last 20 stderr lines, and exits with code 2.

## JSON report

`--format json` prints one JSON document on stdout, also when the handshake fails. Usage errors (unknown flag, bad `--format`, non-positive `--timeout`, missing command) and a command that fails to start print nothing on stdout; they write a message to stderr and exit with code 2. If the report cannot be written, mcpcheck reports that on stderr and exits with code 2.

```json
{
  "ok": true,
  "server": {"name": "fakemcp", "version": "0.1.0", "protocolVersion": "2025-06-18"},
  "tools": ["echo", "add", "search"],
  "findings": [{"level": "warning", "rule": "...", "tool": "...", "message": "..."}],
  "failure": null
}
```

On a handshake failure `ok` is false, `server` has empty fields, and `failure` is `{"step": ..., "reason": ..., "skippedStdout": [...], "stderr": [...]}`. `step` is empty when the error is not tied to one step. `skippedStdout` holds the non-JSON lines the server wrote to stdout (for example a startup banner), and `stderr` holds its last 20 stderr lines; both are always arrays.

## Exit codes

| Code | Meaning |
| ---- | ------- |
| 0 | The server was checked and lint found no errors (warnings do not change the code). |
| 1 | The server was checked and lint found at least one error. |
| 2 | The server could not be checked: bad usage, the command did not start, or the handshake failed or timed out. |

`cmd/fakemcp` is a fake server for demos: `-mode good` completes the handshake, `-mode hang` never answers `tools/list`, and `-mode crash` exits after `initialize`.
