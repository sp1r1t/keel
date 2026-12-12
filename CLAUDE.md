# Keel

## Committing

Commit only with `scripts/commit -m "Subject" [-m "Body"] [path...]`, never with a plain `git commit`.
It stages, checks the message (subject at most 72 characters, no Co-Authored-By or other tool credit
lines), sets the author to the public GitHub address, runs gofmt, go vet and go test for Go changes,
and then commits. `scripts/commit --help` lists the steps. The hooks in `.githooks` refuse a plain
commit that breaks the message or author rules.
