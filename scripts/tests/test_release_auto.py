"""Synthetic history and GitHub answers for the weekly automatic release; no credentials or network."""
import fnmatch
import importlib.util
import json
from pathlib import Path
import shutil
import tempfile
import unittest

ROOT = Path(__file__).parents[2]
SPEC = importlib.util.spec_from_file_location("release_auto", ROOT / "scripts/release-auto.py")
release = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(release)
REPO = release.REPO


def sha(n):
    return f"{n:040x}"


class FakeGit:
    """A linear main: commit i has files[i] changed and package.json/deploy.json as given."""

    def __init__(self):
        self.history, self.files, self.subjects, self.contents = [], {}, {}, {}
        self.tag_map = {}

    def commit(self, files, subject="cambio", **contents):
        commit = sha(len(self.history) + 1)
        self.history.append(commit)
        self.files[commit] = files
        self.subjects[commit] = subject
        for path, text in contents.items():
            self.contents[(commit, path.replace("__", "/").replace("_json", ".json"))] = text
        return commit

    def tag(self, name, commit):
        self.tag_map[name] = commit

    def head(self):
        return self.history[-1]

    def tags(self):
        return dict(self.tag_map)

    def is_ancestor(self, ancestor, commit):
        return self.history.index(ancestor) <= self.history.index(commit)

    def commits(self, base, head):
        if head.endswith("^"):
            head = self.history[self.history.index(head[:-1]) - 1]
        return self.history[self.history.index(base) + 1:self.history.index(head) + 1]

    def changed(self, base, head):
        if base.endswith("^"):
            return list(self.files[head])
        seen = []
        for commit in self.commits(base, head):
            seen += [f for f in self.files[commit] if f not in seen]
        return seen

    def show(self, commit, path):
        for c in reversed(self.history[:self.history.index(commit) + 1]):
            if (c, path) in self.contents:
                return self.contents[(c, path)]
        raise release.Refused("missing " + path)

    def subject(self, commit):
        return self.subjects[commit]


class FakeAPI:
    def __init__(self):
        self.pulls = {}          # commit -> pull request (full, with merged_by)
        self.open = []
        self.ci = {}             # commit -> list of states returned one per call
        self.calls = []

    def merged(self, commit, number, author, merger, title="Update dependency x to v1.2.3", labels=()):
        self.pulls[commit] = {"number": number, "title": title, "user": {"login": author},
                              "merged_by": {"login": merger}, "merge_commit_sha": commit,
                              "merged_at": "2026-12-07T05:00:00Z", "base": {"ref": "main"},
                              "labels": [{"name": n} for n in labels]}

    def __call__(self, path, method="GET", body=None):
        self.calls.append((method, path))
        if path.startswith(f"repos/{REPO}/commits/"):
            commit = path.split("/")[4]
            pull = self.pulls.get(commit)
            return [] if pull is None else [{k: v for k, v in pull.items() if k != "merged_by"}]
        if path.startswith(f"repos/{REPO}/pulls/"):
            number = int(path.rsplit("/", 1)[1])
            return next(p for p in self.pulls.values() if p["number"] == number)
        if path.startswith(f"repos/{REPO}/pulls?state=open"):
            return self.open
        if "/actions/workflows/ci.yml/runs" in path:
            commit = path.split("head_sha=")[1].split("&")[0]
            states = self.ci.get(commit, [])
            state = states.pop(0) if len(states) > 1 else (states[0] if states else None)
            if state is None:
                return {"workflow_runs": []}
            status, conclusion = ("in_progress", None) if state == "pending" else ("completed", state)
            return {"workflow_runs": [{"id": 1, "head_sha": commit, "path": ".github/workflows/ci.yml",
                                       "status": status, "conclusion": conclusion}]}
        raise AssertionError("unexpected call " + path)


PKG = '{\n  "name": "tabup",\n  "version": "%s"\n}\n'
AUTO = '{"deploy": "auto"}'


