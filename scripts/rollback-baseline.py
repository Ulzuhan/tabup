#!/usr/bin/env python3
"""Rollback pair: the previous published release, verified against its exact successful signed run.

By default the previous release is resolved from GitHub: the highest `v0.x.y` tag not newer than
package.json that is not this commit and whose own publication run succeeded. That is the release
the KaiCorp CD host is running when it reaches this candidate, because it promotes releases one at
a time and in order, and only after verifying that run. A tag that never published (v0.7.8: tagged,
then held back by the Zod check in Next's runtime) cannot be running anywhere, so it is skipped. A
reviewed `release/rollback.json` still overrides the resolution when an exact pair must be pinned
by hand. Either way the run, ref, source and signed digest are verified before anything is built.

The pin may name a `main` build instead of a tag (`"ref": "refs/heads/main"`). 0.7.8 and 0.8.0 used
that to return to the signed `main` build `sha-29f7268`, the first arm64 image, which no earlier
release had. Nothing is pinned now; the mechanism stays for the next time a pair must be named.

`policy` decides the CD lane from `release/deploy.json`: any change under `internal/db/` since the
previous release (the schema and the migrations that run at boot, including DROP COLUMN and
one-off repairs) can never be automatic.
"""
import argparse
import json
from pathlib import Path
import re
import subprocess
import sys
from urllib.request import Request, urlopen

REPO = "Ulzuhan/tabup"
IMAGE = "ghcr.io/ulzuhan/tabup"
ROOT = Path(__file__).resolve().parents[1]
CONFIG = ROOT / "release/rollback.json"
POLICY = ROOT / "release/deploy.json"
MAJOR = "0"
WORKFLOW = ".github/workflows/docker.yml"
MAIN = "refs/heads/main"
# Everything that shapes the SQLite file: the schema and the migrations run at every boot, in the Go
# server since 0.8.0. The Node server's src/db/ is gone (0.8.1); every release it could be compared
# against is older than 0.8.0, which is never the previous release again.
PERSISTENCE = ("internal/db/",)


class Refused(RuntimeError):
    pass


def baseline(path=CONFIG):
    if path == CONFIG and not path.exists():
        return resolve()
    data = json.loads(path.read_text())
    required = {"version", "digest", "source", "run", "attempt"}
    if (not isinstance(data, dict) or not required <= set(data) or set(data) - required - {"ref"}
            or not re.fullmatch(MAJOR + r"\.\d+\.\d+", str(data.get("version", "")))
            or not re.fullmatch(r"sha256:[a-f0-9]{64}", str(data.get("digest", "")))
            or not re.fullmatch(r"[a-f0-9]{40}", str(data.get("source", "")))
            or type(data.get("run")) is not int or data["run"] < 1
            or type(data.get("attempt")) is not int or data["attempt"] < 1
            or data.get("ref", MAIN) != MAIN):
        raise Refused("exact reviewed " + MAJOR + ".x rollback release required")
    return data


def ref_of(data):
    """The git ref the previous image was published from: its tag, or main for a pinned main build."""
    return data.get("ref") or "refs/tags/v" + data["version"]


def version(text):
    match = re.fullmatch(r"v?(\d+)\.(\d+)\.(\d+)", text or "")
    if not match:
        raise Refused("not a release version: " + str(text))
    return tuple(int(part) for part in match.groups())


def current_version():
    value = json.loads((ROOT / "package.json").read_text()).get("version", "")
    if not re.fullmatch(MAJOR + r"\.\d+\.\d+", value):
        raise Refused("package.json must hold a " + MAJOR + ".x.y version")
    return value


def head():
    result = subprocess.run(["git", "-C", str(ROOT), "rev-parse", "HEAD"], capture_output=True, text=True, timeout=30)
    if result.returncode or not re.fullmatch(r"[a-f0-9]{40}", result.stdout.strip()):
        raise Refused("cannot read the commit under test")
    return result.stdout.strip()


def registry_digest(tag):
    """Index digest that GHCR serves for X.Y.Z. The signed-subject check in verify() re-proves it."""
    name = IMAGE.split("/", 1)[1]
    with urlopen(f"https://ghcr.io/token?service=ghcr.io&scope=repository:{name}:pull", timeout=30) as response:
        token = json.loads(response.read(65536))["token"]
    request = Request(f"https://ghcr.io/v2/{name}/manifests/{tag[1:]}", method="HEAD", headers={
        "Authorization": "Bearer " + token,
        "Accept": "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json"})
    with urlopen(request, timeout=30) as response:
        digest = response.headers.get("Docker-Content-Digest", "")
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", digest):
        raise Refused("registry did not return an index digest for " + tag)
    return digest


