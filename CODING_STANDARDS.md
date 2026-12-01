# Coding standards

Read during review.

## Go

Follow the [Google Go Style Guide](https://google.github.io/styleguide/go/): the [guide](https://google.github.io/styleguide/go/guide), the [decisions](https://google.github.io/styleguide/go/decisions) and the [best practices](https://google.github.io/styleguide/go/best-practices). Where they disagree with this file, this file wins.

Code is formatted with `gofmt` and passes `go vet ./...`.

No comments in Go code. If code needs explaining, rename, extract or restructure it until it doesn't. This overrides the Google guide's rules on doc comments. Compiler directives such as `//go:build` and `//go:embed` are not comments.

## Layout

- All Go code lives in `cmd/sxf/`, in one package, with one file per purpose: `main.go`, `config.go`, `run.go`, `install.go`, `agents.go`, `herdr.go`, `github.go`.
- A test file sits beside the file it tests (`config_test.go` beside `config.go`).
- Add a folder or a second package only when a file can no longer be described by one purpose.
- `assets/` holds everything the install writes into a repo. It is packed into the program.
- Use the standard library. Adding a dependency needs a reason written in the pull request.

## Shipped skills

- `assets/skills/sxf-*` are copies of skills from `mattpocock/skills`. Keep each one as close to its original as possible, so a new upstream version can be taken over by copying it and re-applying a few lines.
- Edit a shipped skill only where its text contradicts the workflow. Anything the skill does not say is an instruction the program gives, not an edit.
- Every change to a shipped skill is listed in that skill's `NOTICE.md`.
