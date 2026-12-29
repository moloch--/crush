---
title: Environments
summary: Name local project directories and switch between them in the TUI.
description: Configure local environment profiles with crushrc or JSON, including relative directory resolution, aliases, and profile switching.
tags: environment, profiles, working directory, cwd
---

Environment profiles give local project directories names you can select in
the command palette. Put shared profiles in your global `crushrc` to make
them available when you start Crush in different projects.

```text
Usage:
  environment NAME --cwd PATH

Flags:
  --cwd PATH   Local project directory (required)
```

<code-group>

```bash title="crushrc"
environment backend --cwd ~/projects/backend
environment frontend --cwd "~/projects/frontend app"
environment sibling --cwd ../sibling
```

```json title="crush.json"
{
  "environments": {
    "backend": { "working_dir": "~/projects/backend" },
    "frontend": { "working_dir": "~/projects/frontend app" },
    "sibling": { "working_dir": "../sibling" }
  }
}
```

</code-group>

Names are case-sensitive and may contain 1–64 ASCII letters, digits, dots,
underscores, or hyphens. The first character must be a letter or digit.
Defining the same name again replaces its directory; different names remain
available as aliases, including when they point to the same directory.
Aliases of one directory share its workspace.

Paths must be nonblank local directory paths. Crush expands a leading `~`
and resolves relative paths against the directory containing the config
file that declares them, before merging configs. For example,
`environment backend --cwd projects/backend` in
`~/.config/crush/crushrc` points to `~/.config/crush/projects/backend`,
regardless of where Crush starts. Paths from a sourced script use the
directory of the outer `crushrc`. Quote paths containing spaces. In
`crushrc`, ordinary shell variable expansion also works; JSON paths only
expand a leading `~`.

Profiles follow the usual config precedence. A project profile overrides a
global profile with the same name while leaving other names available.
Both JSON and `crushrc` use the same profile map.

Open the command palette and select **Switch environment** to choose a
profile. The available profiles come from the configuration loaded at
startup, alongside the starting directory. Crush checks that the selected
directory exists when you select it, so a profile for an unmounted or
not-yet-created directory does not block startup.
Configuring a profile does not create its directory.

Each directory keeps its own workspace, sessions, configuration, and jobs.
The first visit resumes its latest session; returning restores the session
you selected and any unsent draft or attachments. The active profile name
appears in the header or sidebar. A failed selection leaves the current
workspace and draft intact.

Wait for an active agent turn, foreground shell command, interactive
terminal, or pending prompt to finish before switching. Background jobs
continue in their original workspace while you view another profile, and
are visible only in that workspace. Switching does not shut down either
workspace. Opened workspaces are released when the TUI exits, using the
existing standalone or server lifecycle rules.

Each project uses its configured data directory, normally `.crush` inside
the project. A startup `--data-dir` override applies only to the starting
workspace. Distinct project directories cannot share a data directory while
both are open. Aliases of the same project reuse the existing workspace and
its data directory.

Switching is available for local workspaces and same-machine server
connections over a Unix socket or Windows named pipe. Connections to an
existing server over TCP do not offer this picker.

These profiles run on the local machine. They have no host or transport
setting and do not configure a remote execution server. URI paths such as
`ssh://host/project` are rejected.
