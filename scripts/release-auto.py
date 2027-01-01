#!/usr/bin/env python3
"""Weekly automatic patch release of what Renovate merged by itself.

`decide` says whether there is a release. Only if every commit since the last tag comes from a
pull request that renovate[bot] opened and merged itself (auto-merge after the required CI) or
from a pull request that only touches OUTSIDE_IMAGE (files that cannot change the image: tests,
docs, the automatic release itself), one of them touches something besides .github/ and
OUTSIDE_IMAGE (otherwise the image would be the same), none touches release/ or the persistence
files (PERSISTENCE), release/deploy.json says auto, CI is green on the head of main, and no other
release pull request is open. Any other pull request, also a Renovate one merged by hand, counts
as human: whoever merged it decides the release. The version is always the next patch.

A normal run prepares a release, skips unchanged images, or reports a planned manual release.
A red result still fails the job and triggers GitHub notifications.

`prepare` bumps the version (VERSION_FILE, and package-lock.json beside package.json) and adds the
CHANGELOG entry in the work tree.
`open-pr` uses the kaicorp-release App token: branch release/vX.Y.Z from the decided head, one
commit through createCommitOnBranch (GitHub signs it and attributes it to the App), the pull
request with the release-automatica label, and auto-merge. `check-tag` runs when CI on main has
passed on a commit; it allows the tag only for that merged release pull request, with the same
rules over the whole range since the last tag.
"""
import argparse
import base64
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[1]
_SPEC = importlib.util.spec_from_file_location("rollback_baseline", ROOT / "scripts/rollback-baseline.py")
_BASELINE = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(_BASELINE)
REPO = _BASELINE.REPO
PERSISTENCE = _BASELINE.PERSISTENCE  # an entry ending in / is a whole directory

RENOVATE = "renovate[bot]"
APP = "kaicorp-release[bot]"
LABEL = "release-automatica"
CI_WORKFLOW = ".github/workflows/ci.yml"
BRANCH = "main"
NAME = "TabUp"
VERSION_FILE = "package.json"
RELEASE_FILES = ("package.json", "package-lock.json", "CHANGELOG.md")
PUBLISHER = "docker.yml"
HEADING = '## {day} — {version}: dependency updates from Renovate'
# Files that cannot change the bytes or the labels of the published image. A human pull request
# that only touches these does not stop the automatic release, because it does not change what
# is deployed. Tests may decide WHETHER a release is published (CI on main must be green anyway),
# never what it contains. Two tests hold this: none of the files reaches the final stage of the
# Dockerfile, and nothing on the build path (the publisher, what it calls, the scripts they run)
# matches. Patterns: `*` stays within one directory, `**/` is any number of them.
OUTSIDE_IMAGE = (
    # Renovate's settings and the automatic release itself (DEPLOYMENT.md describes it).
    "renovate.json", "DEPLOYMENT.md", ".github/workflows/release-auto.yml",
    "scripts/release-auto.py", "scripts/tests/test_release_auto.py",
    # Tests and what only they run (go build skips _test.go files and testdata/ directories, but
    # internal/db/testdata/ stays out: rollback-baseline.py watches all of internal/db/).
    # ci.yml builds nothing here: docker.yml publishes on its own.
    "**/*_test.go", "internal/balances/testdata/**", "internal/receipts/testdata/**",
    "internal/recurring/testdata/**", "scripts/tests/**", "scripts/test-*", "scripts/run-suites.sh",
    "scripts/fake-frankfurter.mjs", ".github/workflows/ci.yml",
    # Documentation.
    "README.md", "docs/**",
)
TAG = re.compile(r"v(\d+)\.(\d+)\.(\d+)")
HEADLINE = re.compile(r"Preparar v(\d+\.\d+\.\d+)(?: \(#\d+\))?")
SHA = re.compile(r"[0-9a-f]{40}")
CI_WAIT_S = 30 * 60
CI_POLL_S = 30


class Refused(RuntimeError):
    pass


# ------------------------------------------------------------------ git and GitHub

