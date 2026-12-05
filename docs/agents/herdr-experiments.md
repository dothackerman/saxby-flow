# herdr experiments

A bare `hc` command works on the maintainer's live herdr and its terminals. Run every experiment in a sandbox: a herdr session of its own.

## Start a sandbox

Set these variables for every `hc` call of the experiment:

- `HC_SESSION`: a new name, for example `sxfprobe-<number>`.
- `XDG_DATA_HOME`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME`: four folders under one scratch folder.

Remove every variable that starts with `CLAUDE`, `HC_` or `HERDR`. An agent that inherits `CLAUDE*` variables never reports a status to herdr.

`hc` then starts an empty core for that session. Before the first command that changes something, run `hc ls --all --json` in the sandbox and confirm that it lists no terminal.

## End a sandbox

Run `hc server stop` with the same variables, then delete the scratch folder.

## In Go tests

`startRealHC` in `cmd/sxf/fakehc_test.go` does all of the above. It is the only test code that starts `hc`. See `docs/adr/0002-tests-reach-hc-only-through-recorded-answers.md`.

## After `hc` changes its answers

1. Record the answers again: `SXF_RECORD_HC=1 go test ./cmd/sxf -run TestRecordHC`.
2. Review the diff of `cmd/sxf/testdata/hc/`.
3. Check the fake against `hc`: `SXF_REQUIRE_HC=1 go test ./cmd/sxf -run TestHCContract`.

## No sandbox needed

`hc --help`, `hc <command> --help`, `hc --skill` and `hc schema` only print text.