def version_file(version):
    """The version file of this repo at a commit, as FakeGit.commit keywords."""
    if release.VERSION_FILE == "VERSION":
        return {"VERSION": version + "\n"}
    return {"package_json": PKG % version}


def inside(path):
    """A file that a PERSISTENCE entry covers (an entry ending in / is a directory)."""
    return path + "store.go" if path.endswith("/") else path


class Scenario(unittest.TestCase):
    def setUp(self):
        self.git, self.api = FakeGit(), FakeAPI()
        self.tagged = self.git.commit(["package.json", "CHANGELOG.md"], "0.9.1: algo",
                                      **version_file("0.9.1"), release__deploy_json=AUTO)
        self.git.tag("v0.9.0", sha(1))
        self.git.tag("v0.9.1", self.tagged)

    def renovate(self, number, files=("package.json", "package-lock.json")):
        commit = self.git.commit(list(files))
        self.api.merged(commit, number, "renovate[bot]", "renovate[bot]", f"Update dependency x{number} to v1.0.{number}")
        return commit

    def human(self, number, files, author="Ulzuhan", title="Ajuste a mano"):
        commit = self.git.commit(list(files))
        self.api.merged(commit, number, author, "Ulzuhan", title)
        return commit

    def decide(self, **kwargs):
        self.api.ci.setdefault(self.git.head(), ["success"])
        return release.decide(self.git, self.api, sleep=lambda s: None, **kwargs)


