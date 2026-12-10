---
name: tau-efforts
description: Keep the log of the effort the user assigned to this session. Use when the system prompt names an effort, or when the user sends feedback on events of an effort log.
---

# Effort logs

1. The user writes the `annotated` and `commented` events. Treat them as instructions for the effort.
2. When you act on feedback or an annotation, log your decision and name the event you acted on as `event ID` in `evidence`.
3. In a loop, log one decision per iteration.
4. Before you hand back, check each decision this session logged. It must record a real decision, and its evidence must show what it says. Supersede each one that fails.
