---
name: ship-it
description: Run make check, commit, push, and open a focused pull request for this repo. Only when the user types /ship-it.
disable-model-invocation: true
---

## Context

- Current branch: !`git branch --show-current`
- Git status: !`git status --short`
- Diff against main: !`git diff --stat main...HEAD`
- Uncommitted diff: !`git diff HEAD --stat`
- Recent commits: !`git log --oneline -10`

## Your task

Do these steps in order. After each step, give the user a one-line status
("Step 2 of 5 done: ..."). If a step fails, stop and report the output.

1. **Check.** Run `make check` (gofmt, go vet, UI type-check, Go tests with
   `-race`). If it fails, stop and show the failing output. Do not continue.

2. **Branch.** If the current branch is `main`, create and check out a new
   branch named for the change, in kebab case: `milestone-N-<name>` for a
   milestone, `fix-<name>` for a fix (see PLAN.md section 12). The repo
   rule is one milestone or one fix per branch.

3. **Commit.** Only if there are uncommitted changes:
   - Run `git status --short` and read the list. Do not commit secrets,
     `data/`, database files, or build output. If one is listed, stop and ask.
   - Stage with `git add -A`.
   - Write one commit: a short subject line (under 70 characters), a blank
     line, then a few `-` bullets that say what changed and why.
   - End the message with the attribution line the system gives for commits.
   - If the working tree is clean, skip this step.

4. **Push.** Run `git push -u origin <branch>`.

5. **Open the pull request.** If the branch already has an open pull request
   (`gh pr view --json url`), report its URL and stop. Otherwise run
   `gh pr create --base main` with:
   - A title under 70 characters, for example `Milestone 2: REST API and auth`.
   - A body with these sections, short and specific:
     - `## Summary`: 1 to 3 sentences on what the change does and why.
     - `## Changes`: at most 5 bullets, grouped by area (`internal/db`,
       `internal/api`, docs).
     - `## Testing`: the `make check` result and a short manual test
       checklist (what to run, what to enter, what to confirm).
   - End the body with the attribution line the system gives for pull requests.
   - Add exactly one release label with `--label`: `bump:patch` for a fix,
     `bump:minor` for a feature or milestone, `bump:major` only for a breaking
     change (an API or database change that old clients or data cannot use).
     Say in the final message which label you picked and why.

Merging the pull request makes the release (see `.github/workflows/`), so do
not create tags or releases yourself. Do not merge the pull request.
Finish with the pull request URL and the version the merge will make.
