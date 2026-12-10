# mcpcheck

Headless checker for MCP servers: runs the stdio handshake, lints tool schemas, and exits non-zero on problems.

Many people write MCP servers, but there is no quick offline way to confirm that a server finishes the initialize / tools/list handshake and that its tool schemas will be accepted by clients. Authors usually find out when Claude Desktop or Cursor fails to connect with a vague error, and the Inspector UI cannot run in a pre-commit hook or a CI job.