class DecideTests(Scenario):
    def test_renovate_automerges_since_the_tag_make_a_patch_release(self):
        self.renovate(28)
        self.renovate(29, [".github/workflows/ci.yml"])
        decision = self.decide()
        self.assertEqual(decision["result"], "release")
        self.assertEqual(decision["version"], "0.9.2")
        self.assertEqual([p["number"] for p in decision["pulls"]], [28, 29])
        self.assertEqual(decision["last_tag"], "v0.9.1")

    def test_a_renovate_pull_request_merged_by_hand_counts_as_human(self):
        self.renovate(28)
        commit = self.git.commit(["package.json"])
        self.api.merged(commit, 29, "renovate[bot]", "Ulzuhan")
        decision = self.decide()
        self.assertEqual(decision["result"], "skip")
        self.assertIn("#29 (de renovate[bot], mergeado por Ulzuhan)", decision["skip"][0])
        self.assertNotIn("version", decision)

    def test_human_commits_and_commits_without_pull_request_block_the_release(self):
        commit = self.git.commit(["src/app.tsx"])
        self.api.merged(commit, 30, "Ulzuhan", "Ulzuhan")
        loose = self.git.commit(["README.md"])
        decision = self.decide()
        self.assertEqual(decision["result"], "skip")
        self.assertIn("#30 (de Ulzuhan, mergeado por Ulzuhan)", decision["skip"][0])
        self.assertIn(loose[:7] + " (sin PR)", decision["skip"][0])

    def test_human_pull_requests_that_only_touch_files_outside_the_image_do_not_block(self):
        self.human(29, ["renovate.json"], title="Renovate: mantenimiento semanal del lockfile de npm")
        self.renovate(30)
        self.human(31, ["scripts/release-auto.py", "scripts/tests/test_release_auto.py", "DEPLOYMENT.md",
                        ".github/workflows/release-auto.yml"])
        self.human(32, ["renovate.json"], author="renovate[bot]", title="Migrate config renovate.json")
        decision = self.decide()
        self.assertEqual((decision["result"], decision["skip"], decision["red"]), ("release", [], []))
        self.assertEqual(decision["version"], "0.9.2")
        self.assertEqual([p["number"] for p in decision["pulls"]], [30])
        self.assertEqual(decision["outside"], [
            "#29 Renovate: mantenimiento semanal del lockfile de npm (de Ulzuhan, mergeado por Ulzuhan)",
            "#31 Ajuste a mano (de Ulzuhan, mergeado por Ulzuhan)",
            "#32 Migrate config renovate.json (de renovate[bot], mergeado por Ulzuhan)"])
        text = release.summary(decision, dry_run=True)
        self.assertIn("no frenan la release", text)
        self.assertIn("- #29 Renovate: mantenimiento semanal", text)

    def test_a_human_change_beyond_those_files_still_blocks(self):
        cases = {
            "image too": ["renovate.json", "src/app.tsx"],
            "another workflow": [".github/workflows/ci.yml"],
            "another script": ["scripts/release-auto.py", "scripts/rollback-baseline.py"],
            "other docs": ["README.md"],
            "empty": [],
        }
        for name, files in cases.items():
            with self.subTest(name):
                self.setUp()
                self.renovate(28)
                self.human(29, files)
                decision = self.decide()
                self.assertEqual(decision["result"], "skip")
                self.assertEqual(decision["outside"], [])
                self.assertIn("#29 (de Ulzuhan, mergeado por Ulzuhan)", decision["skip"][0])

    def test_a_commit_without_pull_request_blocks_even_outside_the_image(self):
        self.renovate(28)
        loose = self.git.commit(["renovate.json"])
        decision = self.decide()
        self.assertEqual(decision["result"], "skip")
        self.assertIn(loose[:7] + " (sin PR)", decision["skip"][0])

    def test_nothing_new_is_a_quiet_skip(self):
        decision = self.decide()
        self.assertEqual((decision["result"], decision["skip"]), ("skip", ["no ha entrado nada desde v0.9.1"]))

    def test_only_workflows_renovate_settings_and_the_release_itself_do_not_release(self):
        self.renovate(28, [".github/workflows/docker.yml"])
        self.renovate(29, ["renovate.json"])
        self.human(30, ["scripts/release-auto.py", "DEPLOYMENT.md"])
        decision = self.decide()
        self.assertEqual(decision["result"], "skip")
        self.assertEqual(decision["skip"],
                         ["solo cambian .github/, renovate.json o la release automática: la imagen sería la misma"])

    def test_a_prepared_version_without_its_tag_is_red_and_still_lists_human_commits(self):
        commit = self.git.commit([release.VERSION_FILE, "CHANGELOG.md"], **version_file("0.9.2"))
        self.api.merged(commit, 28, "Ulzuhan", "Ulzuhan")
        decision = self.decide()
        self.assertEqual(decision["result"], "red")
        self.assertIn(release.VERSION_FILE + " dice 0.9.2 y el último tag es v0.9.1", decision["red"][0])
        self.assertIn("#28", decision["skip"][0])

    def test_persistence_and_release_policy_changes_are_red(self):
        for files in ([inside(p)] for p in release.PERSISTENCE + ("release/deploy.json",)):
            with self.subTest(files=files):
                self.setUp()
                self.renovate(28, files)
                decision = self.decide()
                self.assertEqual(decision["result"], "red")
                self.assertIn(files[0], decision["red"][0])

    def test_a_manual_deploy_policy_is_red(self):
        self.git.contents[(self.tagged, "release/deploy.json")] = '{"deploy": "manual", "reason": "x"}'
        self.renovate(28)
        self.assertIn("release/deploy.json no dice auto", self.decide()["red"])

    def test_an_open_release_pull_request_is_red(self):
        self.renovate(28)
        self.api.open = [{"number": 27, "labels": [{"name": "dependencias"}]},
                         {"number": 31, "labels": [{"name": "release-automatica"}]}]
        decision = self.decide()
        self.assertEqual(decision["red"], ["sigue abierto el PR de release #31"])

    def test_red_ci_on_main_is_red(self):
        self.renovate(28)
        self.api.ci[self.git.head()] = ["failure"]
        decision = self.decide()
        self.assertEqual(decision["result"], "red")
        self.assertIn("el CI de main está en rojo", decision["red"][0])

    def test_running_ci_is_awaited_then_released(self):
        self.renovate(28)
        self.api.ci[self.git.head()] = ["pending", "pending", "success"]
        self.assertEqual(self.decide()["result"], "release")

    def test_ci_that_never_finishes_is_red(self):
        self.renovate(28)
        self.api.ci[self.git.head()] = ["pending"]
        now = [0]

        def clock():
            now[0] += 600
            return now[0]
        decision = self.decide(clock=clock)
        self.assertEqual(decision["result"], "red")
        self.assertIn("no terminó en 30 minutos", decision["red"][0])

    def test_running_ci_is_not_awaited_when_there_is_no_release_anyway(self):
        commit = self.git.commit(["src/app.tsx"])
        self.api.merged(commit, 30, "Ulzuhan", "Ulzuhan")
        self.api.ci[commit] = ["pending"]

        def clock():
            raise AssertionError("waited for CI")
        decision = self.decide(clock=clock)
        self.assertEqual((decision["result"], decision["ci"]), ("skip", "pending"))

    def test_only_the_patch_moves(self):
        self.assertEqual(release.next_patch("v0.9.9"), "0.9.10")
        self.assertEqual(release.next_patch("v3.1.4"), "3.1.5")
        with self.assertRaises(release.Refused):
            release.next_patch("v1.0")


