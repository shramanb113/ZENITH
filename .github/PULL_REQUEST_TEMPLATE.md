## What and why

<!-- What changes for someone using ZENITH, and the issue it closes ("Closes #123"). -->

## How you checked it

<!-- Commands you ran and what they showed. -->

<!-- CI checks this form: fill both sections and keep every line below. Tick each line,
     or end it with "n/a: <reason>" if it does not apply to your change. -->

- [ ] A test that fails without this change (or say why there is none)
- [ ] `gofmt` and `go vet ./...` are clean
- [ ] Tests pass with `CGO_ENABLED=0`, and with `CGO_ENABLED=1` if you have a C compiler
- [ ] Ranking or lexical changes: Recall@10 and latency, before and after
- [ ] On-disk format changes: migration and golden-file test (see `design/FORMAT.md`)
