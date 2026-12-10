---
name: tau-efforts
description: Keep the log of the effort the user assigned to this session. Use when the system prompt names an effort, or when the user sends feedback on lines of an effort log.
---

# Effort logs

An effort is the work to do one thing across sessions and repos. Its log, `~/efforts/<date>-<name>.jsonl`, is the single source of truth for it. An effort applies only when the system prompt names one. The user assigns it. You never do.

1. Before you act on the effort, read the whole log. Other sessions wrote to it. Each line names its `session` and `session_id`.
2. Log with `effort_log` at decision points and checkpoints. Log a fork chosen, a unit finished with its check, a pivot or revert and its trigger, and a blocker. Log one line per loop iteration. Skip the trivial.
3. A line holds no reasoning. When a reason matters, write it as code, a test, a check or a commit, and point `evidence` at it.
4. A wrong line stays. Log a new line that supersedes it, and name the wrong line's number in `evidence`.
5. Feedback from the user names lines of the log. Read those lines, act on the feedback, and log what you decided. Do not log the feedback.
6. Before you hand back, check each line this session wrote. Each must record a real decision. Its evidence must resolve and show what the line says. Supersede each line that fails.