class CheckTagTests(Scenario):
    def release_commit(self, *, author="kaicorp-release[bot]", merger="kaicorp-release[bot]",
                       labels=("release-automatica",), version="0.9.2", files=release.RELEASE_FILES):
        commit = self.git.commit(list(files), f"Preparar v{version} (#32)", **version_file(version))
        self.api.merged(commit, 32, author, merger, f"Preparar v{version}", labels)
        return commit

    def test_the_merged_release_pull_request_is_tagged(self):
        self.renovate(28)
        commit = self.release_commit()
        self.git.commit(["package.json"])            # main moved on: still fine
        self.assertEqual(release.check_tag(self.git, self.api, commit), "0.9.2")

    def test_refusals(self):
        cases = {
            "author": dict(author="Ulzuhan"),
            "merger": dict(merger="Ulzuhan"),
            "label": dict(labels=()),
            "version": dict(version="0.9.3"),
            "files": dict(files=("package.json", "src/app.tsx")),
        }
        for name, kwargs in cases.items():
            with self.subTest(name), self.assertRaises(release.Refused):
                self.setUp()
                self.renovate(28)
                release.check_tag(self.git, self.api, self.release_commit(**kwargs))

    def test_a_human_pull_request_outside_the_image_does_not_stop_the_tag(self):
        self.human(30, ["renovate.json"])
        self.renovate(28)
        self.assertEqual(release.check_tag(self.git, self.api, self.release_commit()), "0.9.2")

    def test_a_human_commit_that_slipped_in_before_the_merge_stops_the_tag(self):
        commit = self.git.commit(["src/app.tsx"])
        self.api.merged(commit, 30, "Ulzuhan", "Ulzuhan")
        with self.assertRaisesRegex(release.Refused, "#30"):
            release.check_tag(self.git, self.api, self.release_commit())

    def test_an_existing_tag_and_a_non_release_commit_are_refused(self):
        commit = self.release_commit()
        self.git.tag("v0.9.2", commit)
        with self.assertRaisesRegex(release.Refused, "already exists"):
            release.check_tag(self.git, self.api, commit)
        with self.assertRaisesRegex(release.Refused, "not a release commit"):
            release.check_tag(self.git, self.api, self.renovate(33))
        with self.assertRaisesRegex(release.Refused, "exact commit"):
            release.check_tag(self.git, self.api, "main")


