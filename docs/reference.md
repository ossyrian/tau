# Tau reference

Docker sandbox that runs Pi. The agent holds **no credentials**: credentialed CLIs run as *proxies* in a separate process the agent cannot read. Persistent mounts keep config, skills, and project copies across restarts.

## Architecture

- **No credentials in the agent's reach.** Host environment variables are not passed in. A credentialed CLI (`aws`, `gh`, ...) is a *proxy*: the agent types the command, a shim forwards it to a server that runs as another OS user, and the agent gets the output only.
- **Profiles** are OS users in one container. Each has its own `config.yaml`, `pi/` directory, packages, skills, env, sessions, and (optionally) workspace. Homes are mode 700.
- **Persistent mounts** (host `~/.tau/`, or `~/.tau/profiles/<name>/` for a named profile): `~/.pi/` (config, skills), the workspace, `~/scripts/`, `~/share/`
- **Ephemeral container**: recreated on restart; nothing secret is written to its disk

Ephemeral storage blocks accidental production writes, and keeping credentials out of the agent's reach blocks leaks. The mounts keep the sandbox useful for real dev and debugging work.

## Profiles

```bash
tau profiles list                     # list profiles (the default is always first)
tau profiles new work                 # create ~/.tau/profiles/work/{config.yaml,pi/}
tau profiles workspaces work shared   # share the default's workspace, or: isolated
tau -p work status                   # act as a profile (or TAU_PROFILE=work)
```

The **default** profile uses `~/.tau/` itself and user `pi`. Another profile `NAME` uses `~/.tau/profiles/NAME/` and user `p-NAME`. There is one image and one container, so:

- `as: root` packages are shared: every profile sees the union.
- `as: user` packages, Pi config, skills, env vars, sessions and proxy choices belong to one profile.
- Adding a profile or a root package needs `tau build` then `tau restart`.
- `tau build` covers every profile and refuses while any profile has unresolved drift.

`workspaces.mode` in a profile's `config.yaml` is `isolated` (default: a workspace of its own, via its own `tau-ws-NAME` group) or `shared` (the default profile's workspace, via the `tau-shared` group). A profile with an isolated workspace cannot read the shared one.

## Workspaces

A profile's workspace is the directory the agent works in. It is a bind mount of a host directory, so you and the agent see the same files. The agent sees the shared workspace at `/workspace`, and the workspace of an isolated profile `NAME` at `/srv/profiles/NAME/workspace`.

```yaml
workspaces:
  mode: isolated              # or shared; see below
  live:                       # real directories mounted into the workspace
    myproject: ~/dev/myproject
```

```bash
tau workspaces add [DIR] [--name NAME] [--live]   # DIR defaults to the current directory
tau workspaces list
tau workspaces rm NAME
tau workspaces cd [NAME]       # prints the directory on this machine: cd "$(tau workspaces cd NAME)"
```

Each entry is one of two kinds:

- **Copy** (the default). The directory is cloned into the workspace (a filesystem clone on macOS APFS: instant, almost no space). The agent edits the copy and your original is never changed. A copy shows in the running container at once. Adding the same directory again merges your changes in with rsync and keeps files only the copy has. `rm` deletes the copy and everything the agent changed in it.
- **Live** (`--live`). Your real directory is bind-mounted at `/workspace/NAME`, so the agent can edit or delete your files. It is recorded under `workspaces.live` in `config.yaml`. Docker cannot change a running container's mounts, so `add --live` and `rm` of a live entry take effect on the next `tau restart` (running sessions are lost). `rm` never touches your directory.

`add` and `cd` print only the host path on stdout. Messages go to stderr, so scripts can use the output.

Which workspace a profile gets:

- **`isolated`** (the default for a named profile): its own `workspace/` under its profile directory, mounted at `/srv/profiles/NAME/workspace`. Only the group `tau-ws-NAME` can enter it: the profile's user, and the user of each `runs_in: agent_directory` proxy the profile activates. No other profile can read it. Moving it there from the profile's home needs `tau build` and `tau restart`.
- **`shared`**: the default profile's workspace. Every shared profile and the default profile see the same files. `tau profiles workspaces NAME shared|isolated` sets it; it needs `tau build` and `tau restart`.

Each profile has its own `workspaces.live` list. A proxy with `runs_in: agent_directory` runs only inside the workspace of the profile that calls it, so it runs any hook planted in a live directory mounted there.

## Proxies

A proxy is a credentialed CLI the agent can call but cannot read. The software, the credentials and the process that runs it are all out of the agent's reach.

Define proxies once, in the **default** profile's `config.yaml`. Each profile chooses which it may call. Three fields say where the software is, which file runs, and what the agent types:

