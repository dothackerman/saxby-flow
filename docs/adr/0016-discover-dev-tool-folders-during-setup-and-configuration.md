# Discover dev-tool folders during setup and keep choices local

Codex agents need write access to dev-tool caches that vary by user and operating system (ADR 0009). The installer and `sxf configure` share one discovery and confirmation process so users can review writable folders before a run and change their choices without reinstalling shipped skills. Saxby saves accepted folders and declined tools in the checkout's Git-ignored `.sxf/config/access.local`.

## Considered options

- Discover folders only during installation, as in ADR 0008. Adding a tool required reinstalling shipped skills, and reconsidering a decline required editing a file.
- Query tools at the start of each run. This would execute tools before the first agent starts and could change the writable folders without the user's approval.
- Commit discovered folders in the shared `.sxf/config/access` file. A path that works on one machine may be wrong on another.
- Use TOML, YAML or JSON for access settings. With one entry per line under section headings, Saxby can preserve unrelated text and comments without an extra dependency.
- Infer variable names from `.env.example`. A fresh clone may lack the corresponding `.env` file, and agents get values from their terminals (ADR 0004).

## Consequences

Tracked files at any depth can identify a known dev-tool, including files in test fixtures and examples. Saxby shows the matching path so the user can judge each proposal. It queries installed tools from an empty folder outside the repository to keep project settings from choosing writable folders.

The installer skips declined tools and asks only about new or missing folders on upgrade. `sxf configure` offers declined tools again and clears a decline on acceptance. Without a terminal, both commands preview proposals unless the user passes `--yes`.

If a tool query fails, the installer reports incomplete configuration and keeps the completed installation. A failed query makes `sxf configure` return an error.

A new run combines shared and local settings from its starting checkout, warning about missing folders and skipping them. A named restart with `--refresh-access` also skips missing folders. An existing file in place of a folder stops the refresh so a configuration error cannot silently remove saved access. By default, a resume uses the recorded agent access scope (ADR 0018). Setup can create missing folders with approval. Users remove obsolete entries themselves.
