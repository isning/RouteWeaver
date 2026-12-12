"""No dropped tests: exhaustive package partition and shared-gate dry fixtures."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

from backend_packages import HEAVY, SHARDS, partition

ROOT = Path(__file__).resolve().parents[1]
PACKAGES = ["routeweaver", "routeweaver/cmd/routeweaver", *HEAVY.values(), "routeweaver/internal/new_package"]


class BackendPackagesTests(unittest.TestCase):
    def test_partition_is_disjoint_exhaustive_and_new_packages_default_core(self):
        shards = partition(PACKAGES)
        flattened = [p for packages in shards.values() for p in packages]
        self.assertCountEqual(flattened, PACKAGES)
        self.assertEqual(len(set(flattened)), len(flattened))
        self.assertIn(PACKAGES[-1], shards["core"])
        for name, package in HEAVY.items():
            self.assertEqual(shards[name], [package])

    def test_invalid_inventories_fail_closed(self):
        for invalid in ([], PACKAGES + [PACKAGES[0]], list(HEAVY.values()),
                        PACKAGES + ["other/pkg"], PACKAGES + ["routeweaver/a b"]):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                partition(invalid)
        for package in HEAVY.values():
            with self.assertRaises(ValueError):
                partition([p for p in PACKAGES if p != package])

    def fixture(self, directory):
        scripts = directory / "scripts"
        scripts.mkdir()
        for name in ("verify.sh", "backend_packages.py", "go_test_shards.py"):
            shutil.copy(ROOT / "scripts" / name, scripts / name)
        (scripts / "format.sh").write_text("#!/bin/sh\necho '[\"format\", \"--check\"]' >> \"$CALL_LOG\"\n")
        (scripts / "format.sh").chmod(0o755)
        (scripts / "go.sh").write_text('''#!/usr/bin/env python3
import json, os, sys
args = sys.argv[1:]
with open(os.environ['CALL_LOG'], 'a') as stream:
    stream.write(json.dumps(args) + '\\n')
if args == ['list', './...']:
    if os.environ.get('FAIL_LIST'): sys.exit(7)
    print(os.environ['INVENTORY'])
if args[0] == 'test' and '-list' in args:
    print('TestFirst\\nTestSecond\\nTestThird\\nTestFourth')
if os.environ.get('FAIL_TEST') and args[0] == 'test': sys.exit(8)
if os.environ.get('FAIL_TEST_RUN') and args[0] == 'test' and '-list' not in args: sys.exit(9)
''')
        (scripts / "go.sh").chmod(0o755)
        return {**os.environ, "CALL_LOG": str(directory / "calls.jsonl"), "INVENTORY": "\n".join(PACKAGES)}

    def run_gate(self, directory, mode, env):
        return subprocess.run(["bash", "scripts/verify.sh", mode], cwd=directory,
                              env=env, capture_output=True, text=True, timeout=10)

    def test_backend_and_ci_stages_execute_identical_complete_commands(self):
        recordings = []
        for modes in (["backend"], [f"backend_{s}" for s in (*SHARDS, "managed")]):
            with tempfile.TemporaryDirectory() as tmp:
                directory = Path(tmp)
                env = self.fixture(directory)
                for mode in modes:
                    result = self.run_gate(directory, mode, env)
                    self.assertEqual(result.returncode, 0, result.stderr)
                calls = [json.loads(line) for line in Path(env["CALL_LOG"]).read_text().splitlines()]
                recordings.append(calls)
        self.assertEqual(
            sorted(recordings[0], key=json.dumps),
            sorted(recordings[1], key=json.dumps),
        )
        tests = [c for c in recordings[0] if c[0] == "test" and "-list" not in c]
        expected_tests = 1  # The single complete core-package command.
        for variable in (
            "ROUTEWEAVER_BACKUP_TEST_SHARDS",
            "ROUTEWEAVER_HTTPAPI_TEST_SHARDS",
            "ROUTEWEAVER_STORE_TEST_SHARDS",
        ):
            shard_count = int(env.get(variable, "6"))
            expected_tests += min(4, shard_count)  # The fixture advertises four test names.
        self.assertEqual(len(tests), expected_tests)
        for call in tests:
            self.assertEqual(call[:2], ["test", "-race"])
            self.assertIn("-count=1", call)
            timeout = "-timeout=30m" if "routeweaver/internal/httpapi" in call else "-timeout=20m"
            self.assertIn(timeout, call)
        self.assertCountEqual({p for c in tests for p in c if p in PACKAGES}, PACKAGES)
        sb_tags = "with_gvisor,with_quic,with_dhcp,with_wireguard,with_utls,with_acme,with_clash_api,with_tailscale,with_ccm,with_ocm,with_cloudflared,with_naive_outbound,with_usbip,with_openvpn,with_openconnect,badlinkname,tfogo_checklinkname0,with_purego"
        for call in (["format", "--check"], ["vet", "./..."], ["build", "./..."],
                     ["-C", "runtimes/xray", "vet", "./..."],
                     ["-C", "runtimes/xray", "build", "./..."],
                     ["-C", "runtimes/sing-box", "vet", "-tags", sb_tags, "./..."],
                     ["-C", "runtimes/sing-box", "build", "-tags", sb_tags, "./..."]):
            self.assertIn(call, recordings[0])
        for runtime_dir in ("runtimes/xray", "runtimes/sing-box"):
            managed_test = next(c for c in recordings[0] if c[:3] == ["-C", runtime_dir, "test"])
            self.assertIn("-race", managed_test)
            self.assertIn("-count=1", managed_test)
            self.assertIn("-timeout=10m", managed_test)
            self.assertEqual(managed_test[-1], "./...")
        verify = (ROOT / "scripts/verify.sh").read_text()
        self.assertIn("static_gate; secrets_gate; backend_gate; web_gate", verify)
        self.assertIn("complete backup suite, parallel shards", verify)
        self.assertIn("complete HTTP API suite, parallel shards", verify)
        self.assertIn("complete store suite, parallel shards", verify)

    def test_parallelism_can_be_bounded_or_defaults_to_go_auto(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            env = self.fixture(directory)
            env["ROUTEWEAVER_GO_TEST_PARALLELISM"] = "4"
            result = self.run_gate(directory, "backend_backup", env)
            self.assertEqual(result.returncode, 0, result.stderr)
            calls = [json.loads(line) for line in Path(env["CALL_LOG"]).read_text().splitlines()]
            test_call = next(call for call in calls if call[0] == "test" and "-list" not in call)
            self.assertEqual(test_call[2], "-p=4")

    def test_invalid_parallelism_fails_before_running_tests(self):
        for value in ("0", "-1", "2x"):
            with self.subTest(value=value), tempfile.TemporaryDirectory() as tmp:
                directory = Path(tmp)
                env = self.fixture(directory)
                env["ROUTEWEAVER_GO_TEST_PARALLELISM"] = value
                result = self.run_gate(directory, "backend_core", env)
                self.assertEqual(result.returncode, 2)
                self.assertFalse(Path(env["CALL_LOG"]).exists())

    def test_inventory_and_test_failures_cannot_pass_gate(self):
        for extra in ({"FAIL_LIST": "1"}, {"INVENTORY": "routeweaver/only"}, {"FAIL_TEST": "1"}):
            with tempfile.TemporaryDirectory() as tmp:
                directory = Path(tmp)
                env = {**self.fixture(directory), **extra}
                result = self.run_gate(directory, "backend_core", env)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("PASS:", result.stdout)
                if "FAIL_TEST" not in extra:
                    calls = Path(env["CALL_LOG"]).read_text()
                    self.assertNotIn('"test"', calls)

    def test_parallel_shard_failure_cannot_pass_and_invalid_count_is_rejected(self):
        for mode, setting in (("backend_backup", "ROUTEWEAVER_BACKUP_TEST_SHARDS"),
                              ("backend_httpapi", "ROUTEWEAVER_HTTPAPI_TEST_SHARDS"),
                              ("backend_store", "ROUTEWEAVER_STORE_TEST_SHARDS")):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as tmp:
                directory = Path(tmp)
                env = self.fixture(directory)
                env["FAIL_TEST_RUN"] = "1"
                result = self.run_gate(directory, mode, env)
                self.assertNotEqual(result.returncode, 0)
            with self.subTest(mode=mode, invalid=True), tempfile.TemporaryDirectory() as tmp:
                directory = Path(tmp)
                env = self.fixture(directory)
                env[setting] = "0"
                result = self.run_gate(directory, mode, env)
                self.assertEqual(result.returncode, 2)


if __name__ == "__main__":
    unittest.main()
