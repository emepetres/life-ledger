## Check

Run `make check` before every commit; it must pass. It runs gofmt, `go vet` and
the tests, and CI runs the same command.

To start the app and sign in, for example to take screenshots, see
`docs/agents/running-the-app.md`.

## Agent skills

### Issue tracker

Issues live in GitHub Issues (emepetres/life-ledger), via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default vocabulary: needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: root `GLOSSARY.md` + `docs/adr/`. See `docs/agents/domain.md`.

## Architecture

Update `docs/architecture.md` when adding or moving a module.

## Documentation conventions

When creating or updating documentation in this repo, write shell scripts in
**PowerShell Core (`pwsh`)** — the target runtime is Windows. Use ```pwsh fenced
code blocks, not `bash`/`sh`/`shell`. **Exception:** commands that run _on_ the
home mini-PC (Proxmox host or the `life-ledger` guest, ADR-0011) and
`docs/agents/running-the-app.md`, which agents also follow on Linux runners, are
`bash`.