class FilesTests(unittest.TestCase):
    def test_prepare_touches_only_the_version_of_the_real_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for name in release.RELEASE_FILES:
                shutil.copy(ROOT / name, root / name)
            log_before = (root / "CHANGELOG.md").read_text()
            newest = next(line for line in log_before.splitlines()
                          if line.startswith("## ") and line != "## [Unreleased]")
            wanted = "9.9.9"
            if release.VERSION_FILE == "VERSION":
                current = (root / "VERSION").read_text().strip()
                before = {}
            else:
                current = json.loads((root / "package.json").read_text())["version"]
                before = {n: (root / n).read_text().splitlines() for n in ("package.json", "package-lock.json")}
            release.prepare(root, {"result": "release", "version": wanted,
                                   "pulls": [{"number": 28, "title": "Update dependency x to v1.2.3"}]}, "2026-12-07")
            if release.VERSION_FILE == "VERSION":
                self.assertEqual((root / "VERSION").read_text(), wanted + "\n")
            for name, old in before.items():
                new = (root / name).read_text().splitlines()
                self.assertEqual(len(old), len(new))
                changed = [(a, b) for a, b in zip(old, new) if a != b]
                self.assertEqual(len(changed), 1 if name == "package.json" else 2, name)
                for a, b in changed:
                    self.assertEqual(a.replace(current, wanted), b)
                    self.assertIn('"version"', a)
            log = (root / "CHANGELOG.md").read_text()
            heading = release.HEADING.format(version=wanted, day="2026-12-07")
            self.assertIn(heading + "\n\nDependency updates that Renovate merged", log)
            self.assertIn("- Update dependency x to v1.2.3 (#28)\n\n" + newest, log)
            self.assertTrue(log.startswith("# Changelog\n"))
            if "## [Unreleased]" in log_before:
                self.assertLess(log.index("## [Unreleased]"), log.index(heading))
            self.assertEqual(log.count("Dependency updates that Renovate merged after CI"),
                             log_before.count("Dependency updates that Renovate merged after CI") + 1)

    def test_a_file_json_would_not_write_back_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "package.json"
            path.write_text('{"name": "x", "version": "1.0.0"}\n')
            with self.assertRaises(release.Refused):
                release.bump_json(path, [("version",)], "1.0.1")
            self.assertEqual(path.read_text(), '{"name": "x", "version": "1.0.0"}\n')

    def test_prepare_needs_a_release_decision(self):
        with self.assertRaises(release.Refused):
            release.prepare(ROOT, {"result": "skip"}, "2026-12-07")


class OpenPullRequestTests(unittest.TestCase):
    def test_branch_commit_pull_request_label_and_auto_merge_in_that_order(self):
        calls = []

        def api(path, method="GET", body=None):
            calls.append((method, path, body))
            if path == "graphql" and "createCommitOnBranch" in body["query"]:
                return {"data": {"createCommitOnBranch": {"commit": {"oid": "c" * 40}}}}
            if path.endswith("/pulls"):
                return {"number": 32, "node_id": "PR_x", "html_url": "https://github.com/x/pull/32"}
            return {"data": {}}
        decision = {"version": "0.9.2", "head": "a" * 40, "last_tag": "v0.9.1",
                    "pulls": [{"number": 28, "title": "Update dependency x to v1.2.3"}]}
        number, _ = release.open_pr(ROOT, decision, api)
        self.assertEqual(number, 32)
        self.assertEqual([c[1] for c in calls], [f"repos/{REPO}/git/refs", "graphql", f"repos/{REPO}/pulls",
                                                 f"repos/{REPO}/issues/32/labels", "graphql"])
        self.assertEqual(calls[0][2], {"ref": "refs/heads/release/v0.9.2", "sha": "a" * 40})
        commit = calls[1][2]["variables"]["input"]
        self.assertEqual(commit["expectedHeadOid"], "a" * 40)
        self.assertEqual(commit["message"]["headline"], "Preparar v0.9.2")
        self.assertEqual([f["path"] for f in commit["fileChanges"]["additions"]], list(release.RELEASE_FILES))
        self.assertEqual(calls[3][2], {"labels": ["release-automatica"]})
        merge = calls[4][2]["variables"]["input"]
        self.assertEqual((merge["mergeMethod"], merge["expectedHeadOid"], merge["commitHeadline"]),
                         ("SQUASH", "c" * 40, "Preparar v0.9.2 (#32)"))
        self.assertIn("#28 Update dependency x to v1.2.3", calls[2][2]["body"])
        self.assertNotIn("no llegan a la imagen (`renovate.json`", calls[2][2]["body"])

    def test_the_body_lists_pull_requests_outside_the_image(self):
        decision = {"version": "0.9.3", "head": "a" * 40, "last_tag": "v0.9.2",
                    "pulls": [{"number": 30, "title": "Update dependency x to v1.2.3"}],
                    "outside": ["#29 Renovate: mantenimiento semanal (de Ulzuhan, mergeado por Ulzuhan)"]}
        body = release.pr_body(decision)
        self.assertIn("- #30 Update dependency x to v1.2.3\n\nTambién han entrado PRs", body)
        self.assertIn("así que no cambian lo que se despliega:\n\n- #29 Renovate: mantenimiento semanal", body)
        self.assertIn("(de Ulzuhan, mergeado por Ulzuhan)\n\nComprobado al abrirlo", body)


