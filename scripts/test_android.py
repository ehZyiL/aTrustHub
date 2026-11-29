"""Regression checks for APK completeness and safe Android automation."""

import contextlib
import io
import json
from pathlib import Path
import tempfile
import tarfile
import unittest
import warnings
from unittest.mock import patch
import zipfile

import android


class AndroidBuildTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.lock = self.root / "inputs.json"
        self.lock.write_text('{"go":"fixture"}', encoding="utf-8")
        self.apk = self.root / "app.apk"
        self.receipt = self.root / "apk-receipt.json"

    def bundle(self, missing=None, corrupt=None, duplicate=False):
        libraries = {name: f"fixture-{name}".encode() for name in android.LIBRARIES}
        native = {"schema": 2, "target": "android/arm64", "inputs_sha256": android.digest(self.lock.read_bytes()),
                  "sha256": {f"jniLibs/arm64-v8a/{name}": android.digest(data) for name, data in libraries.items()}}
        manifest = json.dumps(native).encode()
        with zipfile.ZipFile(self.apk, "w") as archive:
            if missing != "manifest":
                archive.writestr("assets/build-manifest.json", manifest)
            for name, data in libraries.items():
                if name != missing:
                    archive.writestr(f"lib/arm64-v8a/{name}", b"wrong" if name == corrupt else data)
            if duplicate:
                archive.writestr("assets/build-manifest.json", manifest)
        self.receipt.write_text(json.dumps({"apk_sha256": android.digest(self.apk.read_bytes()),
                                           "native_receipt_sha256": android.digest(manifest)}), encoding="utf-8")

    def verify(self):
        android.verify_apk(self.apk, self.lock, self.receipt)

    def test_complete_apk_passes(self):
        self.bundle()
        self.verify()

    def test_missing_manifest_or_any_native_component_fails(self):
        for name in ("manifest", *android.LIBRARIES):
            with self.subTest(missing=name):
                self.bundle(missing=name)
                with self.assertRaisesRegex(RuntimeError, "missing"):
                    self.verify()

    def test_native_tampering_fails_even_when_apk_receipt_matches(self):
        self.bundle(corrupt="libandroid_probe.so")
        with self.assertRaisesRegex(RuntimeError, "checksum"):
            self.verify()

    def test_stale_apk_receipt_and_changed_lock_fail(self):
        self.bundle()
        with self.apk.open("ab") as output:
            output.write(b"changed")
        with self.assertRaisesRegex(RuntimeError, "match its receipt"):
            self.verify()
        self.bundle()
        self.lock.write_text("changed", encoding="utf-8")
        with self.assertRaisesRegex(RuntimeError, "different build inputs"):
            self.verify()

    def test_duplicate_receipt_is_rejected(self):
        with warnings.catch_warnings():
            warnings.simplefilter("ignore", UserWarning)
            self.bundle(duplicate=True)
        with self.assertRaisesRegex(RuntimeError, "duplicated"):
            self.verify()

    def test_default_clean_keeps_apks_reports_native_and_user_settings(self):
        for name in ("android/app/build/intermediates/tmp", "android/.gradle/cache", "android/app/build/outputs/app.apk",
                     "android/app/build/reports/results.xml", "build/android/core/lib.so", ".unipi/settings.json", "android/local.properties"):
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("keep", encoding="utf-8")
        android.clean(self.root)
        self.assertFalse((self.root / "android/app/build/intermediates").exists())
        for name in ("android/app/build/outputs/app.apk", "android/app/build/reports/results.xml", "build/android/core/lib.so",
                     ".unipi/settings.json", "android/local.properties"):
            self.assertTrue((self.root / name).exists(), name)

    def test_clean_rejects_symlink_outside_repository(self):
        outside = self.root / "outside"
        outside.mkdir()
        repo = self.root / "repo"
        (repo / "android").mkdir(parents=True)
        (repo / "android/.gradle").symlink_to(outside, target_is_directory=True)
        with self.assertRaisesRegex(RuntimeError, "outside"):
            android.clean(repo)
        self.assertTrue(outside.is_dir())

    def test_instrumentation_failure_with_zero_adb_exit_is_failure(self):
        for report in ("FAILURES!!!", "INSTRUMENTATION_FAILED", "OK (1 test)\nshortMsg=Process crashed."):
            with self.subTest(report=report), patch.object(android, "run", side_effect=["", report]), contextlib.redirect_stdout(io.StringIO()):
                with self.assertRaises(RuntimeError):
                    android.instrument(["adb"], android.DEFAULT_CLASSES)

    def test_active_vpn_prevents_device_test(self):
        with patch.object(android, "run", return_value="ServiceRecord io.github.ehzyil.connecthub/.vpn.HubVpnService") as run:
            with self.assertRaisesRegex(RuntimeError, "existing Hub VPN"):
                android.instrument(["adb"], android.DEFAULT_CLASSES)
            self.assertEqual(1, run.call_count)

    def test_instrument_requests_raw_per_test_statuses(self):
        report = "INSTRUMENTATION_STATUS_CODE: 1\nINSTRUMENTATION_STATUS_CODE: 0\nOK (1 test)"
        with patch.object(android, "run", side_effect=["", report]) as run, contextlib.redirect_stdout(io.StringIO()):
            android.instrument(["adb"], android.DEFAULT_CLASSES)
            self.assertIn("-r", run.call_args.args[0])

    def test_zero_execution_or_all_skipped_never_passes(self):
        for report in ("OK (0 tests)", "INSTRUMENTATION_STATUS_CODE: -3\nOK (1 test)"):
            with self.subTest(report=report), patch.object(android, "run", side_effect=["", report]), contextlib.redirect_stdout(io.StringIO()):
                with self.assertRaises(RuntimeError):
                    android.instrument(["adb"], android.DEFAULT_CLASSES, allow_skips=True)

    def test_partial_skip_is_reported_and_requires_explicit_option(self):
        report = "INSTRUMENTATION_STATUS_CODE: 0\nINSTRUMENTATION_STATUS_CODE: -3\nOK (2 tests)"
        for allow in (False, True):
            with self.subTest(allow=allow), patch.object(android, "run", side_effect=["", report]), contextlib.redirect_stdout(io.StringIO()) as output:
                if allow:
                    android.instrument(["adb"], android.DEFAULT_CLASSES, allow_skips=True)
                else:
                    with self.assertRaisesRegex(RuntimeError, "incomplete"):
                        android.instrument(["adb"], android.DEFAULT_CLASSES)
                self.assertIn("1 passed, 1 skipped", output.getvalue())

    def test_device_workflow_only_replaces_install_and_never_uninstalls(self):
        with patch.object(android, "ROOT", self.root), patch.object(android, "environment", return_value={}), \
                patch.object(android, "device", return_value=["adb", "-s", "fixture"]), \
                patch.object(android, "backup") as backup, patch.object(android, "require_idle"), \
                patch.object(android, "gradle"), patch.object(android, "verify_apk"), \
                patch.object(android, "artifacts", return_value=(self.apk, self.receipt)), \
                patch.object(android, "instrument") as instrument, patch.object(android, "run") as run, \
                patch("sys.argv", ["android.py", "device-test"]), contextlib.redirect_stdout(io.StringIO()):
            (self.root / "packaging").mkdir()
            (self.root / "packaging/build-inputs.json").write_text("{}", encoding="utf-8")
            android.main()
            backup.assert_called_once()
            instrument.assert_called_once()
            self.assertEqual(2, run.call_count)
            for call in run.call_args_list:
                self.assertEqual(["install", "-r", "-t"], call.args[0][3:6])

    def test_failed_or_empty_backup_stops_without_claiming_success(self):
        for remote_failure in (False, True):
            folder = self.root / str(remote_failure)
            folder.mkdir()
            calls = []

            def fake_run(command, **kwargs):
                calls.append(command)
                if kwargs.get("capture"):
                    return f"package:{android.PACKAGE}\n"
                self.assertEqual(["shell", "-T", "run-as"], command[1:4])
                if remote_failure:
                    raise RuntimeError("remote tar failure")
                kwargs["stdout"].write(b"not a tar")

            with patch.object(android, "run", side_effect=fake_run), \
                    patch.object(android.tempfile, "mkdtemp", return_value=str(folder)), \
                    contextlib.redirect_stdout(io.StringIO()) as output:
                with self.assertRaises(RuntimeError):
                    android.backup(["adb"])
                self.assertNotIn("Private backup", output.getvalue())
                self.assertFalse(folder.exists())
                self.assertEqual(2, len(calls))

    def test_backup_reads_all_payload_and_rejects_truncation(self):
        target = self.root / "backup.tar"
        payload = b"fixture-private-data" * 100
        with tarfile.open(target, "w") as archive:
            info = tarfile.TarInfo("./no_backup/app-core/config.json")
            info.size = len(payload)
            archive.addfile(info, io.BytesIO(payload))
        android.validate_backup(target)
        target.write_bytes(target.read_bytes()[:1024])
        with self.assertRaises(RuntimeError):
            android.validate_backup(target)


if __name__ == "__main__":
    unittest.main()
