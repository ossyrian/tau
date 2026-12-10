---
name: tau-efforts
description: Keep the log of the effort the user assigned to this session. Use when the system prompt names an effort, or when the user sends feedback on events of an effort log.
---

# Effort logs

An effort is the work to do one thing across sessions and repos. Its log, `~/efforts/<date>-<name>.jsonl`, is the single source of truth for it. An effort applies only when the system prompt names one. The user assigns it. You never do.

1. Before you act on the effort, read the whole log. Each line is an event with an `id`. Agents wrote the `decided` events, and each one names its `session` and `session_id`. The user wrote the `annotated` events, a verdict on one event, and the `commented` events, a remark on the whole effort. Treat what the user wrote as instructions for the effort.
2. Log with `effort_log` at decision points and checkpoints. Log a fork chosen, a unit finished with its check, a pivot or revert and its trigger, and a blocker. Log one event per loop iteration. Skip the trivial.
3. A decision holds no reasoning. When a reason matters, write it as code, a test, a check or a commit, and point `evidence` at it.
4. A wrong decision stays. Log a new one that supersedes it, and name the old one as `event ID` in `evidence`.
5. Feedback from the user and the user's annotations name events of the log. Read those events, act on them, and log what you decided. Name the event you acted on, such as the annotation, as `event ID` in `evidence`.
6. Before you hand back, check each decision this session logged. Each must record a real decision. Its evidence must resolve and show what the decision says. Supersede each one that fails.
