# Local execution dependencies

`Environment` groups a workspace's filesystem, shell execution, native
processes, and background jobs. `Local` delegates to the existing `shell`,
`fsext`, and `os/exec` implementations. It does not introduce a separate
process, remote transport, new configuration, or a wire protocol.

An app receives its environment through `app.WithEnvironment`. The default
is local. The app passes the same environment to its coordinator and hook
runner, and uses it for user-entered shell commands, job counts, and job
cleanup. The coordinator binds it to tool calls, including subagent tools.

File tools accept the environment at construction through their
`New*ToolWithEnvironment` constructors. They resolve the initial root once,
as before, and bind the same environment for each call. The original
constructors continue to select local execution. Editor `Host` overlays
remain authoritative where they were before; their disk fallback now uses
the selected filesystem.

`LocalJobs` wraps the existing singleton background shell manager. Owners,
session-tree scoping, quotas, ordering, completion claims, retention, and
cancellation are unchanged. `Job` hides the concrete background shell
while exposing the operations used by tools and completion reports.

`ProcessRunner` supports the native ripgrep path without converting argv
to shell source. Local discovery remains cached, and the existing streaming
and exit-status handling are retained.

These are local dependency interfaces, not a complete remote-workspace
contract. Startup/configuration and skill discovery, prompt Git metadata,
LSP/MCP services, interactive terminal ownership, and output artifacts still
use their existing local infrastructure. Paths retain local semantics, and
shell options still contain in-process callbacks. Remote support must
address those boundaries explicitly rather than serialize these types.