| Field | Meaning |
|---|---|
| `package` + `binary` | A **hidden package** from `proxies.packages`, and the file to run inside it (`bin/aws`, relative to the package's `$PREFIX`). |
| `system_binary` | Or: an absolute path to a program already on the system (`/usr/bin/git`). Set this or `package` with `binary`, never both. |
| `agent_command` | The only name the agent sees: the shim it types. Required. |
| `runs_in` | `empty_directory` (default) or `agent_directory`. |
| `env_from` | A command run **on the host** that prints `KEY=VALUE` lines: short-lived credentials (SSO, assume-role). |
| `deny` | Argument sequences the proxy refuses. |

```yaml
proxies:
  packages:                            # hidden installs: the agent cannot run or read them
    aws-cli:
      check: test -x "$PREFIX/bin/aws"
      script: |
        curl -fsSL "https://awscli.amazonaws.com/awscli-exe-linux-$(uname -m).zip" -o /tmp/a.zip
        unzip -q /tmp/a.zip -d /tmp && /tmp/aws/install -i "$PREFIX" -b "$PREFIX/bin"
  defs:
    aws-prod:                          # a label for `tau proxies activate`, `env`, `refresh`; the agent never sees it
      package: aws-cli
      binary: bin/aws
      agent_command: aws
      env_from: aws configure export-credentials --profile prod-ro --format env
      deny: [configure export-credentials, --debug]
    aws-dev:
      package: aws-cli                 # same install, its own credentials and process
      binary: bin/aws
      agent_command: aws
      env_from: aws configure export-credentials --profile dev-admin --format env
    git:
      system_binary: /usr/bin/git
      agent_command: git
      runs_in: agent_directory
  active: [aws-dev, git]               # per profile; the default profile here
```

```yaml
# ~/.tau/profiles/prod/config.yaml
proxies:
  active: [aws-prod]                   # only prod's credentials
```

A profile cannot activate two proxies with the same `agent_command`: `tau proxies activate` refuses the second.

```bash
tau proxies list                            # definitions, what the agent types, and whether this profile uses each
tau proxies activate gh / tau proxies deactivate gh   # per profile
tau proxies env set aws-prod AWS_REGION eu-west-1
tau proxies env list aws-prod [--show]        # values are masked unless --show
tau proxies refresh [PROXY...]              # mint fresh credentials; all in use if none named
tau proxies reload                          # push stored variables and choices; mints nothing
```

**Credentials and refresh.** `env_from` runs on the host at `tau start` and on `tau proxies refresh`. It never runs on `env set`, `activate`, `deactivate` or `reload`: those keep the credentials a server already holds. `tau proxies refresh aws-prod` runs only `aws-prod`'s `env_from` and reloads only its server, so only the profiles that use it see new credentials. If `env_from` fails, every server keeps its old credentials and the error names the proxy. Nothing refreshes on a timer: re-run `refresh` when a credential expires.

**What needs a rebuild.** Only `proxies.packages` and a proxy's `binary` (they install into the image). Adding, removing or changing a proxy, its secrets, `deny`, `env_from` or `allow` needs no rebuild and no restart; `tau proxies reload` applies it.

**Isolation.** Each used proxy has its own OS user (`tx-<name>`, uid 30000-49999), its own server process and its own socket directory. A profile reaches a server only if the kernel says its uid is allowed (`SO_PEERCRED`). Secrets go to a server on stdin through a private pipe, live in that server's memory, and are never written to the container's disk or an argument list. Another uid cannot read a process's `/proc/<pid>/environ` or memory, and `--security-opt no-new-privileges` stops a setuid binary from changing that. So a profile that cannot call `aws-prod` cannot read its credentials even by exploiting another proxied CLI.

Hidden packages install as root into `/opt/tau/proxy-packages/<name>`, mode 750, group `tau-proxies`. Profile users are not in that group, so they can neither run nor read the software. The build fails if a proxy's `binary` is missing after the install. A proxy runs with an empty environment plus its own variables, in a private temp directory.

**What this protects against.** The goal is to keep credentials out of the agent's context and environment. It does not stop an agent that deliberately runs code as the proxy user. For `runs_in: agent_directory`, the proxy runs whatever the agent left in that directory (git hooks, `.git/config` helpers), with the credentials in its environment. Rely on narrowly scoped credentials and on the service (GitHub branch protection, IAM) for the real limits. A proxy's user can enter the workspace of every profile that activates it, and nothing else. So with `workspaces.mode: shared` between profiles that hold different credentials, or with one `agent_directory` proxy active in two profiles, those profiles are only as separate as the files the proxy can reach. Give each profile its own `git` and `gh` proxies to keep them apart.

## Container Lifecycle

### Commands

```bash
tau start      # Create and start the container and the proxy servers
tau stop       # Stop (sessions are lost)
tau restart    # Restart (sessions are lost)
tau status     # container, image, packages, skills, profile
tau build      # build the image from every profile's packages
tau            # with -i / on a terminal: the interactive interface
```

### Persistence Model

| Path | Persists? | Notes |
|------|-----------|-------|
| `~/.pi/agent/` | ✅ Yes | Config, skills, models (host `~/.tau/pi`) |
| `/workspace/` | ✅ Yes | Project copies and live mounts (host `~/.tau/workspace`) |
| `~/scripts/` | ✅ Yes | Shell scripts (host `~/.tau/scripts`) |
| `~/share/` | ✅ Yes | File dropbox to the host (host `~/.tau/share`) — the way to hand files back |
| `~/.treehouse/` | ✅ Yes | Treehouse state; the pools are in each repo (host `~/.tau/treehouse`) |
| `~/efforts/` | ✅ Yes | Effort logs (host `~/.tau/efforts`) |
| `~/.effort/` | ✅ Yes | The effort each session works on (host `~/.tau/.effort`); written by `/effort` and `tau` |
| `~/.pi/agent/subagents/` | ✅ Yes | Subagent transcripts, so a restart can resume them; each is deleted 30 days after its last activity |
| `~/.cache/tau-bus/` | ❌ No | One socket per running Pi session |
| `/tmp/`, `/home/pi` (rest) | ❌ No | Lost on restart |

All host-side state lives under `~/.tau/` on the user's machine (`~/.tau/pi`,
`~/.tau/workspace`, `~/.tau/scripts`, `~/.tau/share`, `~/.tau/.env`, etc.). The
container-side `~/.tau/` above is a different path (a tmpfs for creds) — don't
conflate them.