# The registry and build attestations retain the original source revisions.
# Pin both the current Git object and the original successful run. Only the
# Git comparison uses the new revision. Verification always uses the original.
_HISTORICAL = {
    ("v0.1.0", "95c85bfa68dc07d6a8c0c548ceaad7942c158600"): (
        33124780857, "350dd9281bd653927d277672a8a57516a0cc2bcf9a85f743ec04b7451b999e63",
    ),
    ("v0.1.1", "2be7cbeb8334e3663ca9435b2784b7e0be87c662"): (
        33125790446, "1d33f954405e11ef01cd3306230a7b86aaf60a81451199891c613ba5259fe424",
    ),
    ("v0.1.2", "56c880d08eb427d4f65c11e0f99adfa77dd98b0f"): (
        33129133656, "2f4754ca64a965ccaa7293713663834c622f2418b4e6c7e30bb379ef95b15528",
    ),
    ("v0.2.0", "0334e2ce07a3ef812c3057962ad74011f1d06401"): (
        33137730079, "c733f5e6d9da7daeda9cd0bbe3911e41ae70eda7a0f7bef2c82ad7708f4ea03b",
    ),
    ("v0.3.0", "65e0b2dd8034413f471d51fa969eb3bdeddd471b"): (
        33212158208, "bd4a55bbe4c49e71a29fe765d830e138a34c4075cc796157b032f0aa0cf5943f",
    ),
    ("v0.4.0", "8ca3f272f76b5585c6d98cef12c9d8b088926970"): (
        33216753293, "5bed2b07067e90da17d0b897e60698f5d29721f8fddf1680a3d20751f439abff",
    ),
    ("v0.5.0", "f75e8ae0783d90c9dc849043ddfe06eb584def59"): (
        33220251364, "af6395b9ae3297e7c4920b0533272638ee1aa46b44f7ae5b9e4431ad53f6f169",
    ),
    ("v0.6.0", "3f1fb0fc54369c32670121567012f9def9fa5606"): (
        33227761180, "3b2356c673620f884a93840b554dffe915d5a28eae6616ba0980b0b5df96b9d8",
    ),
    ("v0.7.0", "ec33d4ccf8e966aa1606447476f385bc81f54acf"): (
        33275843237, "077886d522f575d05cb95de07771ffbab680f6b0c4c7316a898aa636760cad0a",
    ),
    ("v0.7.1", "410187a1a3f69cb85be9b7d031e3071445495d81"): (
        33276359908, "bec3cb1e90a90d77cfae80359a77cb1b2b1b1781de330fd9ce28afe21feb8373",
    ),
    ("v0.7.2", "4f2ff69c1a697d3f52cea09c05553c36d6506928"): (
        33335784671, "d6700a31bddd5bf9796c95df11884d47fa4cb29b9ee8be6e533127b75155f3b6",
    ),
    ("v0.7.3", "5b12ff84d97ef288ab19100b817cd93e11e52987"): (
        33341786339, "ad04659e10a645037d8116be564a0a24d5e0f40fc005a908dbbe993f5e4468de",
    ),
    ("v0.7.4", "49e290184949f347d91ceea718146d871b17ad6c"): (
        33590040521, "577d03f0df7dad16b443590c535aed2ee24dfade928d68ef0249e2f5c4ef7ff7",
    ),
    ("v0.7.5", "e1225df28897788b9cfd7af0acc5ec1c64f09e1c"): (
        34635585107, "6d64f02047034f9eb5fccab49fa9d09f4bb22b2f937a474cb6e2142378c12725",
    ),
    ("v0.7.6", "713edf4e29d3493cdfc84e5aa948a61f7c59c614"): (
        34640257574, "3e9988d422b8b44a81fd187250d1b49d9dd774131fdd5d2487459231c4a14b86",
    ),
    ("v0.7.7", "12db99d8f9902c39e967a55e61bee6f1757a9d86"): (
        34873397728, "43f8d521df867b40168a626ac4d6068c3e090076829ee2d55f834bb4245e06a7",
    ),
    ("v0.8.0", "1746952c7b6373b18eb5a332b147f2aa0cbb13c8"): (
        46800145191, "34693f7447fdf684cb2487fae26e20fbb091db94ba5362f066976de09a208c7e",
    ),
    ("v0.8.1", "89b71b8f4266830c8737e5806a957295cb01d83a"): (
        46822367462, "06464a041a4ff32089982dfb5db27d1a3ac0a69286aef375aeae34118aa809a8",
    ),
    ("v0.8.2", "035eba730618e46a0ce0713ce7ceeeb84b7622b8"): (
        47285170291, "4c8cb666b1ee6691453a216cfebf4878314d6ad1189599910e2e5635cd8f8153",
    ),
    ("v0.8.3", "45053eb2e0318a59f1799b0b5f74031a8b926fb2"): (
        47292987853, "a61cec2a2b6cf05e0eb85c480f6f24d57e9d43a003713d2505ef57e08b4f491d",
    ),
    ("v0.8.4", "005974b19e3397b7518d4a078bcadb003e3f9d5b"): (
        47326893073, "cdfe013e6ff904663004f48a5bbe1facbdc968258afa38579bcaba638eec3cbb",
    ),
    ("v0.8.5", "44b67c4f45e5567f3c794bc798a1f86cf6734f7d"): (
        47582179415, "387044b8b171bbf43e6fb275c4a180365797dc1c1de723f258451f2fabd7a018",
    ),
    ("v0.8.6", "d7b75dc17fbe9b956482e9b8498ea6096ead398b"): (
        47980866779, "d37bfe1abdf881cab8126d113b504d317286eab9aba7795eca7cdb107aca7724",
    ),
}


