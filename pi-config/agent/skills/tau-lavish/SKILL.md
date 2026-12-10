---
name: tau-lavish
description: Review HTML you wrote (slideshows, reports, plans, diagrams) with the user in their browser using Lavish, and get their comments and annotations back as messages. Use when the user asks for a slideshow, deck or visual artifact they want to review or mark up, or says "annotate", "comment on", or "let me review it". Covers the lavish_open and lavish_stop tools and what to do when feedback arrives.
---

# Lavish review in tau

Lavish shows an HTML file in the user's browser. They click an element or select text, write a note, and press **Send to Agent**. The note reaches you as a user message.

This skill replaces the usage steps in Lavish's own skill. Do not run `lavish-axi poll`.

## Flow

1. **Get the design guidance.** Run `lavish-axi playbook` and open the playbook that fits (`slides` for a deck, `diagram`, `table`, `plan`, ...). Run `lavish-axi design` once for the style rules.
2. **Write the HTML** to one file under `/workspace`. It must work alone: inline the CSS and JS. Put local images next to it and use relative paths.
3. **Call `lavish_open` with the file path.** It opens the review and starts a background watch. It returns a URL.
4. **Tell the user the URL** (`http://localhost:<port>/session/...`) and **end your turn**. Nothing opens a browser inside the container.
5. **When a message starts with `[lavish-bridge]`**, it holds the user's notes. Each note names the element or text it points at. Edit the file for every note. Lavish reloads the page by itself.
6. **Reply** with `lavish-axi reply <file> --agent-reply "<one or two sentences>"`. The user sees a Done mark on their notes. The watch keeps going, so end your turn.

## Rules

- **Do not run `lavish-axi poll`.** The bridge owns the poll. A second poll fails with `LISTENER_ACTIVE`.
- **Do not run `lavish-axi share`.** It uploads the file to a third-party site. To give the user a standalone copy, run `lavish-axi export <file>` and then `share_file` on the result.
- **The port must be in `$TAU_PORTS`.** If `lavish_open` warns about the port, the user cannot reach the page. Set `LAVISH_AXI_PORT` to a free port in the range and open the file again.
- **If the user ended the session** (the message says so), apply the notes and report in chat. Do not reopen. Pass `reopen: true` to `lavish_open` only when the user asks for more review.
- **If the tab closed**, the watch stops and the user is told. Call `lavish_open` again when they want to continue.
- **When the review is done**, call `lavish_stop`. The user can also run `/lavish-stop`. `/lavish-status` lists the files being watched.

## Notes

- Several files can be open at once. Each has its own watch.
- Feedback that arrives while you work is held until your turn ends, then delivered.
- A note with an image has a file path in it. Open the path with `read`.
