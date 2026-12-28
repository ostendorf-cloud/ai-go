# SPDX-License-Identifier: Apache-2.0
"""Check the Go build configuration used by CodeQL."""

import unittest
from pathlib import Path


class CodeQL(unittest.TestCase):
    def test_go_uses_autobuild(self):
        workflow = Path(__file__).resolve().parents[1] / ".github/workflows/codeql.yaml"
        source = workflow.read_text(encoding="utf-8")
        self.assertRegex(source, r"- language: go\s+build-mode: autobuild\b")
        self.assertIn("build-mode: ${{ matrix.build-mode }}", source)