class Git:
    def __init__(self, root=ROOT):
        self.root = root

    def run(self, *args):
        result = subprocess.run(["git", "-C", str(self.root), *args], capture_output=True, text=True, timeout=120)
        if result.returncode:
            raise Refused("git " + args[0] + " failed")
        return result.stdout

    def head(self):
        return self.run("rev-parse", "HEAD").strip()

    def tags(self):
        """{tag: commit} for vX.Y.Z tags, annotated ones peeled to their commit."""
        out = self.run("for-each-ref", "refs/tags/v*", "--format=%(refname:short) %(objectname) %(*objectname)")
        tags = {}
        for line in out.splitlines():
            name, obj, peeled = (line.split(" ") + [""])[:3]
            if TAG.fullmatch(name):
                tags[name] = peeled or obj
        return tags

    def is_ancestor(self, ancestor, commit):
        result = subprocess.run(["git", "-C", str(self.root), "merge-base", "--is-ancestor", ancestor, commit],
                                capture_output=True, timeout=60)
        if result.returncode not in (0, 1):
            raise Refused("git merge-base failed")
        return result.returncode == 0

    def commits(self, base, head):
        return self.run("rev-list", "--reverse", f"{base}..{head}").split()

    def changed(self, base, head):
        return self.run("diff", "--name-only", base, head).splitlines()

    def show(self, commit, path):
        return self.run("show", f"{commit}:{path}")

    def subject(self, commit):
        return self.run("log", "-1", "--format=%s", commit).strip()


def gh_api(path, method="GET", body=None):
    """GitHub API through gh, with the token in GH_TOKEN. Bodies go on stdin, never on the command line."""
    args = ["gh", "api", "-X", method, path]
    if body is not None:
        args += ["--input", "-"]
    result = subprocess.run(args, input=None if body is None else json.dumps(body), capture_output=True,
                            text=True, timeout=120)
    if result.returncode:
        raise Refused(f"gh api {method} {path.split('?')[0]} failed: {result.stderr.strip()[:300]}")
    return json.loads(result.stdout) if result.stdout.strip() else None


# ------------------------------------------------------------------ rules

def version(tag):
    match = TAG.fullmatch(tag)
    if not match:
        raise Refused("not a release tag: " + tag)
    return tuple(int(part) for part in match.groups())


def next_patch(tag):
    major, minor, patch = version(tag)
    return f"{major}.{minor}.{patch + 1}"


def last_tag(git, head):
    """Highest vX.Y.Z tag that is an ancestor of head, and its commit."""
    for name, commit in sorted(git.tags().items(), key=lambda item: version(item[0]), reverse=True):
        if git.is_ancestor(commit, head):
            return name, commit
    return None, None


def merged_pull(api, commit):
    """The pull request whose squash merge produced this commit on main, with merged_by, or None."""
    pulls = [p for p in api(f"repos/{REPO}/commits/{commit}/pulls") or []
             if p.get("merge_commit_sha") == commit and p.get("merged_at") and p.get("base", {}).get("ref") == BRANCH]
    if len(pulls) != 1:
        return None
    return api(f"repos/{REPO}/pulls/{pulls[0]['number']}")


def login(user):
    return (user or {}).get("login")


def title(pull):
    return " ".join(str(pull.get("title", "")).split())[:200]


def _pattern(glob):
    """A glob as an anchored regex: `**/` is zero or more directories, `**` anything, `*` anything
    but `/`, `?` one character but `/`. Unlike fnmatch, `*` never crosses a directory."""
    out, i = [], 0
    while i < len(glob):
        if glob.startswith("**/", i):
            out.append("(?:.*/)?")
            i += 3
        elif glob.startswith("**", i):
            out.append(".*")
            i += 2
        elif glob[i] == "*":
            out.append("[^/]*")
            i += 1
        elif glob[i] == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(glob[i]))
            i += 1
    return re.compile("".join(out) + r"\Z")


_OUTSIDE = tuple(_pattern(g) for g in OUTSIDE_IMAGE)


def outside_image(path):
    """Whether this path matches OUTSIDE_IMAGE."""
    return any(r.match(path) for r in _OUTSIDE)


def classify(git, api, commits):
    """Split commits into Renovate automerges (their pull requests), other pull requests that only
    touch OUTSIDE_IMAGE, and everything else (both described). A commit without a pull request
    always falls in the last group, whatever it touches."""
    renovate, outside, others = [], [], []
    for commit in commits:
        pull = merged_pull(api, commit)
        if pull is None:
            others.append(commit[:7] + " (sin PR)")
            continue
        if login(pull.get("user")) == RENOVATE and login(pull.get("merged_by")) == RENOVATE:
            renovate.append({"number": pull["number"], "title": title(pull)})
            continue
        who = f"(de {login(pull.get('user'))}, mergeado por {login(pull.get('merged_by'))})"
        files = git.changed(commit + "^", commit)
        if files and all(outside_image(f) for f in files):
            outside.append(f"#{pull['number']} {title(pull)} {who}")
        else:
            others.append(f"#{pull['number']} {who}")
    return renovate, outside, others


