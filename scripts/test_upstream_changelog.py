import unittest

from upstream_changelog import PENDING, block, merge, section


class ChangelogTests(unittest.TestCase):
    def test_exact_and_nested_sections(self):
        md = """# Changelog
## 1.3.40
wrong
## [v1.3.4](https://example.org) - 2026-01-01
### Patch Changes
- wanted
```text
## Ignore this inside the fence
```
- still wanted
## 1.3.3
old
"""
        expected = "### Patch Changes\n- wanted\n```text\n## Ignore this inside the fence\n```\n- still wanted"
        self.assertEqual(section(md, "1.3.4"), expected)
        self.assertEqual(section(md, "1.3.41"), "")

    def test_fill_pending_without_overwriting_notes(self):
        original = merge("Packaging notes.", block("", "1.3.4", "main", "pending"))
        original += "\nNotes after section."
        self.assertIn(PENDING, original)
        updated = merge(original, block("- update", "1.3.4", "main", ""))
        self.assertNotIn(PENDING, updated)
        self.assertTrue(updated.startswith("Packaging notes."))
        self.assertTrue(updated.endswith("Notes after section."))
        self.assertEqual(updated.count("- update"), 1)


if __name__ == "__main__":
    unittest.main()
