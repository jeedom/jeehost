"""Exercise release orchestration without any GitHub writes or credentials."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "scripts/release.sh"
FAKE_GH = r'''#!/usr/bin/env python3
import json, os, sys
a = sys.argv[1:]
with open(os.environ["GH_CALL_LOG"], "a") as out:
    out.write(json.dumps(a) + "\n")
if a[:2] == ["release", "view"]:
    state = os.environ["TEST_RELEASE_STATE"]
    if state == "absent":
        print("release not found", file=sys.stderr)
        sys.exit(1)
    print("true" if state == "draft" else "false")
elif a[0] == "api":
    state = os.environ["TEST_TAG_STATE"]
    if state in ("absent", "forbidden"):
        code = 404 if state == "absent" else 403
        print(json.dumps({"message": "Not Found" if code == 404 else "Forbidden"}))
        print("gh: API error (HTTP %d)" % code, file=sys.stderr)
        sys.exit(1)
    print("commit\t" + (os.environ["RELEASE_COMMIT"] if state == "matching" else "b" * 40))
elif a[:2] not in (["release", "create"], ["release", "upload"], ["release", "edit"]):
    sys.exit(2)
'''


class ReleaseTests(unittest.TestCase):
    def run_release(self, release="absent", tag="absent", version="0.1.1"):
        with tempfile.TemporaryDirectory(prefix="jeehost-release-") as tmp:
            root = Path(tmp)
            (root / "VERSION").write_text(version + "\n")
            (root / "dist").mkdir()
            for arch in ("amd64", "arm64"):
                data = arch.encode()
                name = f"jeehost_linux_{arch}.tar.gz"
                (root / "dist" / name).write_bytes(data)
                (root / "dist" / f"SHA256SUMS-{arch}").write_text(
                    f"{hashlib.sha256(data).hexdigest()}  {name}\n"
                )
            (root / "gh").write_text(FAKE_GH)
            (root / "gh").chmod(0o755)
            call_log = root / "calls.jsonl"
            call_log.touch()
            env = {**os.environ, "PATH": f"{root}:{os.environ['PATH']}",
                   "GH_REPO": "jeedom/jeehost", "RELEASE_COMMIT": "a" * 40,
                   "TEST_RELEASE_STATE": release, "TEST_TAG_STATE": tag,
                   "GH_CALL_LOG": str(call_log)}
            result = subprocess.run(["bash", str(SCRIPT)], cwd=root, env=env,
                                    text=True, capture_output=True)
            calls = [json.loads(line) for line in call_log.read_text().splitlines()]
            writes = [a[:2] for a in calls if a[:2] in
                      (["release", "create"], ["release", "upload"], ["release", "edit"])]
            return result, writes

    def test_missing_tag_error_body_does_not_block_publication(self):
        result, writes = self.run_release(version="2026.12.2")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(writes, [["release", "create"], ["release", "upload"], ["release", "edit"]])

    def test_versions_incompatible_with_updater_block_publication(self):
        for version in ("2026.12.01", "2026.07.2", "2026.12.2-beta.01", "2026.12.2-beta..1"):
            with self.subTest(version=version):
                result, writes = self.run_release(version=version)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Version invalide", result.stderr)
                self.assertEqual(writes, [])

    def test_published_release_is_not_overwritten(self):
        result, writes = self.run_release(release="published")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(writes, [])

    def test_existing_draft_can_resume(self):
        result, writes = self.run_release(release="draft", tag="matching")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(writes, [["release", "upload"], ["release", "edit"]])

    def test_mismatched_tag_and_forbidden_lookup_block_writes(self):
        for tag in ("mismatched", "forbidden"):
            with self.subTest(tag=tag):
                result, writes = self.run_release(tag=tag)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(writes, [])


if __name__ == "__main__":
    unittest.main()