def guarded(files):
    def persistent(path):
        return any(path == p or (p.endswith("/") and path.startswith(p)) for p in PERSISTENCE)
    return [f for f in files if persistent(f) or f.startswith("release/")]


def read_version(git, commit):
    text = git.show(commit, VERSION_FILE)
    return text.strip() if VERSION_FILE == "VERSION" else json.loads(text).get("version")


def same_image(path):
    return path.startswith(".github/") or outside_image(path)


def ci_state(api, commit):
    """success, failure or pending for the push run of ci.yml on this commit (the latest attempt)."""
    data = api(f"repos/{REPO}/actions/workflows/{CI_WORKFLOW.rsplit('/', 1)[1]}/runs"
               f"?head_sha={commit}&event=push&per_page=20") or {}
    runs = [r for r in data.get("workflow_runs", []) if r.get("head_sha") == commit and r.get("path") == CI_WORKFLOW]
    if not runs:
        return "pending"
    run = max(runs, key=lambda r: r.get("id", 0))
    if run.get("status") != "completed":
        return "pending"
    return "success" if run.get("conclusion") == "success" else "failure"


def manual_reason(text):
    """An empty reason means automatic. Invalid or ambiguous policies must never publish."""
    def unique(pairs):
        if len(dict(pairs)) != len(pairs):
            raise Refused("duplicate key in release/deploy.json")
        return dict(pairs)

    try:
        data = json.loads(text, object_pairs_hook=unique)
    except ValueError as error:
        raise Refused("invalid release/deploy.json") from error
    if data == {"deploy": "auto"}:
        return ""
    if isinstance(data, dict) and set(data) == {"deploy", "reason"} and data["deploy"] == "manual":
        reason = data["reason"]
        if isinstance(reason, str) and reason.strip() and len(reason) <= 300:
            return " ".join(reason.split())
    raise Refused("release/deploy.json must specify auto or manual with a reason")


def require_automatic(root, decision):
    if (decision.get("result") != "release" or decision.get("manual")
            or decision.get("red") or decision.get("skip")):
        raise Refused("the decision is not a release")
    try:
        policy = (root / "release/deploy.json").read_text(encoding="utf-8")
    except (OSError, UnicodeError) as error:
        raise Refused("cannot read release/deploy.json") from error
    if manual_reason(policy):
        raise Refused("manual release required")


def decide(git, api, *, wait_s=CI_WAIT_S, poll_s=CI_POLL_S, sleep=time.sleep, clock=time.monotonic):
    head = git.head()
    red, skip = [], []
    decision = {"head": head, "red": red, "skip": skip, "pulls": [], "outside": []}

    tag, tag_commit = last_tag(git, head)
    if tag is None:
        red.append("no hay ningún tag vX.Y.Z en main")
        return finish(decision)
    decision.update(last_tag=tag, last_commit=tag_commit)

    try:
        reason = manual_reason(git.show(head, "release/deploy.json"))
    except Refused as error:
        red.append(str(error))
        return finish(decision)

    prepared = read_version(git, head)
    if prepared != tag[1:]:
        red.append(f"{VERSION_FILE} dice {prepared} y el último tag es {tag}: hay una versión preparada sin tag")

    commits = git.commits(tag_commit, head)
    if not commits:
        skip.append(f"no ha entrado nada desde {tag}")
        return finish(decision)
    renovate, outside, others = classify(git, api, commits)
    decision["pulls"], decision["outside"] = renovate, outside
    if others:
        skip.append(f"desde {tag} hay commits que no son automerges de Renovate: " + ", ".join(others))

    files = git.changed(tag_commit, head)
    unchanged = all(same_image(f) for f in files)
    if unchanged:
        skip.append("solo cambian .github/ o ficheros que no llegan a la imagen (pruebas, documentación,"
                    " renovate.json, la release automática): la imagen sería la misma")
    touched = guarded(files)
    if touched:
        red.append("cambian ficheros que exigen una release a mano: " + ", ".join(touched))
    if reason and not unchanged:
        decision["manual"] = reason

    stuck = [p for p in api(f"repos/{REPO}/pulls?state=open&base={BRANCH}&per_page=100") or []
             if LABEL in [label.get("name") for label in p.get("labels", [])]]
    if stuck:
        red.append("sigue abierto el PR de release " + ", ".join(f"#{p['number']}" for p in stuck))

    state = ci_state(api, head)
    if state == "pending" and not red and not skip:
        deadline = clock() + wait_s
        while state == "pending" and clock() < deadline:
            sleep(poll_s)
            state = ci_state(api, head)
        if state == "pending":
            red.append(f"el CI de main no terminó en {wait_s // 60} minutos en {head[:7]}")
    if state == "failure":
        red.append(f"el CI de main está en rojo en {head[:7]}")
    decision["ci"] = state

    if not red and not skip and not reason:
        decision["version"] = next_patch(tag)
    return finish(decision)


