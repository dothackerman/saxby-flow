---
name: release
description: Prepare and publish a saxby-flow release, including its changelog pull request and release tag.
---

# Release

1. Inspect the latest release, current default branch, merged changes, open issues, and release workflow. Confirm the requested version and identify notable changes since the previous tag. Report relevant known issues.
2. On a branch, move the applicable `Unreleased` entries into a dated version section in `CHANGELOG.md`. Add missing user-visible changes from the merged work. Leave an empty `Unreleased` section for future changes.
3. Verify the changes and open a pull request into the default branch. Follow the current branch rules and obtain the required approval before merging. If approval is outstanding, report the PR and wait; do not bypass the rules.
4. After merging, capture the PR merge commit and fetch the remote default branch. Confirm the merge commit is on that branch. Check out a local branch at the merge commit with the remote default branch as its upstream, and run `scripts/check-release.sh <version>`. Confirm the tag does not already exist locally or on the remote.
5. Create and push an annotated `v<version>` tag on that same merge commit. The tag triggers `.github/workflows/release.yml`; watch the run and verify the published release, version, and assets. If the workflow fails, report the failure and investigate before retrying.
