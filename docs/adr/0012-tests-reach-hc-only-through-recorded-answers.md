# Tests reach hc only through recorded answers

Proposed for maintainer approval.

Tests of `sxf` use `hc` only through one fake in `cmd/sxf/fakehc_test.go`. Every answer of the fake is a copy of a sample recorded from the real `hc` in `cmd/sxf/testdata/hc/`. Only `TestRecordHC` and `TestHCContract` start the real `hc` program, and each starts it in a new, empty herdr session, so the herdr of the user is never touched. Built CLI tests also use this fake: a test-only process forwards CLI calls over a private socket to the same in-memory fake, which retains state between invocations.

A defect passed every test because the answers typed by hand did not match the real ones. `hc ls --json` gives a status as a string. `hc get --json` gives it as an object. `TestNoHCStandIns` fails when another test file builds or changes the fields of an `hcClient` or `phaseSupervisor` value. The test also catches scripts named `hc` and JSON answers typed by hand.

## Considered Options

- ADR 0002 kept the fake inside the test process. A separately built CLI could not use its state, so the test process now serves the same answers over a private socket.

- Hand-typed stand-ins in each test. Three kinds existed: `scripted`, `phaseHerdr` and a shell script on `PATH`. Each could drift from `hc` unseen. Dropped.
- A rule in `lint/`. A change to a rule needs a rebuild of the lint tool, and the rule cannot see a shell script or a JSON document typed in a test. Dropped.
- The test binary playing `hc` itself. Initially dropped because it needed the most machinery. Later adopted as a thin transport to the existing fake so built CLI tests can exercise upgrades and recovery without a second source of answers.

## Consequences

A change in `hc` shows up only when someone records again with `SXF_RECORD_HC=1 go test ./cmd/sxf -run TestRecordHC`. `SXF_REQUIRE_HC=1 go test ./cmd/sxf -run TestHCContract` checks the fake and the real `hc` against the same assertions. A plain `go test` never starts `hc`.
