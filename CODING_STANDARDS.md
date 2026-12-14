# Coding standards

Read during review.

## Go

Follow the [Google Go Style Guide](https://google.github.io/styleguide/go/): the [guide](https://google.github.io/styleguide/go/guide), the [decisions](https://google.github.io/styleguide/go/decisions) and the [best practices](https://google.github.io/styleguide/go/best-practices). Where they disagree with this file, this file wins.

`./lint.sh` passes. It formats the code and runs golangci-lint with the custom build from `.custom-gcl.yml`. `./lint.sh --check` only checks, for places where code must not change, such as CI.

Use the output module in `cmd/sxf/output.go` for terminal output, as enforced by `forbidigo` in production and test code.

No comments in Go code. If code needs explaining, rename, extract or restructure it until it doesn't. This overrides the Google guide's rules on doc comments. Compiler directives such as `//go:build` and `//go:embed` are not comments. `//nolint` is not allowed: fix the finding instead.

## Layout

- The command lives in `cmd/sxf/`, in one package, with one file per purpose.
- `lint/` holds golangci-lint module plugins and nothing else. Each plugin is its own Go module, so its dependencies stay out of the root `go.mod`.
- A test file sits beside the file it tests (`config_test.go` beside `config.go`).
- Add a folder or a second package only when a file can no longer be described by one purpose.
- `assets/` is the second Go package. Its one Go file embeds the ignore rules, default configs and skills because Go can embed only files at or below the package directory.
- `cmd/sxf/instructions/` holds the embedded text templates for agent prompts.
- Use the standard library. Adding a dependency needs a reason written in the pull request.

## Shipped skills

- `assets/skills/sxf-*` are saxby-flow's own skills. Each started as a copy of a skill from `mattpocock/skills`; its `NOTICE.md` names the origin and carries the licence.
- What a lead agent does in a phase is written in the phase's skill. `cmd/sxf/instructions/` holds only text that every lead agent gets, whatever its skill.
- The program does not decide anything by the name of a skill.

## Why a change was made

A why that passes the ADR test in "When to offer an ADR" in `.agents/skills/domain-modeling/ADR-FORMAT.md` goes into an ADR in `docs/adr/`. The maintainer approves each ADR. Every other why goes into the commit body.

A change that carries a why that passes the ADR test and has no ADR is a finding.

## Review findings

Say for each finding whether a real run showed it, a reproduction showed it, or only the code suggests it.
