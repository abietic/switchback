import subprocess
import sys
import tempfile
from pathlib import Path
import unittest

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
        self.pages[INDEX] += "````md\n```\n[bad](missing.md)\n````\n`[x](bad)`"
        self.assertEqual(self.errors(), [])
        self.pages[INDEX] += "\n~~~sh"
        self.assertIn("unclosed", self.errors()[0])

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

    def test_root_commands_and_multitarget_examples(self):
        self.pages["README.md"] += "\n`make docs-check`\n```sh\nmake unit removed\n```"
        self.assertIn("unknown make target removed", self.errors()[0])

    def test_untracked_page_enters_audit_while_ignored_file_cannot_mask_missing_link(self):
        with tempfile.TemporaryDirectory() as root:
            work = Path(root)
            subprocess.run(["git", "init", "-q", root], check=True)
            (work / "docs").mkdir()
            (work / "README.md").write_text(self.pages["README.md"])
            (work / "Makefile").write_text(self.makefile)
            (work / INDEX).write_text("# Index\n[notes](private.md)")
            (work / ".gitignore").write_text("private.md\n")
            (work / "docs/private.md").write_text("# Private")
            result = subprocess.run([sys.executable, "-B", str(Path(__file__).with_name("docs_check.py").resolve())],
                                    cwd=root, text=True, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("missing docs/private.md", result.stderr)
