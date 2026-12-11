---
name: tau-runtime
description: Use when you need to inspect or change your own configuration, models, skills, or system prompt, to serve a page to the user's browser, or to open an image the user pasted. Says where your config and skills live, when each reloads, and how to change yourself safely.
---

# tau runtime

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
