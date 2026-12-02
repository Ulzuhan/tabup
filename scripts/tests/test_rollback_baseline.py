"""Synthetic baselines and attestation output; no credentials, network or Docker."""
import copy
import importlib.util
import json
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("baseline", Path(__file__).parents[1] / "rollback-baseline.py")
baseline = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(baseline)


class BaselineTests(unittest.TestCase):
    def setUp(self):
        self.data = {"version": "0.7.8", "digest": "sha256:" + "33" * 32, "source": "1" * 40,
                     "run": 45540000000, "attempt": 1}
        d = self.data
        self.record = {"id": d["run"], "run_attempt": d["attempt"], "status": "completed", "conclusion": "success",
                       "event": "push", "path": ".github/workflows/docker.yml", "head_branch": "v" + d["version"],
                       "head_sha": d["source"], "repository": {"full_name": baseline.REPO},
                       "head_repository": {"full_name": baseline.REPO}}
        self.verified = [{"verificationResult": {"signature": {"certificate": {"runInvocationURI":
                         f"https://github.com/{baseline.REPO}/actions/runs/{d['run']}/attempts/{d['attempt']}", "sourceRepositoryDigest":d['source']}},
                         "statement": {"subject": [{"name": baseline.IMAGE, "digest": {"sha256": d['digest'].split(':')[1]}}]}}}]

    def test_reviewed_record_requires_exact_version_digest_source_run_attempt_contract(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "rollback.json"
            for key, value in (("version", "latest"), ("version", "1.0.0"), ("version", "0.8"), ("digest", "sha256:bad"),
                               ("source", "main"), ("run", True), ("attempt", 0), ("extra", 1)):
                path.write_text(json.dumps(dict(self.data, **{key: value})))
                with self.subTest(key=key), self.assertRaises(baseline.Refused):
                    baseline.baseline(path)

    def test_exact_run_is_bound_to_the_verified_certificate_and_subject(self):
        with patch.object(baseline, "command", side_effect=[self.record, self.verified]) as command:
            baseline.verify(self.data)
        for flag in ("--source-digest", "--source-ref", "--deny-self-hosted-runners", "--signer-workflow"):
            self.assertIn(flag, command.call_args.args)

    def test_red_fork_wrong_tag_source_or_attempt_cannot_become_baseline(self):
        for field, value in (("status", "in_progress"), ("conclusion", "failure"), ("event", "pull_request"),
                             ("head_branch", "main"), ("head_sha", "a" * 40), ("run_attempt", 2),
                             ("head_repository", {"full_name": "fork/tabup"})):
            with self.subTest(field=field), patch.object(baseline, "command", return_value=dict(self.record, **{field: value})):
                with self.assertRaises(baseline.Refused):
                    baseline.verify(self.data)

    def test_free_predicate_cannot_replace_the_exact_certificate_invocation(self):
        bad = copy.deepcopy(self.verified)
        result = bad[0]["verificationResult"]
        result["statement"]["predicate"] = {"invocationId": result["signature"]["certificate"]["runInvocationURI"]}
        result["signature"]["certificate"]["runInvocationURI"] += "0"
        with patch.object(baseline, "command", side_effect=[self.record, bad]), self.assertRaises(baseline.Refused):
            baseline.verify(self.data)

    def test_another_signed_digest_cannot_pass(self):
        bad = copy.deepcopy(self.verified)
        bad[0]["verificationResult"]["statement"]["subject"][0]["digest"]["sha256"] = "a" * 64
        with patch.object(baseline, "command", side_effect=[self.record, bad]), self.assertRaises(baseline.Refused):
            baseline.verify(self.data)

    def test_certificate_source_must_match_even_with_correct_invocation(self):
        bad=copy.deepcopy(self.verified);bad[0]['verificationResult']['signature']['certificate']['sourceRepositoryDigest']='a'*40
        with patch.object(baseline,'command',side_effect=[self.record,bad]),self.assertRaises(baseline.Refused):baseline.verify(self.data)


class ResolveTests(unittest.TestCase):
    """The previous release comes from GitHub, never from latest or a mutable tag."""

    def tags(self, *pairs):
        return [{"name": name, "commit": {"sha": sha}} for name, sha in pairs]

    def resolve_with(self, version, head, tags, runs):
        def github(*args):
            # Like the API: the tag listing, or the successful runs of one tag (`branch=`).
            url = args[-1]
            if "/tags?" in url:
                return tags
            branch = re.search(r"[?&]branch=([^&]+)", url)[1]
            return {"workflow_runs": [r for r in runs if r["head_branch"] == branch]}
        with patch.object(baseline, "current_version", return_value=version), \
                patch.object(baseline, "head", return_value=head), \
                patch.object(baseline, "registry_digest", return_value="sha256:" + "d" * 64), \
                patch.object(baseline, "command", side_effect=github) as command:
            return baseline.resolve(), command

    def queried(self, command):
        return [re.search(r"[?&]branch=([^&]+)", c.args[-1])[1] for c in command.call_args_list if "branch=" in c.args[-1]]

    def published(self, tag, sha, run_id=7, attempt=1):
        return {"id": run_id, "run_attempt": attempt, "head_sha": sha, "path": ".github/workflows/docker.yml",
                "head_branch": tag}

    def test_tag_build_returns_to_the_tag_just_below(self):
        tags = self.tags(("v0.7.4", "e" * 40), ("v0.7.3", "c" * 40), ("v0.7.2", "b" * 40), ("v0.7.1", "a" * 40))
        data, command = self.resolve_with("0.7.4", "e" * 40, tags, [self.published("v0.7.3", "c" * 40)])
        self.assertEqual((data["version"], data["source"], data["run"]), ("0.7.3", "c" * 40, 7))
        self.assertIn("branch=v0.7.3", command.call_args.args[-1])
        self.assertIn("workflows/docker.yml", command.call_args.args[-1])

    def test_unbumped_branch_returns_to_the_latest_release(self):
        tags = self.tags(("v0.7.3", "c" * 40), ("v0.7.2", "b" * 40))
        data, _ = self.resolve_with("0.7.3", "f" * 40, tags, [self.published("v0.7.3", "c" * 40)])
        self.assertEqual(data["version"], "0.7.3")

    def test_a_minor_bump_returns_to_the_last_release_of_the_previous_minor(self):
        tags = self.tags(("v0.7.3", "c" * 40), ("v0.7.2", "b" * 40))
        data, _ = self.resolve_with("0.8.0", "f" * 40, tags, [self.published("v0.7.3", "c" * 40)])
        self.assertEqual(data["version"], "0.7.3")

    def test_newer_tags_other_majors_and_noise_are_ignored(self):
        tags = self.tags(("v0.8.0", "e" * 40), ("v1.0.0", "9" * 40), ("latest", "8" * 40),
                         ("v0.7.3-rc1", "7" * 40), ("v0.7.2", "b" * 40))
        data, _ = self.resolve_with("0.7.3", "f" * 40, tags, [self.published("v0.7.2", "b" * 40)])
        self.assertEqual(data["version"], "0.7.2")

    def test_latest_successful_run_of_that_exact_commit(self):
        runs = [self.published("v0.7.3", "c" * 40, 5), self.published("v0.7.3", "c" * 40, 9, 2),
                self.published("v0.7.3", "0" * 40, 12)]
        data, _ = self.resolve_with("0.7.4", "e" * 40, self.tags(("v0.7.3", "c" * 40)), runs)
        self.assertEqual((data["run"], data["attempt"]), (9, 2))

    def test_without_a_previous_release_or_its_publication_nothing_is_built(self):
        with self.assertRaises(baseline.Refused):
            self.resolve_with("0.7.3", "c" * 40, self.tags(("v0.7.3", "c" * 40)), [])
        with self.assertRaises(baseline.Refused):
            self.resolve_with("0.7.4", "e" * 40, self.tags(("v0.7.3", "c" * 40)), [self.published("v0.7.3", "0" * 40)])

    def test_a_tag_that_never_published_is_skipped(self):
        # v0.7.8: tagged, but the Zod check refused the build, so the host went from 0.7.7 to 0.8.0.
        tags = self.tags(("v0.8.0", "c" * 40), ("v0.7.8", "b" * 40), ("v0.7.7", "a" * 40))
        runs = [self.published("v0.8.0", "c" * 40, 8), self.published("v0.7.7", "a" * 40, 4)]
        data, command = self.resolve_with("0.8.1", "f" * 40, tags, runs)
        self.assertEqual((data["version"], data["source"], data["run"]), ("0.8.0", "c" * 40, 8))
        self.assertEqual(self.queried(command), ["v0.8.0"])
        # Rebuilding 0.8.0 itself (its own commit) walks past the dead tag to 0.7.7.
        data, command = self.resolve_with("0.8.0", "c" * 40, tags, runs)
        self.assertEqual((data["version"], data["source"], data["run"]), ("0.7.7", "a" * 40, 4))
        self.assertEqual(self.queried(command), ["v0.7.8", "v0.7.7"])
        self.assertTrue(all("status=success" in c.args[-1] for c in command.call_args_list if "branch=" in c.args[-1]))

    def test_a_run_of_another_commit_does_not_publish_the_tag(self):
        tags = self.tags(("v0.8.0", "c" * 40), ("v0.7.8", "b" * 40))
        runs = [self.published("v0.8.0", "0" * 40, 8), self.published("v0.7.8", "b" * 40, 4)]
        data, _ = self.resolve_with("0.8.1", "f" * 40, tags, runs)
        self.assertEqual(data["version"], "0.7.8")

    def test_without_any_published_release_nothing_is_built(self):
        tags = self.tags(("v0.8.0", "c" * 40), ("v0.7.8", "b" * 40))
        with self.assertRaises(baseline.Refused) as refused:
            self.resolve_with("0.8.1", "f" * 40, tags, [])
        self.assertIn("published", str(refused.exception))

    def test_reviewed_pin_overrides_the_resolution(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "rollback.json"
            pinned = {"version": "0.7.0", "digest": "sha256:" + "b" * 64, "source": "3" * 40, "run": 1,
                      "attempt": 1}
            path.write_text(json.dumps(pinned))
            with patch.object(baseline, "resolve") as resolve:
                self.assertEqual(baseline.baseline(path), pinned)
            resolve.assert_not_called()


class PolicyTests(unittest.TestCase):
    SOURCE = "c" * 40

    def policy(self, text, changed=()):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "deploy.json"
            path.write_text(text)
            with patch.object(baseline, "changed_persistence", return_value=list(changed)) as diff:
                result = baseline.policy(self.SOURCE, path)
            diff.assert_called_once_with(self.SOURCE)
            return result

    def test_auto_and_manual_with_reason(self):
        self.assertEqual(self.policy('{"deploy": "auto"}'), "auto")
        self.assertEqual(self.policy('{"deploy": "manual", "reason": "new column read by the old release"}'), "manual")

    def test_changed_schema_or_migrations_cannot_be_automatic(self):
        with self.assertRaises(baseline.Refused) as caught:
            self.policy('{"deploy": "auto"}', changed=["internal/db/migrate.go"])
        self.assertIn("internal/db/migrate.go", str(caught.exception))
        self.assertEqual(self.policy('{"deploy": "manual", "reason": "drops a column"}', changed=["internal/db/migrate.go"]),
                         "manual")

    def test_malformed_policy_is_refused(self):
        for text in ('{"deploy": "yes"}', '{"deploy": "manual"}', '{"deploy": "auto", "extra": 1}', '[]'):
            with self.subTest(text=text), self.assertRaises(baseline.Refused):
                self.policy(text)

    def test_repository_policy_is_valid(self):
        with patch.object(baseline, "changed_persistence", return_value=[]):
            self.assertIn(baseline.policy(self.SOURCE), ("auto", "manual"))


class PersistenceDiffTests(unittest.TestCase):
    def run_git(self, results):
        calls = []
        def fake(args, **kwargs):
            calls.append(args)
            return results.pop(0)
        return fake, calls

    def test_present_source_is_compared_only_on_persistence_paths(self):
        fake, calls = self.run_git([subprocess.CompletedProcess([], 0, b"", b""),
                                    subprocess.CompletedProcess([], 0, "internal/db/schema.sql\n", "")])
        with patch.object(baseline.subprocess, "run", side_effect=fake):
            self.assertEqual(baseline.changed_persistence("c" * 40), ["internal/db/schema.sql"])
        # Only the Go server's schema and migrations: the Node src/db/ is gone, and listing it would
        # make every release that removed or touched it look like a schema change.
        self.assertEqual(calls[-1][-3:], ["HEAD", "--", "internal/db/"])
        self.assertNotIn("fetch", [arg for call in calls for arg in call])

    def test_missing_source_is_fetched_and_failures_are_closed(self):
        fake, calls = self.run_git([subprocess.CompletedProcess([], 1, b"", b""),
                                    subprocess.CompletedProcess([], 0, b"", b""),
                                    subprocess.CompletedProcess([], 0, "", "")])
        with patch.object(baseline.subprocess, "run", side_effect=fake):
            self.assertEqual(baseline.changed_persistence("c" * 40), [])
        self.assertIn("fetch", calls[1])
        fake, _ = self.run_git([subprocess.CompletedProcess([], 1, b"", b""), subprocess.CompletedProcess([], 1, b"", b"")])
        with patch.object(baseline.subprocess, "run", side_effect=fake), self.assertRaises(baseline.Refused):
            baseline.changed_persistence("c" * 40)
        for source in ("", "main", "c" * 39):
            with self.subTest(source=source), self.assertRaises(baseline.Refused):
                baseline.changed_persistence(source)



class MainPinTests(unittest.TestCase):
    """A pinned main build (0.7.8 and 0.8.0 returned to sha-29f7268) is that main build and nothing else."""

    def setUp(self):
        self.data = {"version": "0.7.7", "ref": "refs/heads/main", "digest": "sha256:" + "e" * 64,
                     "source": "2" * 40, "run": 45503009230, "attempt": 1}
        d = self.data
        self.record = {"id": d["run"], "run_attempt": 1, "status": "completed", "conclusion": "success",
                       "event": "push", "path": ".github/workflows/docker.yml", "head_branch": "main",
                       "head_sha": d["source"], "repository": {"full_name": baseline.REPO},
                       "head_repository": {"full_name": baseline.REPO}}
        self.verified = [{"verificationResult": {"signature": {"certificate": {"runInvocationURI":
                         f"https://github.com/{baseline.REPO}/actions/runs/{d['run']}/attempts/1",
                         "sourceRepositoryDigest": d["source"]}},
                         "statement": {"subject": [{"name": baseline.IMAGE, "digest": {"sha256": "e" * 64}}]}}}]

    def test_a_main_pin_is_verified_as_a_main_publication(self):
        with patch.object(baseline, "command", side_effect=[self.record, self.verified]) as command:
            baseline.verify(self.data)
        args = command.call_args.args
        self.assertEqual(args[args.index("--source-ref") + 1], "refs/heads/main")

    def test_a_main_pin_cannot_pass_as_a_tag_or_another_branch(self):
        for branch in ("v0.7.7", "feature"):
            with self.subTest(branch=branch), \
                    patch.object(baseline, "command", return_value=dict(self.record, head_branch=branch)), \
                    self.assertRaises(baseline.Refused):
                baseline.verify(self.data)

    def test_only_main_can_be_pinned_as_a_ref(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "rollback.json"
            for ref in ("refs/heads/feature", "main", "refs/tags/v0.7.7", ""):
                path.write_text(json.dumps(dict(self.data, ref=ref)))
                with self.subTest(ref=ref), self.assertRaises(baseline.Refused):
                    baseline.baseline(path)

    def test_a_tag_pin_without_ref_still_means_its_tag(self):
        data = {k: v for k, v in self.data.items() if k != "ref"}
        self.assertEqual(baseline.ref_of(data), "refs/tags/v0.7.7")

    def test_the_repository_pins_nothing(self):
        # The sha-29f7268 pin was for 0.7.8 and 0.8.0 only; from 0.8.1 the previous release resolves.
        self.assertFalse(baseline.CONFIG.exists())
        resolved = {"version": "0.8.0"}
        with patch.object(baseline, "resolve", return_value=resolved) as resolve:
            self.assertIs(baseline.baseline(), resolved)
        resolve.assert_called_once_with()
