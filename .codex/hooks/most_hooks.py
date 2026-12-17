"""Local Codex hook handlers. Never mutate files or print tool payloads."""

import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys


PATCH_HEADER = re.compile(r"^\*\*\* (?:Add File|Update File|Delete File|Move to): (.+)$", re.M)


def run(args, cwd):
    return subprocess.run(
        args, cwd=cwd, capture_output=True, timeout=3, check=False
    )


def repo_root(cwd):
    result = run(["git", "rev-parse", "--show-toplevel"], cwd)
    if result.returncode:
        raise RuntimeError("Git root unavailable")
    return Path(os.fsdecode(result.stdout.rstrip(b"\n"))).resolve()


def deny(reason):
    return {
        "hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "permissionDecision": "deny",
            "permissionDecisionReason": reason,
        }
    }


def generated_patch(command, cwd, root):
    for match in PATCH_HEADER.finditer(command):
        path = (Path(cwd) / match.group(1)).resolve()
        if not path.is_relative_to(root):
            continue
        relative = path.relative_to(root)
        if relative.parts[:2] == ("docs", "generated"):
            return "Generated documentation must be regenerated with make docs."
        if relative.name.endswith(".sql.go"):
            return "Generated SQL queries must be regenerated with make sqlc."
    return None


def dangerous_git(command):
    # Deliberately recognize simple direct commands only, not arbitrary shell.
    try:
        words = shlex.split(command)
    except ValueError:
        return None
    if len(words) < 2 or words[0] != "git":
        return None
    action = words[1]
    flags = []
    for word in words[2:]:
        if word == "--":
            break
        flags.append(word)
    short_flags = "".join(
        flag[1:] for flag in flags if flag.startswith("-") and not flag.startswith("--")
    )
    if action == "reset" and "--hard" in flags:
        return "git reset --hard can discard work. Keep existing edits."
    if action == "clean" and ("--force" in flags or "f" in short_flags):
        safe = "--dry-run" in flags or "n" in short_flags
        interactive = "--interactive" in flags or "i" in short_flags
        if not safe and not interactive:
            return "git clean -f can remove untracked work. Use a dry run or ask the user."
    if action == "push" and ("--force" in flags or "f" in short_flags):
        if "--dry-run" not in flags and "n" not in short_flags:
            return "Unconditional force-push is disabled for agent commands."
    return None


def pre_tool(event):
    command = event.get("tool_input", {}).get("command")
    if not isinstance(command, str):
        return {}
    if event.get("tool_name") == "Bash":
        reason = dangerous_git(command)
    elif event.get("tool_name") == "apply_patch":
        cwd = event["cwd"]
        reason = generated_patch(command, cwd, repo_root(cwd))
    else:
        return {}
    return deny(reason) if reason else {}


def changed_go_files(root):
    # Include both index and working tree paths, plus non-ignored new files.
    queries = [
        ["git", "diff", "--name-only", "-z", "--diff-filter=ACMRT"],
        ["git", "diff", "--cached", "--name-only", "-z", "--diff-filter=ACMRT"],
        ["git", "ls-files", "--others", "--exclude-standard", "-z"],
    ]
    names = set()
    for query in queries:
        result = run(query, root)
        if result.returncode:
            raise RuntimeError("Changed files unavailable")
        names.update(os.fsdecode(name) for name in result.stdout.split(b"\0") if name)
    return sorted(
        name for name in names
        if name.endswith(".go")
        and (root / name).is_file()
        and not (root / name).is_symlink()
        and (root / name).resolve().is_relative_to(root)
    )


def working_tree_warnings(root):
    warnings = []
    for args, label in [
        (["git", "diff", "--check"], "unstaged diff"),
        (["git", "diff", "--cached", "--check"], "staged diff"),
    ]:
        result = run(args, root)
        if result.returncode:
            warnings.append(f"Check {label}: git diff --check did not pass.")

    go_files = changed_go_files(root)
    if go_files:
        # Read-only: the hook must not race other agents by rewriting files.
        try:
            result = run(["gofmt", "-l", *[f"./{name}" for name in go_files]], root)
        except (FileNotFoundError, subprocess.TimeoutExpired):
            warnings.append("gofmt unavailable or timed out; formatting not verified.")
        else:
            if result.returncode:
                warnings.append("gofmt could not parse or check all changed Go files.")
            elif result.stdout:
                warnings.append("Changed Go files need gofmt. Inspect the changes before committing.")
    return warnings


def stop(event):
    if event.get("permission_mode") == "plan" or event.get("stop_hook_active"):
        return {}
    warnings = working_tree_warnings(repo_root(event["cwd"]))
    if not warnings:
        return {}
    # Advisory only: read-only reviews may run against somebody else's changes.
    return {"systemMessage": "Most hooks: " + " ".join(warnings)}


def main():
    try:
        event = json.load(sys.stdin)
        if event["hook_event_name"] == "PreToolUse":
            result = pre_tool(event)
        elif event["hook_event_name"] == "Stop":
            result = stop(event)
        else:
            result = {}
    except (OSError, ValueError, TypeError, KeyError, AttributeError,
            RuntimeError, subprocess.TimeoutExpired):
        # Do not echo command strings, source text, paths or environment values.
        result = {"systemMessage": "Most hook check unavailable; not verified."}
    print(json.dumps(result))


if __name__ == "__main__":
    main()
