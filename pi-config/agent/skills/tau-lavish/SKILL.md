---
name: tau-lavish
description: Review HTML you wrote (slideshows, reports, plans, diagrams) with the user in their browser using Lavish, and get their comments and annotations back as messages. Use when the user asks for a slideshow, deck or visual artifact they want to review or mark up, or says "annotate", "comment on", or "let me review it". Covers the lavish_open and lavish_stop tools and what to do when feedback arrives.
---

# Lavish review in tau

This skill replaces the usage steps in Lavish's own skill.

1. Run `lavish-axi playbook` and open the playbook that fits (`slides`, `diagram`, `table`, `plan`, ...). Run `lavish-axi design` once for the style rules.
2. Write the HTML to one file under `/workspace`. Inline the CSS and JS. Put local images next to it and use relative paths.
3. Call `lavish_open` with the file and follow what it returns.
4. A message that starts with `[lavish-bridge]` holds the user's notes. Edit the file for every note, then reply as the message says. A note with an image has a path in it: open it with `read`.
5. When the review is done, call `lavish_stop`.