def finish(decision):
    if decision["red"]:
        decision["result"] = "red"
    elif decision.get("manual"):
        decision["result"] = "manual"
    else:
        decision["result"] = "skip" if decision["skip"] else "release"
    return decision


def check_tag(git, api, commit):
    """What must hold before the App tags a commit. Returns the version to tag."""
    if not SHA.fullmatch(commit or ""):
        raise Refused("exact commit required")
    match = HEADLINE.fullmatch(git.subject(commit))
    if not match:
        raise Refused("not a release commit")
    wanted = match.group(1)
    if not git.is_ancestor(commit, git.head()):
        raise Refused("the release commit is not on main")
    for revision in dict.fromkeys((commit, git.head())):
        if manual_reason(git.show(revision, "release/deploy.json")):
            raise Refused("manual release required")
    pull = merged_pull(api, commit)
    if (pull is None or login(pull.get("user")) != APP or login(pull.get("merged_by")) != APP
            or LABEL not in [label.get("name") for label in pull.get("labels", [])]
            or title(pull) != "Preparar v" + wanted):
        raise Refused("the commit does not come from a release pull request that the App opened and merged")
    if read_version(git, commit) != wanted:
        raise Refused(VERSION_FILE + " does not hold " + wanted)
    tags = git.tags()
    if "v" + wanted in tags:
        raise Refused(f"v{wanted} already exists")
    tag, tag_commit = last_tag(git, commit)
    if tag is None or next_patch(tag) != wanted:
        raise Refused(f"v{wanted} is not the patch after the last tag ({tag})")
    if [f for f in git.changed(commit + "^", commit) if f not in RELEASE_FILES]:
        raise Refused("the release commit changes more than the version and the CHANGELOG")
    _, _, others = classify(git, api, git.commits(tag_commit, commit + "^"))
    if others:
        raise Refused(f"since {tag} there are commits that are not Renovate automerges: " + ", ".join(others))
    touched = guarded(git.changed(tag_commit, commit))
    if touched:
        raise Refused("files that need a manual release changed: " + ", ".join(touched))
    return wanted


# ------------------------------------------------------------------ files of the release

def bump_json(path, version_paths, wanted):
    """Set the version keys and nothing else: refuse a file that json would not write back byte for byte.
    A file that keeps non-ASCII characters escaped (ASCII only) is written back the same way."""
    text = path.read_text(encoding="utf-8")
    data = json.loads(text)
    ascii_only = dump(data) != text
    if ascii_only and dump(data, ascii_only=True) != text:
        raise Refused(f"{path.name} is not in npm's format; refusing to rewrite it")
    for keys in version_paths:
        node = data
        for key in keys[:-1]:
            node = node[key]
        node[keys[-1]] = wanted
    path.write_text(dump(data, ascii_only=ascii_only), encoding="utf-8")


def dump(data, ascii_only=False):
    return json.dumps(data, indent=2, ensure_ascii=ascii_only) + "\n"


def changelog_entry(wanted, day, pulls):
    lines = [HEADING.format(version=wanted, day=day), "",
             "Dependency updates that Renovate merged after CI passed. No change to",
             "TabUp's own code, database schema, API, sessions or runtime",
             "configuration. `release/deploy.json` is `auto`.", ""]
    lines += [f"- {p['title']} (#{p['number']})" for p in pulls]
    return "\n".join(lines) + "\n\n"


