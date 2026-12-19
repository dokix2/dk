"""Offline release workflow tests. Every GitHub call goes to a local fixture."""

import hashlib
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import publish


TAG = "v1.2.3"
COMMIT = "a" * 40


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.files = self.root / "dk-Linux"
        self.files.mkdir()
        sums = b""
        for name in publish.FILE_NAMES:
            data = name.encode()
            (self.files / name).write_bytes(data)
            sums += f"{hashlib.sha256(data).hexdigest()}  {name}\n".encode()
        (self.files / "SHA256SUMS").write_bytes(sums)
        (self.root / "dk-macOS").mkdir()
        (self.root / "dk-macOS" / "SHA256SUMS").write_bytes(sums)
        self.head = COMMIT
        self.tag = COMMIT
        self.release = None
        self.visibility = "public"
        self.annotated = False
        self.writes = []
        self.interrupt = False
        self.alter = None
        stub = patch.object(publish, "gh", self.github)
        stub.start()
        self.addCleanup(stub.stop)

    def github(self, *args):
        if args[0] == "api":
            return json.dumps(self.api(*args[1:])).encode()
        self.assertEqual(args[2], TAG)
        self.assertEqual(args[args.index("--repo") + 1], publish.REPOSITORY)
        self.assertNotIn("--clobber", args)
        self.writes.append(args[1])
        if args[:2] == ("release", "create"):
            self.assertIsNone(self.release)
            self.assertIn("--draft", args)
            self.assertIn("--verify-tag", args)
            self.assertIn("/releases/download/" + TAG + "/install.sh", args[args.index("--notes") + 1])
            self.assertEqual(args[args.index("--target") + 1], COMMIT)
            self.release = dict(id=42, tag_name=TAG, prerelease=False, draft=True,
                                body=args[args.index("--notes") + 1], assets=[])
        elif args[:2] == ("release", "upload"):
            self.assertTrue(self.release["draft"])
            for arg in args[3:args.index("--repo")]:
                path = Path(arg)
                self.release["assets"].append(dict(
                    name=path.name, size=path.stat().st_size, state="uploaded",
                    digest="sha256:" + hashlib.sha256(path.read_bytes()).hexdigest()))
                if self.interrupt:
                    raise TimeoutError()
            if self.alter:
                self.alter()
        else:
            self.fail(args)

    def api(self, path, *args):
        path = path.removeprefix("repos/" + publish.REPOSITORY)
        if path == "":
            return dict(full_name=publish.REPOSITORY, visibility=self.visibility,
                        default_branch="main", archived=False)
        if path == "/git/ref/heads/main":
            return dict(object=dict(type="commit", sha=self.head))
        if path == "/git/ref/tags/" + TAG:
            if self.annotated:
                return dict(object=dict(type="tag", sha="b" * 40))
            return dict(object=dict(type="commit", sha=self.tag))
        if path == "/git/tags/" + "b" * 40:
            return dict(object=dict(type="commit", sha=self.tag))
        if path.startswith("/releases?"):
            self.assertEqual(args, ("--paginate", "--slurp"))
            return [[], [self.release] if self.release else []]
        if path == "/releases/42":
            self.assertEqual(args, ("--method", "PATCH", "-F", "draft=false", "-f", "make_latest=true"))
            self.assertTrue(self.release["draft"])
            self.writes.append("publish")
            self.release["draft"] = False
            return self.release
        if path == "/releases/tags/" + TAG:
            return self.release
        self.fail(path)

    def run_release(self):
        publish.publish(self.root, TAG, COMMIT)

    def test_publish_and_repeat(self):
        self.annotated = True
        self.run_release()
        self.run_release()
        self.assertEqual(self.writes, ["create", "upload", "publish"])
        self.assertEqual(len(self.release["assets"]), 8)

    def test_resume_missing_only(self):
        self.interrupt = True
        with self.assertRaises(TimeoutError):
            self.run_release()
        self.interrupt = False
        self.run_release()
        self.assertEqual(self.writes, ["create", "upload", "upload", "publish"])
        self.assertEqual(len(self.release["assets"]), 8)

    def test_bad_inputs_before_draft(self):
        for invalid in ("1.2.3", "v1.2.3-rc", "v01.2.3", "v1.2.3/extra", "v1.2.345678"):
            with self.assertRaises(ValueError):
                publish.publish(self.root, invalid, COMMIT)
        for key, value in (("head", "b" * 40), ("tag", "c" * 40), ("visibility", "private")):
            with patch.object(self, key, value), self.assertRaises(ValueError):
                self.run_release()
        self.release = dict(tag_name="v1.10.0", draft=False, prerelease=False)
        with self.assertRaises(ValueError):
            self.run_release()
        self.release = None
        for path in (self.files / "install.sh", self.root / "dk-macOS" / "SHA256SUMS"):
            data = path.read_bytes()
            path.write_bytes(data + b"modified")
            with self.assertRaises(ValueError):
                self.run_release()
            path.write_bytes(data)
        self.assertEqual(self.writes, [])

    def test_draft_stays_private_on_change(self):
        self.alter = lambda: self.release["assets"][0].update(digest="wrong")
        with self.assertRaises(ValueError):
            self.run_release()
        with self.assertRaises(ValueError):
            self.run_release()
        self.assertEqual(self.writes, ["create", "upload"])
        self.assertTrue(self.release["draft"])

    def test_unrelated_draft_is_preserved(self):
        self.release = dict(id=21, draft=True, prerelease=False, tag_name=TAG,
                            body="Prepared separately", assets=[])
        with self.assertRaises(ValueError):
            self.run_release()
        self.assertEqual(self.writes, [])

    def test_moved_tag_before_publication(self):
        self.alter = lambda: setattr(self, "tag", "b" * 40)
        with self.assertRaises(ValueError):
            self.run_release()
        self.assertEqual(self.writes, ["create", "upload"])
        self.assertTrue(self.release["draft"])


if __name__ == "__main__":
    unittest.main()
