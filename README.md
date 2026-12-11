# Tau

Tau runs the [Pi](https://pi.dev) coding agent in a Docker container and keeps your
credentials out of the agent's reach. The container and the processes around the agent
keep the secrets, and the agent's instructions do not have to. Tau is an experiment and a
work in progress. Its security model is not hardened yet.

Tau is a Go binary with a CLI, `tau`, and a terminal UI, `tau -i`. It needs Docker with
BuildKit, Go to build it, and rsync for workspaces.

![tau -i: start a session, ask the agent, detach, and ask again from the terminal UI](docs/demo.gif)

## Quick start

```bash
make                       # builds ./tau
cp -r example/. ~/.tau/    # a starting config; fill in ~/.tau/secrets/*.env
tau build                  # build the image from ~/.tau/config.yaml
tau start                  # create the container
tau new                    # start Pi in tmux; detach with Ctrl-b d
tau list
tau attach NAME
tau -i                     # the terminal UI
```

## How it works

- **The container.** When the agent breaks its environment, you recreate the container.
  Only the directories in [Files](#files) survive.
- **Proxies.** A token the agent holds ends up in its context. So each CLI that needs a
  credential, such as `aws`, `gh`, `linear` or `slack`, is a proxy. A server that runs as
  a separate OS user holds the credential. The agent types the command as usual, a shim
  forwards it, and the agent gets the output.
- **Profiles.** A profile is an OS user in the container with its own Pi config, skills,
  environment, sessions and proxies. Use one for prod credentials and another for dev.
- **One config file.** `~/.tau/config.yaml` lists packages, skills, workspaces and
  proxies. `tau build` turns it into the image.
- **Pi runs unchanged.** Tau ships a few Pi extensions and skills in `pi-config/` and
  copies them into `~/.tau/pi/` on start.

## Commands

Run `tau -h` for every command. Besides the session commands above:

| Command | Does |
|---|---|
| `packages` | list, diff and resolve installed packages |
| `skills` | choose which host skills the agent loads |
| `workspaces` | add a project as a copy, or `--live` to mount the real directory |
| `profiles` | create profiles and set their workspace mode |
| `proxies` | list, activate, deactivate, refresh and reload proxies, and set their variables |
| `efforts` | start efforts, assign sessions to them, and annotate, comment on and send feedback on their logs |

`tau workspaces cd NAME` prints the project's directory on your machine, and
`cd "$(tau workspaces cd NAME)"` takes you there.

## Efforts

An effort is the work to do one thing, such as creating a service, across sessions and
repos. Its log, `~/.tau/efforts/<date>-<name>.jsonl`, holds one event per line. Agents
log their decisions in it. To correct a decision, an agent logs the one that
supersedes it, and the log shows which decision replaced which. You log a verdict on a
decision, good, bad or neutral, and comments on the whole effort. The log is your record for judging the work. To have a
session act on what you wrote, send it feedback.

```bash
tau efforts new new-service          # an empty log; prints its path
tau new main --effort new-service    # a session that works on it
tau efforts activate new-service s2  # or put a running session on it
tau efforts show new-service         # the log as a table
tau efforts annotate new-service 3f9c bad "rewrote reviewed commits"
tau efforts comment new-service "keep the API stable until the launch"
tau efforts feedback new-service --events 3f9c --to main "use the org template"
```

Only you choose which session works on which effort. Inside Pi, `/effort NAME` and
`/effort off` do the same as `activate` and `deactivate`. A subagent works on its
spawner's effort only when the spawner shares it. Agents append decisions with the
`effort_log` tool and cannot edit or delete an event. Each decision is a choice in what
the effort produces, such as the code or a design, with the option it rejected, the
reason, and evidence that opens where the decision lives. The
[reference](docs/reference.md#efforts) has the event format and the rules tau enforces.

## Subagents

An agent can start subagents: other Pi sessions, each in its own tmux session, that
work on a task. `agent_spawn` starts one, and `agent_send` gives a task to a subagent
or to another session, such as `main`. The tools do not wait. When a task ends, its
report comes back as a message and wakes the session that gave it. After `tau restart`,
resume that session, and it starts its interrupted subagents again. The
[reference](docs/reference.md#subagents-and-the-bus) has the details.

## The terminal UI

`tau -i` shows a menu on the left and the chosen section on the right. A section with a
list shows the list above and the selected row's details below. `h` and `l` move
between the menu and the section, `tab` moves between panes, and `j` and `k` move the
cursor. `S` hides the menu, and shows it again. Each section names its other keys on
the bottom line, and `?` shows them all.
Every question opens in a box in the middle of the screen.

`tau -i` also watches each session's screen. When a screen stops changing after work,
the agent is done or wants an answer, and the session is waiting. `w` opens the next
waiting session. The [reference](docs/reference.md#terminal-ui) has every key.

## Proxies

Define a proxy once in the default profile's `config.yaml`. Each profile lists the ones
it may use in `proxies.active`.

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

- `env_from` runs on your machine at `tau start` and `tau proxies refresh`. Variables
  you set with `tau proxies env set PROXY KEY VALUE` stay in `~/.tau/secrets/`.
- A profile can have one active proxy per `agent_command`.
- Each proxy gets its own user, server and socket. The kernel keeps one proxy's memory
  from another's.
- Adding or changing a proxy needs `tau proxies reload`. Changing `packages` or
  `binary` needs `tau build` and `tau restart`.

A proxy keeps the agent from reading a credential, not from using it. Give a proxy
scoped credentials. Tau does not stop an agent that sets out to run code as the proxy
user.

## Git

`git` and `gh` are proxies. The `GITHUB_TOKEN`, git identity and credential helper live
in `~/.tau/secrets/git.env` and `gh.env`. The container has no token of its own. Both
proxies run only in the workspace. Scope the token to the repos the agent should reach,
and protect the branches. The agent pushes a branch and opens a PR, and you merge it.

The `git-guard` extension blocks git in `~/share`, PR merges, `--no-verify`, changes to
`core.hooksPath` and `pre-commit install`. It stops accidents, and an agent can work
around it. Branch protection on GitHub enforces the limit.

The `slack-guard` extension asks you before a `slack api` call that writes, such as
`chat.postMessage`, `chat.delete` or `conversations.archive`, and shows you the whole
command. A call that only reads runs. With no one at the session, the call is blocked.
It also blocks `slack login`. Like `git-guard`, it matches commands by pattern.

## Rules

Rules are your own code checks: ast-grep rules and Ruff, ty and oxlint configs. Tau
runs them in every repo as suggestions, on commit and in the agent's language servers,
beside the repo's own checks. They never block a commit. Set their directory in the
default profile's `config.yaml`:

```yaml
rules: ~/dev/skills/rules
```

The [reference](docs/reference.md#rules) has the directory's layout and how your rules
combine with a repo's settings.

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

## More

[docs/reference.md](docs/reference.md) is the full reference. It also covers
[pasting images](docs/reference.md#pasting-images) into a session and the
[colour theme](docs/reference.md#colours) tau ships. Two commands of the old bash
script, `gitconfig` and `migrate`, are not ported yet. `git show HEAD:tau` shows the
script.