def add_changelog(path, entry):
    """The entry goes above the newest release, below an `## [Unreleased]` heading if there is one."""
    text = path.read_text(encoding="utf-8")
    at = text.find("\n## ")
    if at >= 0 and text.startswith("\n## [Unreleased]", at):
        at = text.find("\n## ", at + 1)
    text = text.rstrip("\n") + "\n\n" + entry if at < 0 else text[:at + 1] + entry + text[at + 1:]
    path.write_text(text.rstrip("\n") + "\n", encoding="utf-8")


def prepare(root, decision, day):
    require_automatic(root, decision)
    wanted = decision["version"]
    if VERSION_FILE == "VERSION":
        path = root / "VERSION"
        if not re.fullmatch(r"\d+\.\d+\.\d+\n", path.read_text(encoding="utf-8")):
            raise Refused("VERSION is not a single X.Y.Z line; refusing to rewrite it")
        path.write_text(wanted + "\n", encoding="utf-8")
    else:
        bump_json(root / "package.json", [("version",)], wanted)
        bump_json(root / "package-lock.json", [("version",), ("packages", "", "version")], wanted)
    add_changelog(root / "CHANGELOG.md", changelog_entry(wanted, day, decision["pulls"]))


def pull_list(decision):
    return "\n".join(f"- #{p['number']} {p['title']}" for p in decision["pulls"])


def outside_note(decision):
    outside = decision.get("outside") or []
    if not outside:
        return ""
    return ("\nTambién han entrado PRs que solo tocan ficheros que no llegan a la imagen (pruebas,"
            " documentación, `renovate.json` o la propia release automática), así que no cambian lo"
            " que se despliega:\n\n"
            + "\n".join("- " + d for d in outside) + "\n")


def commit_body(decision):
    return f"Actualizaciones que Renovate mergeó solo desde {decision['last_tag']}:\n\n" + pull_list(decision)


def pr_body(decision):
    wanted, tag = decision["version"], decision["last_tag"]
    return f"""Release automática semanal.

Desde {tag} han entrado estas actualizaciones que Renovate mergeó solo, tras el CI obligatorio:

{pull_list(decision)}
{outside_note(decision)}
Comprobado al abrirlo, sobre `{decision['head'][:7]}`:

- cada commit desde {tag} viene de un PR de `renovate[bot]` mergeado por `renovate[bot]`, o de
  un PR que solo toca `renovate.json` o la propia release automática;
- ninguno toca `release/` ni los ficheros de persistencia;
- `release/deploy.json` dice `auto`;
- el CI de `main` está en verde.

Este PR solo cambia la versión (`package.json` y `package-lock.json`) y el `CHANGELOG.md`.
Se mergea solo cuando pasa el CI obligatorio. Cuando el CI de `main` termine en verde sobre
ese commit, la App crea el tag v{wanted} y `{PUBLISHER}` lo publica como cualquier release. El
CD lo despliega solo, porque es un parche.

Para parar esta release, cierra el PR.
"""


def open_pr(root, decision, api=gh_api):
    require_automatic(root, decision)
    wanted, head = decision["version"], decision["head"]
    branch = f"release/v{wanted}"
    api(f"repos/{REPO}/git/refs", "POST", {"ref": "refs/heads/" + branch, "sha": head})
    additions = [{"path": name, "contents": base64.b64encode((root / name).read_bytes()).decode()}
                 for name in RELEASE_FILES]
    created = api("graphql", "POST", {
        "query": "mutation($input: CreateCommitOnBranchInput!) {"
                 " createCommitOnBranch(input: $input) { commit { oid } } }",
        "variables": {"input": {
            "branch": {"repositoryNameWithOwner": REPO, "branchName": branch},
            "message": {"headline": f"Preparar v{wanted}", "body": commit_body(decision)},
            "expectedHeadOid": head,
            "fileChanges": {"additions": additions}}}})
    errors = created.get("errors")
    if errors:
        raise Refused("createCommitOnBranch: " + "; ".join(e.get("message", "?") for e in errors)[:300])
    oid = created["data"]["createCommitOnBranch"]["commit"]["oid"]
    pull = api(f"repos/{REPO}/pulls", "POST", {"title": f"Preparar v{wanted}", "head": branch, "base": BRANCH,
                                               "body": pr_body(decision)})
    api(f"repos/{REPO}/issues/{pull['number']}/labels", "POST", {"labels": [LABEL]})
    enabled = api("graphql", "POST", {
        "query": "mutation($input: EnablePullRequestAutoMergeInput!) {"
                 " enablePullRequestAutoMerge(input: $input) { clientMutationId } }",
        "variables": {"input": {"pullRequestId": pull["node_id"], "mergeMethod": "SQUASH", "expectedHeadOid": oid,
                                "commitHeadline": f"Preparar v{wanted} (#{pull['number']})",
                                "commitBody": commit_body(decision)}}})
    errors = enabled.get("errors")
    if errors:
        raise Refused("enablePullRequestAutoMerge: " + "; ".join(e.get("message", "?") for e in errors)[:300])
    return pull["number"], pull["html_url"]


