---
name: index-maintenance
description: Read and maintain tau's directory indexes — the scripts index (~/scripts/INDEX.md) and the workspaces index (/workspace/INDEX.md). Each is a self-maintained catalog of what has accumulated in a tau directory over time. Use to orient before working in scripts or workspaces, and whenever you add, remove, or materially change a script or a workspace. (For the term→referent glossary, see the glossary-maintenance skill instead.)
---

# Index maintenance

Update an index in the same task that changes its directory:

- You add, remove or materially change a script in `~/scripts/`: fix its entry in `~/scripts/INDEX.md`.
- A workspace appears or goes away, or you learn what an unlabeled one is: fix `/workspace/INDEX.md`.

Write one line per entry, in the format at the top of the file. Give a future session enough to decide whether to open the entry, no more:

```markdown
- `db_connect` — opens a psql shell to the project database. Reach for it before hand-rolling a DB connection.
```

Do not write an `INDEX.md` inside a live workspace: it lands in the user's real project. The one `/workspace/INDEX.md` at the root is safe.
