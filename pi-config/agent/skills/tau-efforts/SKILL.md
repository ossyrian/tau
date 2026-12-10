---
name: tau-efforts
description: Keep the log of the effort the user assigned to this session. Use when the system prompt names an effort, or when the user sends feedback on events of an effort log.
---

# Effort logs

1. When you act on the user's feedback, log your decision and name the events the feedback is about as `event ID` in `evidence`.
2. In a loop, log one decision per iteration.
3. Before you hand back, check each decision this session logged. It must record a real decision, and its evidence must show what it says. Supersede each one that fails.