To hand a file back to the user's machine, write it into `~/share`. The other way out
is an effort log, through `effort_log`.

## Efforts

An effort's log is `~/.tau/efforts/<YYYY-MM-DD>-<name>.jsonl` on the host and
`~/efforts/` in the container, per profile. The date is the day the effort started.
The name is lowercase words joined by hyphens. Each line is one event, a JSON object.
Every event holds every field of its type and no other field. `TAXONOMY` in the
`efforts` extension's `core.ts` defines the types. A Go test checks that tau reads and
writes the same fields.

Every event has these fields:

| Field | Holds |
|---|---|
| `id` | a random UUID (version 4) |
| `ts` | RFC 3339 time |
| `type` | `decided`, `annotated` or `commented` |
| `actor` | who wrote it: `{"kind":"agent","session":…,"session_id":…}` or `{"kind":"human","user":…}` |

An agent's `session` is the tmux session, the name `--to` takes. Its `session_id` is
the Pi session id. A tmux session name can be used again, and a Pi session id cannot.
A human's `user` is `$USER` on the host.

| Type | Actor | Fields |
|---|---|---|
| `decided` | agent | `phase`: the workstream, a lowercase word or hyphenated words. `decision`: the choice in what the effort produces, at most 160 characters. `rejected`: the option not taken, at most 160 characters. `reason`: why this option and not the rejected one, at most 200 characters. `evidence`: where the decision lives, qualified: `repo:path:line`, a URL, or `event ID` with the full id of an event of the log, with `repo@sha` or `owner/repo#N` beside them. `result`: how the decision was checked, and the outcome, at most 80 characters. `supersedes`: the full ids of the decisions it replaces, `[]` when none. A decision that another supersedes no longer holds |
| `annotated` | human | `event`: the id of the event it is about. `verdict`: `"good"`, `"bad"`, or `null` for neutral. `comment`: may be `""`, except on a neutral annotation |
| `commented` | human | `comment`: a remark on the effort as a whole |

```json
{"id":"3f9c2a1e-…","ts":"…","type":"decided","actor":{"kind":"agent","session":"main","session_id":"01a2…"},"phase":"tools","decision":"Document tools take an allowlist","rejected":"a denylist","reason":"a new tool must not get document access by default","evidence":"fabric:tools/docs.py:40","result":"new test red, then green","supersedes":[]}
{"id":"b81d07c4-…","ts":"…","type":"annotated","actor":{"kind":"human","user":"reuben"},"event":"3f9c2a1e-…","verdict":"bad","comment":""}
```

Nothing edits an event once it is written. Every reference to an event in the log, and
in the feedback tau sends an agent, is its full id, so a `grep` for an id finds the
event and every line that names it. `tau efforts show` and the terminal UI show the
first 8 characters of an id, and tau's commands take any prefix of at least 4
characters that names only one event.
A line that is not a fully formed event shows as one that is not an event. A `decided`
event written before `supersedes` existed reads as one that supersedes none, and one
written before `rejected` and `reason` existed reads with both empty.
`tau efforts migrate NAME` rewrites a log from before events had types, once: each
decision becomes a `decided` event with a new id, `line N` in its evidence becomes
`event ID`, and the start lines go. Every event names the session that wrote it, so a
start line adds nothing. The old log stays next to it as `<file>.pre-migrate`.

`tau new --effort NAME` with a name that matches no effort offers the efforts like it,
or a new one.

What enforces the rules:

- **Who chooses the effort.** `~/.tau/.effort/<session>` holds the log's file name,
  or `""` for no effort, and the time tmux created the session. You write it with
  `/effort NAME` and `/effort off` in Pi, `tau new --effort`, `tau efforts activate` and
  `deactivate`, or the terminal UI. The agent cannot type a slash command, so `/effort`
  is yours alone. A `tool_call` guard blocks the agent's `write`, `edit` and `bash`
  commands that would change the directory, and `bash` commands that type `/effort`
  into another session with `tmux send-keys`. The bus hands a task to a session as an
  extension message, which never runs as a slash command. The guard
  matches commands by pattern, so a command written to get around it can still change
  a file. `tau kill` removes a session's file. Recreating or stopping the container
  removes them all, since every session ends then.
- **One session, for good.** An assignment holds only for a session with the recorded
  name and creation time. tmux keeps a session's creation time through a rename and
  gives a new session of the same name a new one. So a renamed session, or a later
  session under a reused name, never gets an effort that was not assigned to it.
- **Subagents.** A subagent works on its spawner's effort only when the spawner shares
  it: `agent_spawn` takes `effort: true`. The agent shares it with
  a subagent that does part of the effort's work, and not with competing candidates,
  such as an arena, or with reviewers. The bus sets `TAU_EFFORT_FROM` on
  every subagent's tmux session: the spawner's chain of sessions, as `name@created`,
  nearest first, or empty when it does not share. A session's effort is the first
  choice in that chain. A choice of no effort counts, so turning a session off turns
  off the subagents it shared its effort with too. A session started with a plain
  `tmux new-session` works on no effort. The guard blocks `bash` commands that name
  `TAU_EFFORT_FROM`.
- **Reminder.** When 20 model calls pass with no decision logged by the session, and it wrote,
  edited or ran a command that is not a read since then, the extension tells
  the agent to log any decision the log lacks, meaning a choice in what the effort
  produces. A step of the work, such as a rebase, a push or a reply, is not one. When
  nothing qualifies, the agent carries on without logging.
- **Writing.** The `efforts` extension's `effort_log` tool writes only `decided`
  events. It checks each against the limits above. It refuses a `rejected` that names
  no option, such as `none` or `n/a`: with no other option, there was no decision. It
  refuses a decision that opens with a step of the work in the past tense, such as
  "Rebased" or "Pushed". Both refusals match wording only; the tool description holds
  the rule. It refuses evidence that resolves only inside the
  session: a SHA or `#N` with no repo, a path on the machine, or a relative path with
  no repo. It refuses evidence that is only commits and PRs, which hold more than the
  decision. It refuses `event ID` when ID is not the full id of an
  event of the log. It refuses a `supersedes` id that is not a decision of the log, a
  decision that another already superseded (supersede the one that holds), or a
  decision of another phase. It refuses evidence that says it supersedes or replaces
  an event: that goes in `supersedes`. It stamps `id`, `ts` and `actor`. Only tau writes
  `annotated` and `commented` events, from `tau efforts annotate`, `tau efforts
  comment` and the terminal UI. Each writer appends an event as one line in one write,
  so two writers never mix their lines. A `tool_call` guard blocks `write`, `edit`
  and `bash` commands that would change a log.
- **Lost commits.** Before a `git` command that can revert a commit or take it off
  every branch (`revert`, `reset`, `rebase`, `commit --amend`, `push --force`,
  `branch -D`), the extension notes the commits of the repo in the agent's working
  directory that decisions which still hold cite as `repo@sha`. When the command
  reverts one, or leaves it on no branch, the command's result tells the agent which
  decision cites it and to supersede that decision if it no longer holds. Before the
  agent hands back, it hears once more of each such decision that still holds, and of
  each of its own decisions whose commit a later commit reverts.
- **Showing.** `tau efforts show` and the terminal UI strip escape sequences and
  control characters from what an agent wrote before they draw it. When a decision of
  the log supersedes another, they add a `SUPERSEDED BY` column with the id of the
  decision that replaced each one. In the terminal UI, the cursor on a decision that
  no longer holds shows the decision that replaced it in bold yellow. A decision's `rejected`
  and `reason` are not columns; `e` in the terminal UI shows them. Annotating a
  decision that no longer holds says which decision superseded it. The verdict stays in
  the log.

The sessions of one profile are one OS user. An agent that sets out to subvert another
session of its profile, for example by typing into it with `tmux send-keys`, can make
that session work for it. No check inside the container can stop that. The boundary
the kernel enforces is the profile: give work that must stay apart its own profile.

The system prompt names the agent's effort and the log's path, and tells it to read the
log and record decisions with `effort_log`. The `effort_log` description and
the reminder say when to log. The Pi footer shows the effort as the `effort` status, and a
custom footer reads that status from `footerData`. `tau efforts feedback`, and `f` in
the terminal UI, type one message into a session, or start a new session with the
message as its first prompt. The message names the events and the log, and tells the
agent to name the events in the evidence of the decision it logs about them. Tau does not
write it to the log.

