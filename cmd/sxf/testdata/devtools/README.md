# Real known dev-tool tests

`TestRealDevTools` runs every entry in the installer's `knownDevTools` table.
To cover another tool, add its installer table entry and a directory here named
after the tool. Put a small project with its tracked marker and lockfile in that
directory, and a `run` shell script that performs a cold install or build. The
script runs in a writable copy of the fixture, with a fresh home. It must fail
when the home has no writable folders and pass when only the installer's
proposed folders are writable. Both runs isolate Yarn Classic’s temporary fallback caches. The pnpm fixture configures a store under the test home so pnpm cannot silently switch to a shared store on the filesystem.

Install the tool and Python 3 to run `go test ./cmd/sxf -run TestRealDevTools`.
Missing tools are skipped locally and fail in CI. The Linux and macOS jobs run
on pull requests and weekly. They pair the two supported Go and .NET lines
with Node LTS, Yarn Classic and modern Yarn. Update the SDK matrix in
`.github/workflows/ci.yml` when .NET support changes. Scheduled failures appear
in the repository’s Actions checks.