def _published_source(tag, current, runs):
    import hashlib

    pinned = _HISTORICAL.get((tag, current))
    if pinned is None:
        return current
    run_id, expected = pinned
    for run in runs:
        original = run.get("head_sha", "")
        if (run.get("id") == run_id and run.get("path") == WORKFLOW
                and run.get("event") == "push" and run.get("head_branch") == tag
                and run.get("status") == "completed" and run.get("conclusion") == "success"
                and (run.get("head_repository") or {}).get("full_name") == REPO
                and isinstance(original, str) and re.fullmatch(r"[0-9a-f]{40}", original)
                and hashlib.sha256(original.encode()).hexdigest() == expected):
            return original
    raise Refused("the original release record does not match the pinned source for " + tag)


def _comparison_commit(source):
    import hashlib

    fingerprint = hashlib.sha256(source.encode()).hexdigest()
    for (_, current), (_, expected) in _HISTORICAL.items():
        if fingerprint == expected:
            return current
    return source


def resolve():
    """Highest v0.x.y tag <= package.json that is not this commit and has a successful publication run.

    Tags are tried from the highest down. One without a successful docker.yml run for its exact
    commit published nothing, so the CD never ran it: it is skipped, never trusted. If none
    published, nothing is built. A release still publishing is skipped too; the CD then sees a
    rollback label different from what it runs and leaves the cut manual, which fails safe."""
    wanted, here = version(current_version()), head()
    tags = command("gh", "api", f"repos/{REPO}/tags?per_page=100")
    if not isinstance(tags, list) or len(tags) >= 100:
        raise Refused("unexpected tag listing")
    eligible = [(version(t["name"]), t["name"], t["commit"]["sha"]) for t in tags
                if re.fullmatch(r"v" + MAJOR + r"\.\d+\.\d+", t.get("name", ""))
                and version(t["name"]) <= wanted and t.get("commit", {}).get("sha") != here]
    if not eligible:
        raise Refused("no previous " + MAJOR + ".x release to return to")
    for _, tag, source in sorted(eligible, reverse=True):
        runs = command("gh", "api", f"repos/{REPO}/actions/workflows/docker.yml/runs"
                       f"?event=push&branch={tag}&status=success&per_page=20").get("workflow_runs", [])
        source = _published_source(tag, source, runs)
        runs = [r for r in runs if r.get("head_sha") == source and r.get("path") == WORKFLOW]
        if runs:
            run = max(runs, key=lambda r: r["id"])
            return {"version": tag[1:], "digest": registry_digest(tag), "source": source, "run": run["id"],
                    "attempt": run["run_attempt"]}
    raise Refused("no previous " + MAJOR + ".x release was published")


