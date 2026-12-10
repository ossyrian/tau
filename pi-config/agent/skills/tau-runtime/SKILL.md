---
name: tau-runtime
description: Use when you need to inspect or change your own configuration, models, skills, or system prompt, to reason about what survives a restart, to work with /workspace/ mounts or ~/scripts/, or to serve a page to the user's browser. Explains the tau sandbox you run in — where your config and skills live, which paths persist, and how to modify yourself safely.
---

# tau runtime

## What persists

Only these host-mounted paths survive a restart. Write durable things there.

| Path | Holds |
|------|-------|
| `~/.pi/agent/` | your config and skills |
| `/workspace/` | the user's projects at `/workspace/<name>` |
| `~/scripts/` | reusable scripts; `~/scripts/INDEX.md` lists them |
| `~/share/` | files for the user |
| `~/.treehouse/` | treehouse worktree pools |

## Workspaces

A workspace is a **live** mount or a **copy**. Edits in a live workspace change the user's real project; edits in a copy do not. `workspace_list` and `workspace_path` report the kind. When the user says "go to <name>" or "work in <name>", `cd` into `/workspace/<name>` and work there.

## Serving to the user's browser

The user's browser reaches only the ports in `$TAU_PORTS`, at `localhost:<port>`. Bind servers to `0.0.0.0` (for example `vite --host`). For another port, the user must add it to `PI_PORTS` and run `tau restart`.

If the `browser` package is installed, Playwright and Chromium are available. For a raw Chromium launch, use `$IMPECCABLE_BROWSER`, which adds the `--no-sandbox` that Chromium needs here.

## Images from the user

A pasted image arrives as a path such as `/tmp/pi-clipboard-<uuid>.png`. Open it with `read`. If your model cannot see images, tell the user to pick a vision model with `/model`.

## Your config (`~/.pi/agent/`)

| File | Reloads |
|------|---------|
| `settings.json` | at session start |
| `models.json` | each time `/model` opens |
| `APPEND_SYSTEM.md` (your standing instructions) | at session start |

Skills are in `~/.pi/agent/skills/<name>/SKILL.md` and are scanned at session start. A skill you add or edit takes effect in a new session, so tell the user to start one.

**Do not edit a skill you did not create unless the user asks.** Many are mounted from the user's own machine, and an edit changes their real files. Create a new skill instead.
