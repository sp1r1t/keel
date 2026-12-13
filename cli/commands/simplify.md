---
description: Review the whole body of work on this branch and make it simpler, without changing what it does
argument-hint: [<base commit or branch>]
---

# Simplify — Review Your Complete Body of Work

Review the complete body of work, not the last edit, and leave it simpler than you found it. What the
code does stays exactly the same: the tests that were green stay green.

## The work

`$ARGUMENTS` — the base to compare against. Without one, use the branch's fork point from the main
branch (`git merge-base HEAD main`, or `master`), plus anything uncommitted. Start with
`git diff --stat <base>` and `git diff <base>`, then read the files the diff touches around the changed
parts.

## What to look for

1. **Missed opportunities for simplicity.** Code that is longer, more indirect or more general than
   its one use needs: a helper used once, a flag nobody sets, a layer that only passes values on.
   Apply them.
2. **Code that makes sense to share.** Two places that do the same thing, or new code that repeats a
   helper the project already has. Reuse it. Do not invent an abstraction for two lines that only
   look alike.
3. **Code that is now dead.** Functions, branches, parameters, imports, files and tests that nothing
   reaches any more after this work. Remove them.
4. **Leftovers from previous attempts.** Debug output, commented-out code, half-renamed names, unused
   variables, files from an approach that was abandoned, TODOs that this work already resolved.
5. **Shortcuts that were taken.** A hard-coded value that belongs in the existing config, an error
   swallowed instead of handled, a test skipped or weakened to get green, a workaround around a
   constraint. Do them properly.

## Rules

- **Only the work under review.** Do not tidy code that this work did not touch, unless it became
  dead because of it.
- **No new behaviour, no new features.** If doing a shortcut properly would change behaviour,
  stop and list it instead of changing it.
- **Verify as you go.** After each change run the tests of the files you touched. At the end run the
  project's usual checks once.
- **Small and honest.** If the work is already simple, say so and change nothing. Do not make
  changes to have something to report.

## Report

End with a short list, one line each:

- **Changed:** what you simplified, shared, removed or did properly, with the file.
- **Left as is:** what you found but did not change, and why (it would change behaviour, it is
  outside the work, it needs the user's decision).
- **Checks:** what you ran and whether it was green.
