# AGENTS.md — Most / Codex

Most is a series of Telegram bots built on a shared Go core.

## Project rules

Before planning, editing or reviewing, read the repository's [CLAUDE.md](CLAUDE.md).
It is the canonical source of architecture boundaries, code rules, testing
requirements, documentation ownership and working style for both tools.
Read the relevant sections of `docs/code_conventions.md` before writing code
and `docs/texts.md` before changing user-facing text. Do not duplicate the
shared rules here or maintain separate versions of them.

Use Codex's own tools and the equivalents below instead of Claude-specific
commands or agent tooling. Follow the shared rules even for standalone tasks.

## Codex workflow

- For a GitHub issue end-to-end, use the `$most-task <issue number>` skill.
  Ask for plan approval before implementation. The lead delegates to
  `go-dev`, then `go-qa`, then `go-reviewer`, waiting for each stage.
- For a read-only documentation audit, use `$most-docs-check [area]`.
- For ordinary requests, do only the requested work; do not automatically
  start the issue-to-PR workflow or create branches/commits/PRs.
- Custom agents are defined in `.codex/agents/`. Give each a precise task,
  the base revision, scope, and acceptance criteria. Keep one writer active
  at a time when agents share the checkout.
- The lead owns git history, final checks and PR creation. Subagents never
  commit, push or deploy. Never merge a PR or deploy without a separate request.
- If a command/tool is unavailable, report what was not verified. Do not
  bypass permissions or claim a check passed without running it.

Talk to the user in Russian. Code, code comments, commit messages and PR
titles are in English; PR descriptions are in Russian.
