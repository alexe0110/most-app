---
description: Run one issue end-to-end with go-dev → go-qa → go-reviewer
argument-hint: <issue number> [extra instructions]
---
Arguments: $ARGUMENTS
The first token of the arguments is the issue number N; everything after it is extra instructions for this task.

Task: issue #N in alexe0110/most-app. Read it: `gh api repos/alexe0110/most-app/issues/N`.

You are the lead. Work in plan mode: one plan, I approve it, then run without stopping: go-dev → go-qa → go-reviewer. Fix reviewer blockers and majors with go-dev. Do not merge.

- Precondition: no other open PRs (`gh pr list`). If there are — tell me and continue, describe conflicts in the PR.
- Branch from fresh main, ASCII name `N-<short-slug>`. One PR, `Closes #N`, one commit per logical step.
- Follow CLAUDE.md. Read only what the issue needs; line numbers in issues may be stale — use Grep.
- Stay in scope. Problems found elsewhere go to the PR description, not the code.
- New dependencies only if the issue explicitly allows; then compare candidates in the plan and wait for my approval.
- Local files under docs/reviews/ that are not in git are reference material: read them when the issue points to them, never commit them.
- Integration tests: write and update them, but never run `make test-int` locally (no Docker); check `go vet -tags integration ./...`; CI runs them.
- Checks: `make sqlc` without diff (if SQL changed), `make docs` without diff, `make lint && make test`, `go vet -tags integration ./...`.
- Manual checks on the dev bot: a checklist in the PR description for me, don't perform them.

Language: talk to me, write the final message and the PR description in Russian. Code, comments, commit messages and the PR title — in English (conventional commits).

Final message — a short list in Russian:
✅ сделано · ⚠️ частично · 🚫 не воспроизвелось · ❓ нужно решение
format: <эмодзи> <шаг> <что изменилось>; last line: PR link and lint/test/vet status.