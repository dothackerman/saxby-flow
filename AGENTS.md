# saxby-flow

Before committing Go changes, run `./lint.sh`. It formats the code and lints it; commit what it changed.

`README.md` says how sxf works now. `CHANGELOG.md` says what is different in a version, for someone who upgrades.

## Agent skills

### Issue tracker

Issues live in GitHub Issues for dothackerman/saxby-flow (use the `gh` CLI). See `docs/agents/issue-tracker.md`.

### Triage labels

Default vocabulary: needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix. Skip issues labelled `horizon`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

### herdr experiments

If a task needs to run `hc` to see what herdr does, first read `docs/agents/herdr-experiments.md`.