def changed_persistence(source):
    """Persistence files that differ between the previous release and the commit under test."""
    if not re.fullmatch(r"[a-f0-9]{40}", source or ""):
        raise Refused("exact previous release source required")
    git = ["git", "-C", str(ROOT)]
    if subprocess.run(git + ["cat-file", "-e", source + "^{commit}"], capture_output=True, timeout=30).returncode:
        if subprocess.run(git + ["fetch", "--quiet", "--no-tags", "--depth=1", "origin", source],
                          capture_output=True, timeout=180).returncode:
            raise Refused("cannot fetch the previous release source")
    result = subprocess.run(git + ["diff", "--name-only", source, "HEAD", "--", *PERSISTENCE],
                            capture_output=True, text=True, timeout=60)
    if result.returncode:
        raise Refused("cannot compare persistence files with the previous release")
    return [line for line in result.stdout.splitlines() if line]


def policy(baseline_source, path=POLICY):
    """release/deploy.json decides the CD lane; a changed schema or migration can never be automatic."""
    data = json.loads(path.read_text())
    if not isinstance(data, dict) or data.get("deploy") not in ("auto", "manual") or set(data) - {"deploy", "reason"}:
        raise Refused("release/deploy.json must be {\"deploy\": \"auto\"} or manual with a reason")
    if data["deploy"] == "manual" and not (isinstance(data.get("reason"), str) and 0 < len(data["reason"]) <= 300):
        raise Refused("a manual release must explain why in release/deploy.json")
    changed = changed_persistence(_comparison_commit(baseline_source))
    if changed and data["deploy"] != "manual":
        raise Refused("the schema or its migrations changed since the previous release (" + ", ".join(changed)
                      + "): review the return and set deploy: manual")
    return data["deploy"]


def command(*args):
    result = subprocess.run(args, capture_output=True, text=True, timeout=180)
    if result.returncode:
        raise Refused(f"{args[0]} {args[1]} failed")
    return json.loads(result.stdout)


def verify(data):
    ref = ref_of(data)
    branch = ref.removeprefix("refs/heads/").removeprefix("refs/tags/")
    record = command("gh", "api", f"repos/{REPO}/actions/runs/{data['run']}")
    if (record.get("id") != data["run"] or record.get("run_attempt") != data["attempt"]
            or record.get("status") != "completed" or record.get("conclusion") != "success"
            or record.get("event") != "push" or record.get("path") != WORKFLOW
            or record.get("head_branch") != branch or record.get("head_sha") != data["source"]
            or record.get("repository", {}).get("full_name") != REPO
            or record.get("head_repository", {}).get("full_name") != REPO):
        raise Refused("rollback run/source/ref/attempt is not the reviewed successful publication")
    verified = command("gh", "attestation", "verify", "oci://" + IMAGE + "@" + data["digest"],
                       "--repo", REPO, "--signer-workflow", REPO + "/" + WORKFLOW,
                       "--source-digest", data["source"], "--source-ref", ref,
                       "--deny-self-hosted-runners", "--format", "json")
    uri = f"https://github.com/{REPO}/actions/runs/{data['run']}/attempts/{data['attempt']}"
    for entry in verified:
        result = entry.get("verificationResult", {})
        certificate = result.get("signature", {}).get("certificate", {})
        if certificate.get("runInvocationURI") == uri and certificate.get("sourceRepositoryDigest") == data["source"] and any(
                s.get("name") == IMAGE and s.get("digest", {}).get("sha256") == data["digest"].split(":")[1]
                for s in result.get("statement", {}).get("subject", [])):
            return
    raise Refused("rollback signed by another run/attempt")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("image", "verify", "policy"))
    parser.add_argument("--baseline-source")
    parser.add_argument("--json", action="store_true", help="print image, version and source of the same resolution")
    args = parser.parse_args()
    if args.action == "policy":
        print(policy(args.baseline_source))
        return
    data = baseline()
    if args.action == "verify":
        verify(data)
    ref = IMAGE + "@" + data["digest"]
    print(json.dumps({"image": ref, "version": data["version"], "source": data["source"]}) if args.json else ref)


if __name__ == "__main__":
    try:
        main()
    except (Refused, OSError, ValueError, TypeError, KeyError, subprocess.TimeoutExpired) as error:
        print(str(error) if isinstance(error, Refused) else type(error).__name__, file=sys.stderr)
        sys.exit(1)
