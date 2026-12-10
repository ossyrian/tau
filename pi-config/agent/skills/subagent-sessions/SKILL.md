---
name: subagent-sessions
description: Delegate work to other pi sessions running in this tmux harness. Use to pipe your output to another session (e.g. "reformat this with the voice skill"), spawn a subagent to work in its own context, keep a persistent helper session for reuse, send text to an existing session, or message another running session. Covers persistent vs ephemeral, cross-session messaging, and which session to use.
---

# Subagent sessions

A subagent is another `pi` in its own tmux session in this container, with its own context and the same files, skills and extensions as you. Treat it as another instance of yourself, not a sandbox. The user calls this workflow "subagent".

## Ephemeral or persistent

- **Ephemeral** (`subagent_run`) for a one-off such as "reformat this", "summarize this" or "review this diff". It cleans up after itself.
- **Persistent** (`subagent_create`, then `subagent_send`) when you will send more than one message, or the user says "keep", "persistent" or "reuse". Destroy it with `subagent_destroy` when the work is done.

If you cannot tell which, ask: "One-shot, or keep this session for follow-ups?"

## Which session to use

1. The user names one: use it. Match labels without regard to case.
2. The user says "fresh" or "new": create one.
3. The user names none: call `subagent_list`. If persistent sessions exist, ask which one, and offer a fresh one. If none exist, create one and say so.

To reach a session you did not spawn, such as the user's `main`, use `session_list` and `session_send`.

## Delegation

- Put the text to process in `text`. Long and multi-line text is safe.
- Do not have a subagent spawn its own subagents.
- For a job longer than 3 minutes, raise `timeoutMs`, or send with `wait: false` and collect with `subagent_wait`.
- When a subagent goes wrong mid-run, correct it with `subagent_send` and `steer: true`. To catch that without polling, register a pattern with `subagent_alert_add`.
