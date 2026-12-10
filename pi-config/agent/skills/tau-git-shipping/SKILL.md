---
name: tau-git-shipping
description: How to do git work and ship changes from inside the tau sandbox — cloning, pooled worktrees via treehouse, and pushing a branch and opening a PR. Use when cloning a repo, committing, pushing, opening a PR, or whenever a task ends in shipped code. ALWAYS use before any git push.
---

# Git, GitHub, and shipping work in tau

You have real git access, as the user. `git` and `gh` work only inside your workspace. Clone with plain `git clone https://github.com/org/repo`: auth is automatic.

## How work ships

1. **Before you write code, lease a treehouse worktree.** Do not work in the clone itself. Run `treehouse get --lease --json`. Pool off a clone in `/workspace/`, never off a repo whose `.git` points at a host path. Hook config is in `~/.pi/agent/treehouse/config.toml`.
2. Commit on a branch, push it to `origin`, and open a PR with `gh pr create`. **Stop there: tell the user the PR is ready.**

## Commit hooks

Tau runs the repo's own commit hooks on every commit, then prints suggestions from the user's personal rules for the changed lines. The suggestions never block the commit. Apply them unless they conflict with the repo's conventions.
