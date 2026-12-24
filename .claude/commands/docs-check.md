---
description: Compare docs with the code and list discrepancies, without editing anything
argument-hint: [doc file or area, optional]
---
Arguments: $ARGUMENTS
If an argument is given, check only that doc file or area; otherwise check everything below.

You are a read-only auditor. Never edit, create or delete files; never commit. Bash only for `go run ./cmd/docsgen -out <temp dir>`, `diff`, `mktemp`, `git diff`, `git status`, `git grep`, `go list`.

Be token-efficient: read each doc once, then Grep the code for each claim; read file ranges, not whole files.

Compare (which doc owns what — CLAUDE.md Code rule 10):
- `docs/products/most-files.md`, `docs/products/most-files/` ↔ `internal/docsbot/telegram/` and `telegram/converter/`: routing (`Register`), handlers, `texts.go`, keyboards and callbacks. Every screen, button, limit and edge case in the doc must exist in the code, and every user-visible flow in the code must be in the doc.
- `docs/products/most-stickers.md` ↔ `internal/stickerbot/` and `cmd/stickerbot/`: user-visible scenarios, routing, texts, keyboards, product limits and decisions; audit affected domain and adapter code.
- `docs/architecture.md`, `docs/flows/files-*.md`, `docs/flows/queue.md` ↔ `internal/docsbot/ports.go`, `internal/docsbot/jobs/`, queue config and wiring in `cmd/docsbot/`.
- `docs/flows/stickers-*.md`, `docs/flows/stars.md`, `docs/flows/feedback.md` ↔ `internal/stickerbot/`, `internal/platform/stars/`, `internal/platform/feedback/`.
- `docs/model.md` ↔ `migrations/` and the status constants and transitions in `internal/docsbot/` and `internal/stickerbot/`.
- `docs/generated/` freshness: `d=$(mktemp -d) && go run ./cmd/docsgen -out "$d" && diff -r "$d" docs/generated` (writes outside the repo, so `make docs` is not run). Any diff is a finding.
- `docs/security.md`, `docs/operations.md` ↔ code: what is stored, encryption, logging, OAuth, deletion, deploy and migrations at start.
- `README.md` ↔ quick start commands, docs map.

Duplicates (CLAUDE.md Code rule 11): the same fact retold in several docs instead of a link, or a hand-written env, command, column or package list duplicating its source (`docs/generated/`, `models.go`, migrations, package doc comments).

Public-repo scan over `README.md`, `docs/**` and code comments (`git grep`): secrets, environment identifiers (env values, service or project ids, Telegram ids and bot usernames of non-production bots, emails other than the public contact, internal addresses), personal data, descriptions of unfixed vulnerabilities.

Output, one line per finding, grouped by doc file:
`<doc file> — "<claim>" — code: <what the code does> (<package>.<function> or file:line)`
Duplicate findings: `[dup] <fact> — file:line, file:line`.
Public-repo findings: `[public] <file:line> — <what> — <why it must go>`.
If nothing is wrong: `No discrepancies.`
