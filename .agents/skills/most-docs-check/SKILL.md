---
name: most-docs-check
description: Audit most-app documentation against implementation and report discrepancies without editing the repository. Use for a documentation consistency or freshness check.
---

# Most documentation audit

Read AGENTS.md and CLAUDE.md. If the user specifies a file or area, audit
only that scope (map legacy `docs/product.md` and `docs/stickerbot.md` to
`docs/products/most-files.md` with `docs/products/most-files/` and `docs/products/most-stickers.md` respectively);
otherwise audit all of the areas in
`.claude/commands/docs-check.md`. Read that file for the canonical audit
checklist, expected output and public-repository checks. Treat its
Claude-specific argument syntax and tool names as instructions to adapt to
the available Codex tools.

Do not edit, create or delete files in the repository; do not commit or push.
Use targeted read-only file, search and git commands. For generated docs,
the only permitted write is to a temporary directory outside the checkout:
run `go run ./cmd/docsgen -out <temp-dir>` and compare it to
`docs/generated/`. Clean up the temporary directory afterward. If generation
cannot be run, report it as unverified rather than up to date.

Check duplication and public-repository hygiene within the requested scope.
Report sensitive findings privately to the user without repeating secrets or
unfixed vulnerability details, never in a public issue or PR.

Return findings grouped by doc with code references, duplicates and public
hygiene findings in the format defined by the checklist. If verified and
there are no findings, return No discrepancies. List any unverified checks.