## Git, GitHub, and Shipping Work

The agent has real git access, authenticated **as the user**: HTTPS + a
`GITHUB_TOKEN` PAT. `git` and `gh` are proxies with `runs_in: agent_directory`, so they
run only inside the workspace. Their token, identity (`user.name`, `user.email`) and
credential helper live in `~/.tau/secrets/git.env` and `gh.env` as `GITHUB_TOKEN` and
`GIT_CONFIG_*` variables. The container has no `~/.gitconfig` and no token in its
environment. There are no SSH keys. The agent's `umask` is 002, so the proxy users (in the
workspace group) can write what the agent wrote.

The workflow:

1. Clone with plain `git clone https://github.com/org/repo` (auth is automatic).
2. Use **treehouse** for pooled, disposable worktrees — pool off container-local
   clones only. The container sets `TREEHOUSE_ROOT=.`, so the pool is in the repo's
   `.treehouse/` and git can reach it. This setting wins over a `root` in a repo's
   `treehouse.toml`. Hook config lives at `~/.pi/agent/treehouse/config.toml`
   (persistent, host-editable at `pi-config/agent/treehouse/`).
3. Commit on a branch, push it, and open a PR with `gh pr create`. The agent stops at
   the open PR — the user reviews and merges it.

Enforcement is at GitHub — PAT scope plus branch protection — not in the container.

## Skills and Extensions

### Creating a Skill

Skills are Markdown files at `~/.pi/agent/skills/<name>/SKILL.md` with required frontmatter:

```markdown
---
name: example-skill
description: What this skill does and when to use it (max 1024 chars).
---

# Example Skill

Instructions. Reference scripts with relative paths:
  ./scripts/my-script.sh
```

To add a new skill:

1. `mkdir -p ~/.pi/agent/skills/<name>`
2. Write `SKILL.md` with frontmatter and instructions
3. Add scripts to a `scripts/` subdirectory if needed
4. Start a new Pi session — skills are scanned at startup

To edit an existing skill, modify its files in place. The agent picks up changes on next session.

### Sharing Skills with Pi

If you use Pi outside tau, share tau skills by listing the directory under `skills.paths` in `config.yaml`. They appear alongside your IDE skills in both environments.

### Bundled Skills

Tau ships the skills under `pi-config/agent/skills/` and copies them into `~/.pi/agent/skills/` on start. A file tau no longer ships is removed on start while it holds a version tau shipped; a file you changed stays. `~/.pi/agent/skills/` also holds skills the agent creates and any mounted from `skills.paths`.

## Scripts and Tools

### Host-Mounted Scripts

Shell scripts in `~/scripts/` are bind-mounted and survive restarts. Use them for:

- Common automation (fetching creds, deploying, querying databases)
- Diagnostics (checking cluster health)
- Setup steps that multiple sessions reuse

Example:

```bash
./scripts/my-deployment-helper.sh --env prod --dry-run
```

### Built-In Scripts in Skills

Skills can include scripts in a `scripts/` subdirectory, documented in `SKILL.md` and referenced relative to the skill directory:

```bash
~/.pi/agent/skills/my-skill/scripts/helper.sh
```

## Live Debug Sessions (impeccable, optional)