class OutsideImageTests(unittest.TestCase):
    """OUTSIDE_IMAGE only holds while none of those files can reach the final image."""

    @staticmethod
    def stages():
        """[(name, workdir, [(from_stage or None, sources)])] for each FROM of the Dockerfile."""
        stages = []
        for line in (ROOT / "Dockerfile").read_text().splitlines():
            words = line.split()
            if words[:1] == ["FROM"]:
                named = len(words) > 3 and words[-2].upper() == "AS"
                stages.append([words[-1].lower() if named else str(len(stages)), "", []])
            elif words[:1] == ["WORKDIR"] and stages:
                stages[-1][1] = words[1].rstrip("/")
            elif words[:1] in (["COPY"], ["ADD"]) and stages:
                origin = next((w.split("=", 1)[1].lower() for w in words if w.startswith("--from=")), None)
                stages[-1][2].append((origin, [w for w in words[1:-1] if not w.startswith("--")]))
        return stages

    def test_none_of_them_reaches_the_final_image(self):
        stages = self.stages()
        self.assertTrue(stages)
        final = stages[-1][0]
        workdirs = {name: workdir for name, workdir, _ in stages}
        # Stages that take the whole build context (COPY . .): the final stage never is one...
        whole = {name for name, _, copies in stages
                 for origin, sources in copies if origin is None and any(s.rstrip("/") in (".", "") for s in sources)}
        self.assertNotIn(final, whole)
        for name, _, copies in stages:
            for origin, sources in copies:
                for source in sources:
                    if origin is None and source.rstrip("/") in (".", ""):
                        continue
                    if origin is None:
                        candidate = source
                    elif name == final and origin in whole:
                        # ...and from one of those it only takes named build outputs, never the tree.
                        self.assertNotIn(source.rstrip("/"), ("", ".", "/", workdirs.get(origin, "")), source)
                        candidate = source.rsplit("/", 1)[-1]
                    else:
                        continue
                    directory = candidate.rstrip("/")
                    for path in release.OUTSIDE_IMAGE:
                        with self.subTest(stage=name, source=source, path=path):
                            self.assertFalse(fnmatch.fnmatch(path, candidate) or fnmatch.fnmatch(path, directory + "/*")
                                             or path.rsplit("/", 1)[-1] == directory)

    def test_dockerignore_drops_github(self):
        lines = [line.strip().rstrip("/") for line in (ROOT / ".dockerignore").read_text().splitlines()]
        if ".github" not in lines:
            self.skipTest(".dockerignore keeps .github: the guarantee is test_none_of_them_reaches_the_final_image")


if __name__ == "__main__":
    unittest.main()
