import os
import subprocess
import sys
import tempfile
from pathlib import Path
import unittest
from unittest.mock import patch

from docs_check import check, INDEX, BLOB


class DocsCheckTests(unittest.TestCase):
    def setUp(self):
        self.pages = {"README.md": "[Docs](docs/README.md)", INDEX: "# Map\n"}
        self.makefile = "docs-check:\nunit:\n"

    def errors(self, *other):
        return check(set(self.pages) | set(other), self.pages, self.makefile)[0]

    def test_unicode_anchor_and_duplicate_headings(self):
        self.pages[INDEX] += "[one](page.md#%E7%94%9F%E6%88%90-sha-1)"
        self.pages["docs/page.md"] = "# Page\n## 生成 `SHA`\n## 生成 SHA"
        self.assertEqual(self.errors(), [])
        self.pages["docs/page.md"] = "# Page\n## 生成 SHA"
        self.assertIn("missing anchor", self.errors()[0])

    def test_existing_named_anchor_and_code_sample(self):
        self.pages[INDEX] += '<a id="次序"></a>\n[go](#次序)\n```html\n<a id="other"></a>\n```\n[x](#other)'
        errors = self.errors()
        self.assertEqual(len(errors), 1)
        self.assertIn("#other", errors[0])

    def test_broken_link_case_and_directory(self):
        self.pages[INDEX] += "[dir](../src/) [typo](../src/X.go)"
        errors = self.errors("src/x.go")
        self.assertEqual(len(errors), 1)
        self.assertIn("src/X.go", errors[0])

    def test_fences_do_not_create_links(self):
        self.pages[INDEX] += "````md\n```\n[bad](missing.md)\n```\n````\n`[x](bad)`"
        self.assertEqual(self.errors(), [])
        self.pages[INDEX] += "\n~~~sh"
        self.assertIn("unclosed", self.errors()[0])

    def test_multiline_goal_checks_inner_examples_without_evaluating_markdown(self):
        with tempfile.TemporaryDirectory() as tmp:
            marker = Path(tmp) / "not-executed"
            self.pages[INDEX] += (
                "````markdown\n# Goal [example](missing.md)\n"
                f'```sh\ntouch "{marker}"\n```\n'
                "```text\nexit 'unfinished\n```\n````\n"
            )
            self.assertEqual(self.errors(), [])
            self.assertFalse(marker.exists())
        self.pages[INDEX] += "~~~~md\n```sh\nexit 'unfinished\n```\n```json\n[bad]\n```\n~~~~\n"
        errors = self.errors()
        self.assertEqual(len(errors), 2)
        self.assertIn(f"{INDEX}:12: invalid shell example", errors[0])
        self.assertIn(f"{INDEX}:15: invalid JSON", errors[1])

    def test_goal_missing_the_end_of_its_shell_example(self):
        self.pages[INDEX] += "````markdown\nGoal\n```sh\nexit 3\n````\n"
        self.assertIn("unclosed code fence at line 4", "\n".join(self.errors()))

    def test_goal_fences_are_relative_to_the_outer_indent(self):
        for spaces in (4, 6, 7):
            with self.subTest(spaces=spaces):
                indent = " " * spaces
                self.pages[INDEX] = (
                    "# Map\n   ~~~~markdown\n Goal\n"
                    f"{indent}```sh\nexit 'unfinished\n{indent}```\n   ~~~~\n"
                )
                errors = self.errors()
                if spaces <= 6:
                    self.assertIn(f"{INDEX}:4: invalid shell example", "\n".join(errors))
                else:
                    self.assertEqual(errors, [])

    def test_parse_shell_and_json_without_running_commands(self):
        with tempfile.TemporaryDirectory() as tmp:
            marker = Path(tmp) / "not-executed"
            self.pages[INDEX] += f'```sh\ntouch "{marker}"\n```\n```json\n[1, 2]\n```\n'
            self.assertEqual(self.errors(), [])
            self.assertFalse(marker.exists())
        self.pages[INDEX] += "```bash\ndocker inspect <id> | jq .\n```\n~~~json\n[bad]\n~~~"
        errors = self.errors()
        self.assertEqual(len(errors), 2)
        self.assertIn("invalid shell example", errors[0])
        self.assertIn("invalid JSON", errors[1])

    def test_isolated_cycle_is_not_navigation(self):
        self.pages["docs/a.md"] = "# A\n[to B](b.md)"
        self.pages["docs/b.md"] = "# B\n[to A](a.md)"
        self.assertEqual(len(self.errors()), 2)

    def test_history_requires_immutable_reference_and_retired_instructions(self):
        self.pages[INDEX] += "[original](history/page.md)"
        page = "docs/history/page.md"
        self.pages[page] = "# Old\n[old](" + BLOB + "master/old.md)\n> REQUIRED SUB-SKILL: example"
        self.assertEqual(len(self.errors()), 2)
        self.pages[page] = "# Old\n[old](" + BLOB + "a" * 40 + "/old.md)"
        self.assertEqual(self.errors(), [])
        self.assertIn("missing historical file", check(set(self.pages), self.pages, "", True)[0][0])

    def test_skill_name_description_and_navigation(self):
        path = ".agents/skills/example/SKILL.md"
        self.pages[path] = "---\nname: other\ndescription: \n---\n# Read"
        self.assertEqual(len(self.errors()), 3)
        self.pages[path] = "---\nname: example\ndescription: Explain the status.\n---\n# Read"
        self.pages[INDEX] += f"[`example`](../{path})"
        self.assertEqual(self.errors(), [])

    def test_missing_pins_in_shallow_clone_give_one_recovery_hint(self):
        for name in ("one.md", "two.md"):
            self.pages[INDEX] += f"[source]({BLOB}{'a' * 40}/{name})\n"
        with patch("docs_check.subprocess.check_output", side_effect=["missing\nmissing\n", "true\n"]):
            errors, _, pins = check(set(self.pages), self.pages, "", True)
        self.assertEqual(pins, 2)
        self.assertEqual(len(errors), 1)
        self.assertIn("shallow", errors[0])
        self.assertIn("docs/ci.md", errors[0])

    def test_root_commands_and_multitarget_examples(self):
        self.pages["README.md"] += "\n`make docs-check`\n```sh\nmake unit removed\n```"
        self.assertIn("unknown make target removed", self.errors()[0])

    def test_shared_recipes_are_targets_but_assignments_are_not(self):
        self.makefile += "tool := make\nlocal-up local-repository-up: unit\n\t@true\n"
        self.pages["README.md"] += "\n`make local-up local-repository-up tool`"
        self.assertEqual([error.split()[-1] for error in self.errors()], ["tool"])

    def test_make_options_and_assignments_do_not_hide_obsolete_targets(self):
        self.pages["README.md"] += "\n`make -n stale`\n```sh\nmake GO=go unit \\\n  retired\nmake -C web other\n```"
        self.assertEqual([error.split()[-1] for error in self.errors()], ["stale", "retired"])

    def test_research_links_must_keep_the_original_revision(self):
        self.pages[INDEX] += "[research](research/README.md)"
        self.pages["docs/research/README.md"] = "# Notes\n[study](" + BLOB + "master/docs/research/study.md)"
        self.assertRegex("\n".join(self.errors()), "full commit ID")

    def test_table_column_loss_inside_inline_code(self):
        self.pages[INDEX] += (
            "| Field | Values |\n| :--- | ---: |\n| flavor | `a\\|b` |\n"
            "| state | `partial|complete` |\n\n```text\n| a | b |\n| c |\n```")
        self.assertEqual(self.errors(), ["docs/README.md:5: expected 2 table cells, found 3"])

    def test_reject_broken_paths_even_in_plain_text_references(self):
        self.pages[INDEX] += "See `docs/superpowers/plans/old.md` or `docs/README.md`.\n"
        self.pages[INDEX] += "```text\n`docs/example.md`\n```"
        self.assertEqual(self.errors(), ["docs/README.md:2: missing docs/superpowers/plans/old.md"])

    def test_reject_unexpected_line_breaks_in_pinned_objects(self):
        self.pages[INDEX] += "[old](" + BLOB + "a" * 40 + "/a%0Ab)"
        self.assertIn("invalid historical path", "\n".join(self.errors()))

    def test_untracked_index_cannot_link_to_ignored_file_or_symlink(self):
        self.check_untracked_index()

    def test_temporary_repo_ignores_callers_git_directory(self):
        with tempfile.TemporaryDirectory() as caller:
            git_dir = Path(caller) / ".git"
            with patch.dict(os.environ, GIT_DIR=str(git_dir), GIT_WORK_TREE=caller):
                self.check_untracked_index()
            self.assertFalse(git_dir.exists())

    def check_untracked_index(self):
        # Even with a target directory, git init honors an inherited GIT_DIR.
        # Keep initialization and the child checker in the same disposable repo.
        env = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
        env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        with tempfile.TemporaryDirectory() as root:
            work = Path(root)
            subprocess.run(["git", "init", "-q", root], env=env, check=True)
            (work / "docs").mkdir()
            (work / "README.md").write_text(self.pages["README.md"])
            (work / "Makefile").write_text(self.makefile)
            (work / INDEX).write_text("# Index\n[notes](private.md) [external](linked.md)")
            (work / ".gitignore").write_text("private.md\n")
            (work / "docs/private.md").write_text("# Private")
            (work / "docs/linked.md").symlink_to("private.md")
            result = subprocess.run([sys.executable, "-B", str(Path(__file__).with_name("docs_check.py").resolve())],
                                    cwd=root, env=env, text=True, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("missing docs/private.md", result.stderr)
            self.assertIn("missing docs/linked.md", result.stderr)