Requires the [impeccable](https://impeccable.style) skill activated in `config.yaml`; the
`live-bridge` extension is a no-op without it. `impeccable live` runs a helper in the container that the user's browser talks to
(ports in `PI_PORTS`). The bundled `live-bridge` extension wakes the agent when a
browser event is queued with no poll running. To close every live session, use the
`live_stop` tool (so you can tell the agent "close the debug sessions") or the
`/live-stop` command inside pi. See the `tau-live-debug` skill.

## Browser Review of HTML (Lavish, optional)

Requires the `lavish` package in `config.yaml` (see `example/config.yaml`); the
`lavish-bridge` extension does nothing without `lavish-axi` on `PATH`. The agent writes an
HTML file (a slideshow, report or plan) and calls `lavish_open`. The user opens the URL,
annotates elements or text, and presses Send. The extension runs `lavish-axi poll` in the
background and sends each batch of notes to the session as a `[lavish-bridge]` message.
`lavish_stop` or `/lavish-stop` ends it; `/lavish-status` lists the watched files. See the
`tau-lavish` skill.

Lavish serves on `LAVISH_AXI_PORT` (set to 8409 in the example), which must be inside
`PI_PORTS`; `lavish_open` warns when it is not. It shares the loopback network with every
profile and has no authentication, so another profile's agent can reach the page. The
example turns off Lavish's usage telemetry. `lavish-axi share` uploads to a third-party
site, and the skill tells the agent not to use it.

`make test` runs the poll loop tests with `node --test`.

## Subagents and the Bus

Every Pi session is on the bus. The bus lets a session give a **task** to another
session, and it brings the answer back. A task always ends: `completed`, `failed` or
`canceled`. The session that gave the task always hears how it ended.

The agent has these tools:

| Tool | Does |
|---|---|
| `agent_spawn` | Start a subagent in its own tmux session (`sa-<label>-<id>`), with a task |
| `agent_send` | Give a task to a subagent, or to another session such as `main`, by its label. With `taskId`, steer a running task |
| `agent_read` | Read all that a session said and did for a task |
| `agent_list` | List the subagents, the open tasks and the other sessions |
| `agent_stop` | Cancel a task, or stop a subagent |

A subagent has only `agent_send`, to tell its spawner something before it finishes. A
subagent does not start subagents, and it does not give tasks.

**Nothing waits.** The tools return at once. When a task ends, its report comes to the
session as a message, and the message starts a turn. A note from a subagent does the
same. While the session works, the bus holds what comes in and gives it all in one
message when the run ends. The footer shows the tasks the session waits on, and what
each one does now. A subagent stops after its task, unless it is `persistent`.

**Stepping in.** To steer a subagent by hand, attach to its tmux session (`sa-<label>-<id>`). Press Esc to stop its run. The task stays open, and the asker's footer shows `<label> (paused: Esc in its pane)`. Type your correction when you are ready: the run that follows belongs to the same task, and its last message is the report. Only `agent_stop` cancels a task.

**The report.** The last message of the subagent's run is its report. The bus sends it
back, so the subagent does not have to. A report longer than 4,000 characters comes as
a preview; `agent_read` has all of it.

**How it works.** Each session listens on a Unix socket in `~/.cache/tau-bus/`, which
only the profile's user can open. The asker asks the worker for the state of each open
task every second, over JSON-RPC. Each session writes its half of every task to its own
transcript, as `bus` entries. The transcripts are the record; the sockets hold nothing.

**Restarts.** Subagent transcripts are in `~/.pi/agent/subagents/`, which survives a
restart. After `tau restart`, resume the session that gave the tasks, with `/resume` or
`pi --session`. It reads its transcript and finishes each open task:

- A subagent that is still running answers as usual.
- A subagent that finished takes its report from its transcript.
- A subagent that was interrupted starts again from its transcript. It gets a message to
  check the workspace, because its last tool call may not have finished.

The same happens when a subagent crashes. After two restarts of one task, the task
fails, and the session is told. A session that you started yourself is not started
again: a task to it fails 10 seconds after it goes away.

**Cleanup.** When a session joins the bus, it deletes the subagent transcripts idle for
more than 30 days. A task whose subagent transcript is gone still ends: the asker starts
a fresh subagent and gives it the task again. `tau start` removes
`~/.pi/agent/subagent-state/`, the state of the extension the bus replaced.

**Limits.** A second Pi on the same transcript is off the bus, and says so. A session
without a saved transcript (`--no-session`) is off the bus. The bus does not keep
sessions of one profile apart: they are one OS user, as for efforts.

## Terminal UI

`tau -i` shows the menu on the left and the chosen section on the right. A section
with a list has two panes. The list is above, and the details are below. Each pane
starts with a heading line. The focused pane's heading is in the accent colour. The
top of the left column shows the container, the image and the profile.

| Keys | Does |
|---|---|
| `h` `l` or `←` `→` | move between the menu and the section; `l` returns to the pane you left |
| `tab`, `shift+tab` | move between the section's panes; in the menu, open the section |
| `j` `k` or `↓` `↑` | move the cursor, scroll, or pick a section, in the focused pane only |
| `1` to `9` | open a section |
| `S` | hide the left column, so the section takes the whole width; press again to show it. While it is hidden, no key moves to the menu |
| `/` | filter a list; `esc` clears it |
| `enter` | act on the selected row: attach, edit or open variables |
| `w` | open the next session that is waiting for you, with its screen focused |
| `?` | show every key; press again to hide them |
| `q`, `ctrl+c` | quit |

Each section lists its own keys on the bottom line. The common ones:

- `x` or `space` toggles a skill, and `t` or `space` toggles a proxy.
- `e` opens a skill in `$EDITOR`, or edits a variable.
- `d` kills a session or deletes the selected item.
- `n` creates a new item.

Every question tau asks opens in a box in the middle of the screen. The box's last line
names the keys that answer it, the same keys the bottom line shows. A box can ask you
to confirm, to type a name or path, or to choose from a list. A confirmation takes `y`,
and any other key cancels. In the other boxes, `enter` answers and `esc` cancels. A
click behind a box does nothing.

With the mouse, click a menu item to open it, and click a row to select it. Click the
selected row again for `enter`. The wheel scrolls the pane under the pointer.

Notices stay on the bottom line for 5 seconds, and errors and warnings for 10. A
warning follows the outcome of what you did. For example, tau warns when it skips an
active skill that it cannot find.

**Waiting sessions.** `tau -i` watches every session's screen. A session is working
while its screen changes. When the screen stops changing for 3 seconds after work, the
agent has finished or wants an answer, and the session is waiting. Waiting sessions
come first on home, have a badge on the sessions menu item and a STATE column, and are
counted in the window title (`tau · 2 waiting`). If the window is in the background,
the terminal bell rings. A session stops waiting when you look at its screen. To answer
one, press `w`, then `i`. A subagent (`sa-*`) never waits for you: it reports to the
session that started it, and the bus wakes that session.

**Sessions.** The list takes a third of the height. The selected session's screen takes
the other two thirds, in the colours the session draws, and refreshes four times a
second. The screen pane starts in normal mode, where the keys above navigate. `i` there
starts insert mode. In insert mode, every key you type and any text you paste go to the
session, including `enter`, the arrows, `tab`, `esc` and `ctrl+c`. `ctrl+n` returns to
normal mode. Insert mode also ends when the focus leaves the pane. `enter` attaches to
the selected session.

**Efforts.** The list of efforts is above, and the selected effort's log is below. In
the list, `n` starts an effort, `a` puts a session on it and `u` takes one off. In the
log, `a` annotates the event under the cursor. You choose good, bad or neutral, then
write a comment. A neutral annotation needs a comment. `c` comments on the effort. `x`
or `space` marks an event. `f` writes feedback on the marked events, or on the event
under the cursor, and then you choose the session to send it to, or a new one. In
either pane, `e` shows the row under the cursor in full, as YAML, in a floating pane.
A decision's `rejected` and `reason` show only there, to keep the table narrow. `e` or
`esc` closes it.

## Pasting Images

Press Ctrl+V in an attached session, as in Pi on its own. The container has no
clipboard. Just before Pi sees the key, `tau` copies the image on your clipboard to
`~/.tau/share/clipboard/image.png`. It uses `osascript` on macOS, and `wl-paste` or
`xclip` on Linux. An `xclip` stand-in in the image gives that file to Pi. `tau`
deletes the file when you detach.

This works only when you attach through `tau new`, `tau attach` or the terminal UI. It
does not work through `docker exec` or `tmux attach`. A new image needs `tau build`
and `tau restart`.

## Colours

Sessions run with `COLORTERM=truecolor`, so Pi sends 24-bit colour. With 256 colours,
the close shades of a low-contrast theme such as Everforest become the same colour.

Tau ships two Pi additions in `pi-config/agent`:

- `themes/everforest-dark-shiki.json` is Everforest, with code coloured as Shiki's
  `everforest-dark` colours it. Pick it with `"theme": "everforest-dark-shiki"` in Pi's
  `settings.json`. Pi highlights code with highlight.js and gives a theme 9 syntax
  colours, so the match with Shiki is close but not exact.
- `extensions/bash-highlight.ts` colours the command in each `bash` tool call in the
  theme's syntax colours. Pi draws it in one colour.

## Rules

Rules are your own checks of how you write code. Tau applies them in every repo as
suggestions, beside the repo's own checks. They never block a commit. Set the directory
that holds them in the default profile's `config.yaml`:

```yaml
rules: ~/dev/skills/rules
```

Tau mounts it read-only at `/opt/tau/rules`, where the git proxy's user can read it. It
holds one directory for each tool:

| Path                   | Holds             |
| ---------------------- | ----------------- |
| `ast-grep/*.yml`       | ast-grep rules    |
| `ruff/ruff.toml`       | the Ruff config   |
| `ty/ty.toml`           | the ty config     |
| `oxlint/oxlintrc.json` | the oxlint config |

When your rules and the repo's settings conflict, the repo's settings apply. `tau-rules`
builds the Ruff, ty and oxlint config for each project from yours, then applies the
project's own settings over it. A rule that the project turns off, its per-file ignores
and its plugin options replace yours. For oxlint, `tau-rules` reads the project's
settings with `oxlint --print-config`. oxlint applies `ignorePatterns` only to files in
the directory of the config file that lists them. `tau-rules` turns every rule off for
the files that your `ignorePatterns` and the project's match. Start each of your
patterns with `**/`.

Git hooks run as the git proxy's user, so the tools must be on `PATH` for every user.
Python and Go need `ruff`, `ty` and `ast-grep`. TypeScript needs `oxlint` and
`tsgolint`. Install them in a package in `config.yaml`, for example with
`npm install -g oxlint oxlint-tsgolint`. oxlint looks for `tsgolint` only in the repo's
`node_modules`. `tau-rules` sets `OXLINT_TSGOLINT_PATH` to the installed `tsgolint`, and
the type-aware rules then run in every repo.

- **On commit.** Git runs every hook through `/opt/tau/git-hooks/dispatch`, because
  `/etc/gitconfig` sets `core.hooksPath` to its directory. The dispatcher runs the
  repo's own hook, or `pre-commit run` when the repo has a `.pre-commit-config.yaml`
  but no installed hook. A failure there fails the commit. When a hook fails because it
  cannot find a command, the dispatcher prints the `PATH` that hooks run with and tells
  the agent to ask you to add the tool as a package. On `pre-commit`, it then runs
  `tau-rules commit`, which prints your rules' findings on the changed lines and lets
  the commit through. `pre-commit install` refuses while `core.hooksPath` is set, and
  is not needed.
- **While the agent edits.** `tau-rules lsp ruff|ty|oxlint|ast-grep` runs a language
  server with your rules and reports every finding as a warning. Add one server for each
  tool to the `lsp` section of `~/.tau/pi/agent/settings.json`. oxlint starts a new
  `tsgolint` for each request, so set `"maxConcurrentDiagnostics": 1` on its server.
- **Symlinks.** ast-grep's server resolves symlinks in its root but not in file paths,
  and reports nothing for a file opened through `/workspace`. `lsp-realpath` resolves
  them. `tau-rules` uses it, and a repo's own ast-grep server should run through it too.

A change to a rule applies at the next commit. In the editor, it applies when the
language servers restart. Changing the `rules` path needs `tau restart`.

## Troubleshooting

### Container won't start

```bash
docker ps -a | grep tau           # Check if it exists
docker rm tau                     # Remove if in bad state
tau start                         # Retry
```


### A workspace isn't visible in the container

```bash
tau workspaces list                              # List configured
tau workspaces add /path/to/project --name myp   # Add if missing
tau shell; ls /workspace/                       # Verify mounted
```

### A skill doesn't load in a session

Skills are scanned at session start. If you created a skill mid-session, end it and start a new one.

### Can't access a source file in the container

The container only has access to:

- Projects at `/workspace/<name>`: a copy of your source, or a `--live` mount of your real source (read/write)
- Files under `~/.pi/agent/`, `~/scripts/`

To work with a project, add it as a workspace:

```bash
tau workspaces add ~/path/to/my/project --name myproject
cd /workspace/myproject  # Then work there
```

## Environment Variables

| Variable | Purpose | Example |
|----------|---------|---------|
| `TAU_PROFILE` | Profile to act as (also `-p NAME`) | `work` |
| `TAU_CONTAINER` | Container name | `tau` (default) |
| `TAU_IMAGE` | Image tag | `tau:latest` (default) |
| `PI_CMD` | Command to start a Pi session | `pi` (default) |
| `TAU_HOME` | Host state root for all per-user files | `~/.tau` (default) |
| `PI_PORTS` | Container ports published to host `127.0.0.1` and relayed from loopback (`tau-relay`) | `8400-8409` (default) |

Each profile keeps its files in its own directory: `~/.tau` for the default profile, `~/.tau/profiles/NAME` for another. The Go `tau` has no per-path overrides: set `TAU_HOME` to move everything.

## Image and Build

`config.runtime.yaml` is meant to hold packages added after the build, and `tau
packages diff` compares it to `config.yaml`. Nothing writes it yet.

The Docker image (`tau:latest`) bundles:

- Debian + core toolchain (git, curl, jq, etc.)
- Pi (the agent binary)
- A tmux config for multi-session support

To rebuild:

```bash
tau build
```

The image holds only what Tau needs: zsh, tmux, curl, socat, Node, Pi, treehouse and `tau-proxy`. Everything else (git, gh, ripgrep, jq, Python, uv, terraform, Playwright, md2html, and so on) is a package in `config.yaml`.

`md2html` is a package like the others. The Dockerfile only copies its source to `/opt/tau/tools/md2html`, because a package script cannot read the build context.

## Security Boundaries

**Credentials** are the real boundary. Docker namespaces are a soft boundary (fine for this threat model; not designed to stop kernel exploits). Tau's security comes from:

1. **IAM scoping** — the readonly profile can't escalate to write permissions
2. **Proxies** — credentials live in memory of a separate OS user; the agent gets output only
3. **Ephemeral storage** — credentials live on tmpfs, wiped on container recreate

**A profile's own variables** are the ones `tau env set` writes to the profile's `.env`. The profile's agent has them in its environment and can read them. Other profiles cannot read them. Tau sends them to tmux on stdin, and to `tau shell` in a mode-600 file that it deletes when the shell exits. Tau never puts them on a command line, because any user in the container can read a command line with `ps`.

**Scope the credentials you give a proxy.** A proxy keeps the agent from reading them, not from using them: if the profile behind `env_from` can write to production, so can the agent.

## Quick Reference

```bash
# Start the sandbox
tau start

# Start a Pi session inside
tau new

# Detach from a session
# Ctrl-b d

# List running sessions
tau list

# Reattach to a session
tau attach <name>

# Add a project
tau workspaces add ~/dev/myproject --name myproject

# Open a shell in the container
tau shell


# Stop everything
tau stop
```
