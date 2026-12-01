---
name: research
description: Investigate a question against high-trust primary sources and capture the findings as a Markdown file in `.scratch/research/`. Use when the user wants a topic researched, docs or API facts gathered, or reading legwork delegated to a background agent.
---

Spin up a **background agent** to do the research, so you keep working while it reads. Start it with a fresh context window.

Its job:

1. Investigate the question against **primary sources** (official docs, source code, specs, first-party APIs), not a secondary write-up of them. Follow every claim back to the source that owns it.
2. Write the findings to a single Markdown file, citing each claim's source.
3. Save it in `.scratch/research/<topic-slug>.md`, which git ignores.
4. End its report to you with the file's path and a reminder: delete the file once its insights have been used.

When the findings have been acted on (written into an issue, a decision or the code), delete the file.
