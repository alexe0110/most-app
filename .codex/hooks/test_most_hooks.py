"""Exercise hook decisions using isolated temporary Git repositories."""

import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

import most_hooks


SCRIPT = Path(__file__).with_name("most_hooks.py").resolve()


class HooksTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.git("init", "-q")
        self.git("config", "user.name", "Hook Test")
        self.git("config", "user.email", "test@example.invalid")
        self.git("commit", "--allow-empty", "-qm", "initial")

    def git(self, *args):
        subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)

    def hook(self, event, **kwargs):
        payload = {"hook_event_name": event, "cwd": str(self.root), **kwargs}
        return self.call(payload)

    def call(self, payload):
        result = subprocess.run(
            [sys.executable, "-B", str(SCRIPT)],
            input=json.dumps(payload), text=True, capture_output=True, check=True,
            cwd=self.root, timeout=10,
        )
        self.assertEqual(result.stderr, "")
        return json.loads(result.stdout)

    def pre(self, tool, command, **kwargs):
        return self.hook("PreToolUse", tool_name=tool, tool_input={"command": command}, **kwargs)

    def assertDenied(self, result):
        self.assertEqual(result["hookSpecificOutput"]["permissionDecision"], "deny")

    def test_generated_patch(self):
        for header in [
            "Update File: docs/generated/schema.md",
            "Add File: internal/example.sql.go",
            "Delete File: internal/example.sql.go",
            "Move to: docs/generated/renamed.md",
        ]:
            with self.subTest(header=header):
                self.assertDenied(self.pre("apply_patch", "*** " + header + "\n"))
        (self.root / "docs").mkdir()
        self.assertDenied(self.pre(
            "apply_patch", "*** Update File: generated/schema.md\n",
            cwd=str(self.root / "docs"),
        ))

    def test_normal_edits_and_generation(self):
        for tool, command in [
            ("apply_patch", "*** Update File: docs/model.md\n"),
            ("apply_patch", "*** Update File: docs/generated-notes.md\n"),
            ("apply_patch", "*** Update File: internal/service.go\n"),
            ("apply_patch", "*** Update File: README.md\n+*** Update File: docs/generated/schema.md\n"),
            ("Bash", "make docs"),
            ("Bash", "make sqlc"),
        ]:
            with self.subTest(command=command):
                self.assertEqual(self.pre(tool, command), {})

    def test_destructive_git(self):
        for command in ["git reset --hard HEAD", "git clean -fd", "git push --force origin main", "git push -f"]:
            with self.subTest(command=command):
                self.assertDenied(self.pre("Bash", command))

    def test_safe_git(self):
        for command in [
            "git diff", "git reset --soft HEAD", "git clean -fdn", "git clean -fi",
            "git push --force-with-lease", "git push --dry-run --force",
            "git commit -m 'git reset --hard'", "echo 'git clean -fd'",
        ]:
            with self.subTest(command=command):
                self.assertEqual(self.pre("Bash", command), {})

    def test_clean_tree_and_plan(self):
        self.assertEqual(self.hook("Stop"), {})
        (self.root / "notes.md").write_text("line with trailing space \n")
        self.git("add", "notes.md")
        self.assertEqual(self.hook("Stop", permission_mode="plan"), {})
        self.assertEqual(self.hook("Stop", stop_hook_active=True), {})

    def test_whitespace_in_staged_and_unstaged_diff(self):
        path = self.root / "notes.md"
        path.write_text("clean\n")
        self.git("add", "notes.md")
        self.git("commit", "-qm", "notes")
        path.write_text("staged trailing space \n")
        self.git("add", "notes.md")
        path.write_text("unstaged trailing space \n")
        message = self.hook("Stop")["systemMessage"]
        self.assertIn("Check staged diff", message)
        self.assertIn("unstaged diff", message)
        self.assertNotIn("trailing space", message)

    def test_gofmt_arguments_and_missing_tool(self):
        path = self.root / "new file.go"
        path.write_text("package main\n")
        original_run = most_hooks.run

        def fake_run(args, cwd):
            if args[0] == "gofmt":
                self.assertEqual(args, ["gofmt", "-l", "./new file.go"])
                return subprocess.CompletedProcess(args, 0, b"new file.go\n", b"")
            return original_run(args, cwd)

        with mock.patch.object(most_hooks, "run", side_effect=fake_run):
            self.assertIn("need gofmt", " ".join(most_hooks.working_tree_warnings(self.root)))

        def missing_run(args, cwd):
            if args[0] == "gofmt":
                raise FileNotFoundError()
            return original_run(args, cwd)

        with mock.patch.object(most_hooks, "run", side_effect=missing_run):
            self.assertIn("not verified", " ".join(most_hooks.working_tree_warnings(self.root)))
        self.assertEqual(path.read_text(), "package main\n")

    @unittest.skipUnless(shutil.which("gofmt"), "gofmt required")
    def test_gofmt_checks_new_and_staged_files_without_editing(self):
        path = self.root / "new file.go"
        source = "package main\nfunc example(){println(1)}\n"
        path.write_text(source)
        for staged in [False, True]:
            if staged:
                self.git("add", path.name)
            with self.subTest(staged=staged):
                self.assertIn("need gofmt", self.hook("Stop")["systemMessage"])
                self.assertEqual(path.read_text(), source)

    def test_malformed_event_is_reported(self):
        self.assertIn("not verified", self.call({})["systemMessage"])


if __name__ == "__main__":
    unittest.main()
