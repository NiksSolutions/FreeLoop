---
title: "Nested lists and code in list items are garbled in agent replies"
status: open
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (GUI-003), reproduced with the parser.
- **A bullet list under a numbered item, and a fenced block directly in an item, are joined into the item's text** (`frontend/src/markdown.ts`): lines that continue an item are joined with a space, so `1. Do this:` followed by an indented list or code reads as one run of words. The phone app shows the same.

## Acceptance
- Lists nest by their indentation, bullets in numbers and numbers in bullets, at least three deep. A fenced block in an item keeps its lines, and a paragraph after either stays in the item.
- A reply that is still streaming is parsed without the list jumping.
- Tests for each, and the existing ones unchanged.

## Notes
Still a tree drawn as React elements, never markup (CLAUDE.md).
