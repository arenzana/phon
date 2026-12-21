# Contributing to Phon

Thanks for helping. This file covers building, testing, the sign-off rule
and what is in scope.

## Before you start

- **Discuss big changes in an issue first**: new features, new
  dependencies, schema changes, API changes, anything that touches many
  files. A short issue saves you from writing code that will not be merged.
- Small fixes (typos, clear bugs, docs) can go straight to a pull request.

## Scope

- **The native Apple app is not in this repository.** Report app problems
  in the app's own channels. Server-side needs of the app belong here.
- **The AI stack is deliberately fixed**: Parakeet or Desert Ant Voz for
  speech, Anthropic for chapters and sponsor reads. Pull requests that add
  other providers, model pickers or local LLMs will be declined. Keeping one
  measured configuration keeps the server simple and the results
  predictable.
- The design of the web app is fixed too. Visual changes need an issue
  first.

## Building

You need Go (the version in `go.mod`), Node.js with npm, and ffmpeg on your
`PATH` for the audio tests.

```sh
# The web app first: the Go binary embeds web/dist.
cd web && npm ci && npx vite build && cd ..

# The server.
go build ./cmd/phon
```

Run it locally with an `http://localhost` origin:

```sh
export PHON_MASTER_KEY=$(openssl rand -base64 32) PHON_DATA=./dev-data \
       PHON_ORIGIN=http://localhost:8080 PHON_SETUP_TOKEN=dev
./phon
```

Keep `PHON_MASTER_KEY` for the same data directory, or the stored keys
cannot be read. `PHON_DEV_ALLOW_PRIVATE_FEEDS=1` lets this development
server fetch feeds from your own machine. All settings are in
[docs/CONFIGURATION.md](docs/CONFIGURATION.md).

## Checks

Run these before you open a pull request. CI (`.github/workflows/ci.yml`)
runs the same, plus `govulncheck`, a gitleaks secret scan and a Docker build
with a `/healthz` smoke test.

```sh
gofmt -l .                     # must print nothing
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
go test -race ./...            # needs ffmpeg on PATH
cd web && npx tsc --noEmit -p . && npx vitest run
```

Format Go code with `gofmt` (or `goimports`). Add tests for new behaviour
and for bugs you fix.

## Changes to the API, settings or schema

- **API**: update [docs/api.md](docs/api.md) in the same pull request. A
  breaking change must raise `api.Level` (`api_level` in `GET /api/server`).
- **Settings**: a new environment variable goes in
  [docs/CONFIGURATION.md](docs/CONFIGURATION.md) and `.env.example`.
- **Database**: add a new numbered file in `internal/store/migrations`.
  Migrations are forward-only; never edit one that has been released.
- Add a line under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md) for
  anything a user or client would notice.

## Sign your commits (DCO)

Phon uses the [Developer Certificate of Origin](https://developercertificate.org/)
1.1. Every commit must carry a `Signed-off-by` line with your real name and
email:

```
Signed-off-by: Jane Doe <jane@example.org>
```

`git commit -s` adds it for you. To sign off commits you already made:
`git rebase --signoff main`, then force-push your branch.

By signing off you certify that you wrote the change, or otherwise have the
right to submit it, under the project's licence (AGPL-3.0-or-later; MIT for
`deploy/voz`). It is not a copyright assignment: you keep your copyright.
Pull requests with unsigned commits cannot be merged.

## Pull requests

- One topic per pull request. Keep it small enough to review.
- Explain what changed and why. Link the issue.
- Fill in the checklist in the pull request template.
- Be patient: this is a small project, reviewed by people in their own time.

Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Releases (maintainers)

1. Move the `[Unreleased]` entries in `CHANGELOG.md` under a new
   `## [X.Y.Z] - YYYY-MM-DD` heading, and list any new migrations.
2. Commit, then tag the commit on main: `git tag -s vX.Y.Z -m "Phon X.Y.Z"`
   (pre-releases: `vX.Y.Z-rc.1`), and push the tag.
3. `.github/workflows/release.yml` checks that the changelog has the
   version, builds and pushes `ghcr.io/arenzana/phon` for amd64 and arm64
   with an SBOM and provenance, signs it with cosign, and creates the GitHub
   Release from the changelog section.

Versions follow SemVer. While the version is 0.x, a minor release may break
the API (and bumps `api_level` in `GET /api/server` when it does); a patch
release only fixes. Released migrations are never edited.
