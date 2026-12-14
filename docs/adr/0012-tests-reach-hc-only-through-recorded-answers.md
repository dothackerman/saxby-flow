# Use one fake based on recorded herdr responses

A defect passed every test because hand-written responses missed a difference between two herdr commands. When a terminal reports a status, `hc ls --json` returns it as a string and `hc get --json` returns it as an object. Saxby's tests use one fake that builds responses from recordings of the real `hc` command.

## Considered options

- Let each test supply its own responses. Independent scripts and JSON examples could drift from herdr and from each other.
- Keep the fake entirely inside the test process, as originally proposed in ADR 0002. Tests that run the compiled Saxby executable would then need a separate way to simulate herdr.

## Consequences

For tests of the compiled executable, a test process forwards `hc` calls over a private socket to the same fake. This lets a test carry terminal state across separate invocations, including an upgrade followed by a resume. A guard test checks for competing fakes and hand-written responses.

Ordinary tests never start the real `hc` command. Recordings can go stale, so two opt-in tests use it. Each verifies that its isolated herdr session is new and empty before exercising it.

- To check the fake and real herdr against the same assertions, run `SXF_REQUIRE_HC=1 go test ./cmd/sxf -run TestHCContract`.
- To refresh the recorded responses, run `SXF_RECORD_HC=1 go test ./cmd/sxf -run TestRecordHC`.
