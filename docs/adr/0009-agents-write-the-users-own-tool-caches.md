# Agents write the user's own tool caches

The folders that the installer proposes for a known dev-tool are the caches that the user's own shell uses, such as `~/.cache/uv` or `~/.nuget/packages`. sxf keeps no cache of its own for agents.

A process that can write such a cache can change what a later install uses. In a test, a changed file in the cache was installed by uv, built by Go, compiled by cargo and restored by .NET with no error. Only npm checks a cached package against the lockfile.

sxf accepts this. Each of these tools shares one cache between all projects and all processes of a user, and protects no project against another. sxf is not stricter than the tools that it runs.

The proposal for a known dev-tool holds only cache folders. It never holds a folder with configuration, credentials or programs. For .NET, the proposal holds the global packages folder, the HTTP cache and `~/.dotnet/toolResolverCache`. It does not hold `~/.dotnet` or `~/.nuget`. A run skips an entry that is a folder on `PATH` or that contains one, and warns.

## Considered options

- Give agents a cache that sxf owns, and set variables such as `UV_CACHE_DIR` to folders in it. Cargo has no variable for its registry alone, and a moved `CARGO_HOME` loses its credentials and configuration. Each dependency would be on the disk twice, and no tool would clean the second copy. sxf would maintain a table of variables for each tool. Dropped.
- Give each repository its own agent cache. Each repository would download the same dependencies again. Dropped.

## Consequences

Cargo is not a known dev-tool. Cargo keeps its lock files in the root of its home folder, beside `bin/` and `credentials.toml`. With only `registry` and `git` writable, cargo 1.93.1 continues with no lock. In a test with six parallel cold builds, two to five builds failed in each of ten rounds with `File exists`. A second attempt passed, and no file was damaged. A repository can list `~/.cargo/registry` and `~/.cargo/git` by hand for work with one agent at a time.

Inside each writable folder, Codex keeps `.git`, `.agents`, `.codex` and `.aws` read-only. Codex protects nothing else, so an entry must stay narrow. sxf refuses the home directory itself and `/` as entries.
