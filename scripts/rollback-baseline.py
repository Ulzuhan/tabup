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
    changed = changed_persistence(baseline_source)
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
