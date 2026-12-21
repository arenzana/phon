## What and why

<!-- What does this change, and why? Link the issue: "Fixes #123". -->

## Checklist

- [ ] Tests added or updated, and `go test -race ./...` passes
- [ ] `gofmt -l .` prints nothing and `go vet ./...` is clean
- [ ] Web changes: `npx tsc --noEmit -p .` and `npx vitest run` pass in `web/`
- [ ] Docs updated where needed (`docs/api.md`, `docs/CONFIGURATION.md`, `.env.example`, `CHANGELOG.md`)
- [ ] API breaking change: `api_level` raised (or none)
- [ ] Every commit is signed off (`git commit -s`, see CONTRIBUTING.md)
