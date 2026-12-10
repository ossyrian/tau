# Tau

Tau is an experiment in keeping secrets away from an agent with the container and
processes around it, not with the agent's instructions. It is a work in progress. I
don't claim that its security model is hardened yet.

Tau runs the [Pi](https://pi.dev) coding agent in a Docker container. It is a Go
binary with a CLI (`tau`) and a terminal UI (`tau -i`). Pi does the agent work. Tau
builds the container, mounts your files into it, and keeps credentials out of the
agent's reach.

Requirements: Docker with BuildKit, Go to build the binary, and rsync for workspaces.

## Why it works this way

- **A container.** If the agent breaks its environment, you recreate the container.
  Only mounted directories persist.
- **Credentials live in proxies.** If the agent holds a token, the token ends up in
  its context. So a CLI that needs credentials, such as `aws`, `gh`, `linear` or
  `slack`, is a *proxy*. A server that runs as a separate OS user holds the
  credential. The agent types the command as usual, a shim forwards it, and the agent
  gets the output. Use scoped credentials. Tau does not stop an agent that runs code
  as the proxy user on purpose.
- **Profiles.** A profile is an OS user in the same container with its own Pi config,
  skills, environment, sessions and proxy choices. Use one for prod credentials and
  another for dev.
- **One config file.** `~/.tau/config.yaml` lists packages, skills, workspaces and
  proxies. `tau build` turns it into the image. `config.runtime.yaml` is meant to hold
  packages added after the build, and `tau packages diff` compares it to `config.yaml`.
  Nothing writes it yet.
- **Pi runs unchanged.** Tau does not wrap Pi. It ships a few extensions and skills
  in `pi-config/` and copies them into `~/.tau/pi/` on start.

## Use

```bash
make                  # builds ./tau
cp -r example/. ~/.tau/   # a starting config; fill in ~/.tau/secrets/*.env
tau build             # build the image from ~/.tau/config.yaml
tau start             # create the container
tau new               # start Pi in tmux; detach with Ctrl-b d
tau list
tau attach NAME       # `tau sessions ...` works too
tau -i                # terminal UI
```

Run `tau -h` for the other commands:

| Command | Does |
|---|---|
| `packages` | list, diff and resolve installed packages |
| `skills` | choose which host skills the agent loads |
| `workspaces` | add a project as a copy, or `--live` to mount the real directory |
| `profiles` | create profiles and set their workspace mode |
| `proxies` | list, activate, deactivate, refresh and reload proxies, and set their variables |
| `efforts` | start efforts, show their logs, annotate and comment on them, choose which session works on which, and send feedback |

`tau workspaces cd NAME` and `tau workspaces add` print the host path, so
`cd "$(tau workspaces cd NAME)"` changes your shell's directory.

## Efforts

An effort is the work to do one thing, such as creating a new service, across
sessions and repos. Its log, `~/.tau/efforts/<date>-<name>.jsonl`, is the single
source of truth for it. Each line is one event, and every event has an id. An agent
records a decision as a `decided` event. You record your verdict on an event, `good`,
`bad` or neutral, as an `annotated` event, and a remark on the whole effort as a
`commented` event. They are your record for judging the work. To have a session act on
one, send it feedback. A decision holds no
reasoning. A reason belongs in code, a test or a commit, and the evidence points at it.

```bash
tau efforts new new-service          # an empty log; prints its path
tau new main --effort new-service    # a session that works on it
tau efforts activate new-service s2  # or put a running session on it
tau efforts deactivate s2
tau efforts show new-service         # the log as a table; ID is the event's id
tau efforts annotate new-service 3f9c bad "rewrote reviewed commits"
tau efforts comment new-service "keep the API stable until the launch"
tau efforts feedback new-service --events 3f9c,b81d --to main "use the org template"
tau efforts migrate new-service      # once, for a log from before events had types
```

Inside a Pi session, `/effort NAME` puts that session on an effort, `/effort off` takes
it off, and `/effort` shows the current one. Only you choose which session works on
which effort. The agent cannot type a slash command, and a guard stops its tools from
changing the choice. A session started from one that works on an effort, such as a
subagent, works on it too, however it was started. Turning a session off turns off the
sessions started from it. The session's Pi footer shows its effort, and `tau list` and
the terminal UI show each session's effort, or `—` for none. Agents read the log with
`cat`, `grep` or `jq`, and append to it with the `effort_log` tool. The tool refuses
when no effort applies, and agents cannot edit or delete an event. `--effort` with a name that
matches no effort offers the efforts like it, or a new one. Feedback goes to one
session, or to a new session when you leave out `--to`. Tau does not write feedback to
the log. You add to the log with annotations and comments. You name an event by
its id, or by any prefix of at least 4 characters that names only it. Agents and the
messages tau sends them use the full id. Killing a session ends its effort, and a new session of the same name starts
on none. Recreating or stopping the container ends every session's effort. After 20
model calls with changes and no decision logged, the agent gets a reminder. It tells the
agent to log any decision the log lacks, and not to log a routine step.

## The terminal UI

`tau -i` shows the menu on the left and the chosen section on the right. A section
with a list has two panes. The list is above, and the details are below. Each pane
starts with a heading line; the focused pane's heading is in the accent colour. The
top of the left column shows the container, the image and the profile.

| Keys | Does |
|---|---|
| `h` `l` or `←` `→` | move between the menu and the section; `l` returns to the pane you left |
| `tab`, `shift+tab` | move between the section's panes; in the menu, open the section |
| `j` `k` or `↓` `↑` | act in the focused pane only: move the cursor, scroll, or pick a section in the menu |
| `1` to `9` | open a section |
| `/` | filter a list; `esc` clears it |
| `enter` | act on the selected row (attach, edit, open variables) |
| `w` | open the next session that is waiting for you, with its screen focused |
| `?` | show every key; press again to hide them |
| `q`, `ctrl+c` | quit |

`tau -i` watches every session's screen. A session is **working** while its screen
changes. When it stops changing for 3 seconds after work, the agent has finished or
wants an answer, and the session is **waiting**. Waiting sessions come first on home,
have a badge on the sessions menu item and a STATE column, and are counted in the
window title (`tau · 2 waiting`). If the window is in the background, the terminal
bell rings. A session stops waiting when you look at its screen. To answer one, press
`w`, then `i`.

Notices stay on the bottom line for 5 seconds, and errors and warnings for 10. A
warning follows the outcome of what you did. For example, tau warns when it skips an
active skill that it cannot find. Every question tau asks opens in a box in the middle
of the screen. The box's last line names the keys that answer it. A box can ask you to
confirm, to type a name or path, or to choose from a list. A confirmation takes
`y`, and any other key cancels. In the other boxes, `enter` answers and `esc` cancels.

You can also use the mouse. Click a menu item to open it, and click a row to select
it. Click the selected row again for `enter`. The wheel scrolls the pane under the
pointer.

In efforts, the list of efforts is above and the selected effort's log is below. In
the log, `a` annotates the event under the cursor. You choose good, bad or neutral,
then write a comment. A neutral annotation needs a comment. `c` comments on the effort. `x` or
`space` marks an event and `f` writes feedback on the marked events, or on the event
under the cursor. Then you choose the session to send it to, or a new one. In the list, `n` starts an effort, `a` puts a session on it and `u` takes one off.
In either pane, `e` shows the row under the cursor in full, as YAML, in a floating
pane: the effort in the list, or the event in the log. `e` or `esc` closes it.

In sessions, the list takes a third of the height. The selected session's screen takes
the other two thirds, in the colours the session draws, and refreshes four times a
second. The screen pane starts in normal mode, where the keys above navigate. `i`
there starts insert mode. In insert mode, every key you type and any text you paste go
to the session, including `enter`, the arrows, `tab`, `esc` and `ctrl+c`. `ctrl+n`
returns to normal mode. Insert mode also ends when the focus leaves the pane. `enter`
attaches to the selected session.

Each section lists its own keys on the bottom line. The common keys are:

- `x` or `space` toggles a skill, and `t` or `space` toggles a proxy.
- `e` opens a skill in `$EDITOR`, or edits a variable.
- `d` kills a session or deletes the selected item.
- `n` creates a new item.

## Files

All per-user state is under `~/.tau/`, or under `$TAU_HOME` when it is set. Git does
not track any of it.

| Host | Container | Holds |
|---|---|---|
| `config.yaml` | | packages, skills, workspaces, proxies |
| `pi/` | `~/.pi` | Pi settings, sessions, skills, extensions |
| `workspace/` | `/workspace` | project copies and live mounts |
| `scripts/` | `~/scripts` | the agent's scripts |
| `share/` | `~/share` | files the agent gives you |
| `efforts/` | `~/efforts` | effort logs |
| `.effort/` | `~/.effort` | the effort each session works on |
| `treehouse/` | `~/.treehouse` | git worktree pools |
| `secrets/` | | proxy secrets, never mounted |
| `profiles/NAME/` | | the same layout for another profile |

## Pasting images

Press Ctrl+V in an attached session, as in Pi on its own. The container has no
clipboard. So just before Pi sees the key, `tau` copies the image on your clipboard to
`~/.tau/share/clipboard/image.png`. It uses `osascript` on macOS, and `wl-paste` or
`xclip` on Linux. An `xclip` stand-in in the image gives that file to Pi. `tau`
deletes the file when you detach.

This works only when you attach through `tau new`, `tau attach` or the terminal UI. It
does not work through `docker exec` or `tmux attach`. A new image needs `tau build`
and `tau restart`.

## Colours

Sessions run with `COLORTERM=truecolor`, so Pi sends 24-bit colour. Without it, Pi uses
256 colours, and the close shades of a low-contrast theme such as Everforest become
the same colour.

Tau ships two Pi additions in `pi-config/agent`:

- `themes/everforest-dark-shiki.json`: Everforest, with code coloured as Shiki's
  `everforest-dark` colours it. Pick it with `"theme": "everforest-dark-shiki"` in Pi's
  `settings.json`.
- `extensions/bash-highlight.ts`: colours the command in each `bash` tool call in the
  theme's syntax colours. Pi draws it in one colour.

Pi highlights code with highlight.js and gives a theme 9 syntax colours, so the match with
Shiki is close but not exact.

## Proxies

Define a proxy once in the default profile's `config.yaml`. Each profile lists the
ones it may use in `proxies.active`.

```yaml
proxies:
  packages:                       # hidden installs the agent cannot read or run
    aws-cli:
      check: test -x "$PREFIX/bin/aws"
      script: |
        curl -fsSL "https://awscli.amazonaws.com/awscli-exe-linux-$(uname -m).zip" -o /tmp/a.zip
        unzip -q /tmp/a.zip -d /tmp && /tmp/aws/install -i "$PREFIX" -b "$PREFIX/bin"
  defs:
    aws-dev-readonly:
      package: aws-cli
      binary: bin/aws
      agent_command: aws          # what the agent types
      env_from: aws configure export-credentials --profile dev_readonly --format env
      deny: [configure export-credentials]
  active: [aws-dev-readonly]
```

- `env_from` runs on your machine at `tau start` and `tau proxies refresh`. Stored
  variables (`tau proxies env set PROXY KEY VALUE`) are kept in `~/.tau/secrets/`.
- A profile can have one active proxy per `agent_command`.
- Each proxy gets its own user, server and socket. The kernel keeps one proxy's
  memory from another's.
- Adding or changing a proxy needs `tau proxies reload`. Changing `packages` or
  `binary` needs `tau build` and `tau restart`.

## Git

`git` and `gh` are proxies. The `GITHUB_TOKEN`, git identity and credential helper live
in `~/.tau/secrets/git.env` and `gh.env`, and the container has no token of its own.
Both proxies run in the workspace, so they work only there. Scope the token to the repos
the agent should reach, and protect the branches. The agent pushes a branch and opens a
PR. You merge it.

The `git-guard` extension blocks git in `~/share`, PR merges, `--no-verify`, changes to
`core.hooksPath` and `pre-commit install`. It stops accidents, not an agent that works
around it. Branch protection on GitHub enforces the limit.

## Rules

Rules are your own checks of how you write code. Tau applies them in every repo as
suggestions, beside the repo's own checks. They never block a commit. Set the directory
that holds them in the default profile's `config.yaml`:

```yaml
rules: ~/dev/skills/rules
```

Tau mounts it read-only at `/opt/tau/rules`, where the git proxy's user can read it. It
holds one directory for each tool:

| Path             | Holds              |
| ---------------- | ------------------ |
| `ast-grep/*.yml` | ast-grep rules     |
| `ruff/ruff.toml` | the Ruff config    |
| `ty/ty.toml`     | the ty config      |

When your rules and the repo's settings conflict, the repo's settings apply. `tau-rules`
builds the Ruff and ty config for each project from yours, then applies the project's
own settings over it. So a rule that the project turns off, its per-file ignores and its
plugin options replace yours.

- **On commit.** Git runs every hook through `/opt/tau/git-hooks/dispatch`, because
  `/etc/gitconfig` sets `core.hooksPath` to its directory. The dispatcher runs the repo's own hook, or
  `pre-commit run` when the repo has a `.pre-commit-config.yaml` but no installed hook.
  A failure there fails the commit. On `pre-commit`, it then runs `tau-rules commit`,
  which prints your rules' findings on the changed lines and lets the commit through.
  `pre-commit install` refuses while `core.hooksPath` is set, and is not needed.
- **While the agent edits.** `tau-rules lsp ruff|ty|ast-grep` runs a language server
  with your rules and reports every finding as a warning. Add one server for each tool
  to the `lsp` section of `~/.tau/pi/agent/settings.json`.
- **Symlinks.** ast-grep's server resolves symlinks in its root but not in file paths,
  so it reports nothing for a file opened through `/workspace`. `lsp-realpath` resolves
  them. `tau-rules` uses it, and a repo's own ast-grep server should run through it too.

A change to a rule applies at the next commit. In the editor, it applies when the
language servers restart. Changing the `rules` path needs `tau restart`.

## Not ported yet

These still exist only in the old bash script (`git show HEAD:tau`): `gitconfig`
and `migrate`. `docs/reference.md` has the detailed reference.
