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
  Ask for plan approval before implementation. Choose `quick`, `standard` or
  `full` based on risk, as defined in the skill. Keep Astra as the default lead;
  use cheaper workers for implementation and checks.
- For a read-only documentation audit, use `$most-docs-check [area]`.
- For ordinary requests, do only the requested work; do not automatically
  start the issue-to-PR workflow or create branches/commits/PRs.
- Custom agents are defined in `.codex/agents/`. Give each a precise task,
  the base revision, scope, and acceptance criteria. Keep one writer active
  at a time when agents share the checkout.
- The lead owns architecture, planning, delegation, acceptance, git history
  and PR creation. In standard/full, go-qa executes final checks; in quick,
  the single implementation agent owns them. The lead validates results without
  rerunning successful checks. Keep all Before done requirements in CLAUDE.md.
  Subagents never commit, push or deploy. Never merge a PR or deploy without a
  separate request.
- Use the configured agent models and reasoning levels. Prefer Standard speed;
  use faster modes only when the user requests them. Reuse agents on follow-up
  when possible; pass precise changes and previous findings. Keep context and
  command output focused and avoid repeating valid checks on unchanged inputs.
- If a command/tool is unavailable, report what was not verified. Do not
  bypass permissions or claim a check passed without running it.

## Task context

- Identify all affected components before reading implementation details:
  - Most Files: `internal/docsbot/`, `cmd/docsbot/`,
    [product](docs/products/most-files.md).
  - Most Stickers: `internal/stickerbot/`, `cmd/stickerbot/`,
    [product](docs/products/most-stickers.md).
  - Shared core: `internal/platform/`, shared callers, `cmd/docsgen/`,
    relevant `migrations/`, tests and infrastructure.
- Scope is a set, not a single bot. Include all affected bots, consumers,
  migrations, shared contracts and configuration; widen it when evidence
  reveals a dependency. Do not scan unrelated bots or entire directories.
- Read canonical product docs by relevant section only, plus relevant shared
  docs when needed. Legacy product paths are navigation, not content sources.
  Search before opening files and inspect only relevant ranges. Pass scoped
  file paths, acceptance criteria and findings to agents, not full dumps.
- Keep successful command output compact; avoid broad searches with large
  outputs and redundant context gathering. Do not skip necessary checks.

## Local Codex hooks

The project hooks in `.codex/hooks.json` require Python 3.9+ (standard
library), Git, and Go's `gofmt`. Review and trust them with `/hooks`.
`PreToolUse` rejects direct apply_patch edits to generated docs/SQL queries
and common destructive direct Git commands; it is a guardrail, not a sandbox
or a complete shell parser. Shell scripts, command wrappers and non-hooked tools
can bypass these checks. Use the normal generators, keep existing edits,
and leave intentionally destructive Git operations to the user.
`Stop` gives advisory whitespace feedback for staged/unstaged diffs and gofmt
feedback for changed and new non-ignored Go files
without edits, retries or full test runs. It does not replace Before done,
CI, sandbox permissions or human review.

Run hook tests: `python3 -B -m unittest discover -s .codex/hooks`.
See [Codex Hooks](https://learn.chatgpt.com/docs/hooks) for the event contract.

Talk to the user in Russian. Code, code comments, commit messages and PR
titles are in English; PR descriptions are in Russian.
