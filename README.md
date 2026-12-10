# mcpcheck

Headless checker for MCP servers: runs the stdio handshake, lints tool schemas, and exits non-zero on problems.

Many people write MCP servers, but there is no quick offline way to confirm that a server finishes the initialize / tools/list handshake and that its tool schemas will be accepted by clients. Authors usually find out when Claude Desktop or Cursor fails to connect with a vague error, and the Inspector UI cannot run in a pre-commit hook or a CI job.

## Usage

Run the stdio handshake against a server command:

```
mcpcheck run [--timeout 10s] -- <cmd> [args...]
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

`cmd/fakemcp` is a fake server for demos: `-mode good` completes the handshake, `-mode hang` never answers `tools/list`, and `-mode crash` exits after `initialize`.