# ------------------------------------------------------------------ reporting

def summary(decision, dry_run):
    names = {"release": "release", "skip": "sin release", "manual": "publicación manual pendiente",
             "red": "rojo: hay que mirarlo"}
    lines = ["## Release automática" + (" (ensayo)" if dry_run else ""), "",
             f"**Resultado:** {names[decision['result']]}", ""]
    if decision.get("last_tag"):
        lines.append(f"- Último tag: {decision['last_tag']} (`{decision['last_commit'][:7]}`)")
    lines.append(f"- Cabeza de main: `{decision['head'][:7]}`, CI: {decision.get('ci', 'sin mirar')}")
    if decision.get("version"):
        lines.append(f"- Versión siguiente: {decision['version']}")
    if decision.get("manual"):
        lines.append("- Revisión requerida por `release/deploy.json`. Se omiten la PR y la etiqueta automáticas.")
        lines.append("- " + decision["manual"])
    for reason in decision["red"]:
        lines.append("- Rojo: " + reason)
    for reason in decision["skip"]:
        lines.append("- Sin release: " + reason)
    if decision["pulls"]:
        lines += ["", "Automerges de Renovate desde el último tag:", "", pull_list(decision)]
    if decision.get("outside"):
        lines += ["", "PRs que solo tocan ficheros que no llegan a la imagen (no frenan la release):", "",
                  "\n".join("- " + d for d in decision["outside"])]
    return "\n".join(lines) + "\n"


def output(**values):
    path = os.environ.get("GITHUB_OUTPUT")
    if path:
        with open(path, "a", encoding="utf-8") as handle:
            for key, value in values.items():
                handle.write(f"{key}={value}\n")


def step_summary(text):
    path = os.environ.get("GITHUB_STEP_SUMMARY")
    if path:
        with open(path, "a", encoding="utf-8") as handle:
            handle.write(text)


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    sub = parser.add_subparsers(dest="action", required=True)
    p = sub.add_parser("decide")
    p.add_argument("--out", type=Path)
    p.add_argument("--dry-run", action="store_true", help="report only: a red outcome does not fail")
    p = sub.add_parser("prepare")
    p.add_argument("--decision", type=Path, required=True)
    p = sub.add_parser("open-pr")
    p.add_argument("--decision", type=Path, required=True)
    p = sub.add_parser("check-tag")
    p.add_argument("commit")
    args = parser.parse_args()
    try:
        if args.action == "decide":
            decision = decide(Git(), gh_api)
            text = summary(decision, args.dry_run)
            print(text)
            step_summary(text)
            if args.out:
                args.out.write_text(json.dumps(decision, ensure_ascii=False, indent=2) + "\n")
            output(result=decision["result"], version=decision.get("version", ""))
            if decision["result"] == "red" and not args.dry_run:
                sys.exit(1)
        elif args.action == "prepare":
            prepare(ROOT, json.loads(args.decision.read_text()), time.strftime("%Y-%m-%d", time.gmtime()))
        elif args.action == "open-pr":
            number, url = open_pr(ROOT, json.loads(args.decision.read_text()))
            step_summary(f"\nPR de release abierto: #{number} {url}\n")
            print(url)
        else:
            wanted = check_tag(Git(), gh_api, args.commit)
            output(version=wanted)
            print(wanted)
    except Refused as error:
        print("release-auto: " + str(error), file=sys.stderr)
        step_summary("\n**Parado:** " + str(error) + "\n")
        sys.exit(1)


if __name__ == "__main__":
    main()
