"""Publish only the two matching builds from the current release workflow."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys


REPOSITORY = "dokix2/dk"
FILE_NAMES = (
    "dk-darwin-amd64", "dk-darwin-arm64", "dk-linux-amd64", "dk-linux-arm64",
    "install.sh", "LICENSE", "THIRD_PARTY_NOTICES",
)
VERSION = re.compile(r"v(?:0|[1-9][0-9]{0,4})(?:\.(?:0|[1-9][0-9]{0,4})){2}")


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def verified_assets(root):
    directory = root / "dk-Linux"
    files = FILE_NAMES + ("SHA256SUMS",)
    require({p.name for p in directory.iterdir()} == set(files), "unexpected build files")
    expected = {}
    for name in files:
        path = directory / name
        require(path.is_file() and not path.is_symlink() and path.stat().st_size > 0, "invalid " + name)
        digest = hashlib.sha256(path.read_bytes()).hexdigest()
        expected[name] = (path.stat().st_size, "sha256:" + digest)
    manifest = "".join(f"{expected[n][1][7:]}  {n}\n" for n in FILE_NAMES).encode()
    for platform in ("Linux", "macOS"):
        require((root / ("dk-" + platform) / "SHA256SUMS").read_bytes() == manifest,
                platform + " checksums differ from the release files")
    return expected


def gh(*args):
    return subprocess.check_output(["gh", *args], timeout=180)


def api(path, *args):
    return json.loads(gh("api", "repos/" + REPOSITORY + path, *args))


def check_refs(tag, commit):
    repo = api("")
    require(repo["full_name"] == REPOSITORY and repo["visibility"] == "public"
            and repo["default_branch"] == "main" and not repo["archived"], "unexpected repository")
    head = api("/git/ref/heads/main")["object"]
    ref = api("/git/ref/tags/" + tag)["object"]
    if ref["type"] == "tag":
        ref = api("/git/tags/" + ref["sha"])["object"]
    for obj in (head, ref):
        require(obj["type"] == "commit" and obj["sha"] == commit, "tag or main moved")


def find_release(tag):
    pages = api("/releases?per_page=100", "--paginate", "--slurp")
    matches = []
    for page in pages:
        for item in page:
            other = item["tag_name"]
            if other == tag:
                matches.append(item)
            elif not item["draft"] and not item["prerelease"] and VERSION.fullmatch(other):
                require(tuple(map(int, other[1:].split("."))) < tuple(map(int, tag[1:].split("."))),
                        "a newer stable version already exists")
    require(len(matches) <= 1, "ambiguous release")
    return matches[0] if matches else None


def missing_assets(release, tag, notes, expected):
    require(release["tag_name"] == tag and not release["prerelease"]
            and (release["body"] or "").replace("\r\n", "\n").rstrip("\n") == notes,
            "unrelated draft or release")
    missing = dict(expected)
    for item in release["assets"]:
        require(item["state"] == "uploaded" and
                missing.pop(item["name"], None) == (item["size"], item["digest"]),
                "unexpected, duplicate or mismatched release asset")
    return list(missing)


def publish(root, tag, commit):
    require(VERSION.fullmatch(tag) and re.fullmatch("[0-9a-f]{40}", commit), "invalid tag or commit")
    expected = verified_assets(root)
    check_refs(tag, commit)
    url = f"https://github.com/{REPOSITORY}/releases/download/{tag}/install.sh"
    notes = (f"Install dk {tag} on macOS or Linux\n\n"
             f"```sh\ncurl -qfsSL --proto '=https' {url} | sh\n```\n\n"
             f"[Installation options](https://github.com/{REPOSITORY}/blob/{tag}/docs/installation.md)"
             f" · [Update dk](https://github.com/{REPOSITORY}/blob/{tag}/docs/self-update.md)"
             f"\n\n<!-- dk {commit} {expected['SHA256SUMS'][1]} -->")
    release = find_release(tag)
    if release is None:
        gh("release", "create", tag, "--repo", REPOSITORY, "--draft", "--verify-tag",
           "--target", commit, "--title", "dk " + tag, "--notes", notes)
        release = find_release(tag)
        require(release is not None and release["draft"], "draft unavailable")
    path = "/releases/" + str(release["id"])
    missing = missing_assets(release, tag, notes, expected)
    if release["draft"]:
        if missing:
            paths = [str(root / "dk-Linux" / name) for name in missing]
            gh("release", "upload", tag, *paths, "--repo", REPOSITORY)
        # A failed attempt may leave a draft. Never replace or delete an upload.
        draft = find_release(tag)
        require(draft and draft["id"] == release["id"] and draft["draft"], "draft changed")
        require(not missing_assets(draft, tag, notes, expected), "incomplete upload")
        check_refs(tag, commit)
        api(path, "--method", "PATCH", "-F", "draft=false", "-f", "make_latest=true")
    published = api("/releases/tags/" + tag)
    require(published["id"] == release["id"] and not published["draft"]
            and not missing_assets(published, tag, notes, expected), "published release mismatch")
    check_refs(tag, commit)
    print(f"Verified dk {tag} and all {len(expected)} release assets.")


if __name__ == "__main__":
    require(os.environ.get("GITHUB_ACTIONS") == "true"
            and os.environ.get("GITHUB_REPOSITORY") == REPOSITORY
            and os.environ.get("GITHUB_EVENT_NAME") == "push"
            and os.environ.get("GITHUB_REF_TYPE") == "tag", "expected the release workflow")
    publish(Path(sys.argv[1]), os.environ["GITHUB_REF_NAME"], os.environ["GITHUB_SHA"])
