"""Exercise release safeguards without signing keys or GitHub access."""
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

import draft
import release
import sign
import versions


class ReleaseTests(unittest.TestCase):
    def test_version_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for name in ("agent/types.go", "agents/android/app/build.gradle.kts",
                         "agents/ios/tools/generate-project.py",
                         "agents/ios/ReinAgent.xcodeproj/project.pbxproj"):
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(versions.ROOT / name, path)
            _, code = versions.check(root)
            path.write_text(path.read_text().replace(f"CURRENT_PROJECT_VERSION = {code};",
                                                     "CURRENT_PROJECT_VERSION = 0;", 1))
            with self.assertRaises(ValueError):
                versions.check(root)

    @patch.dict("os.environ", {"REIN_CERT_SHA256": "ab" * 32})
    @patch("sign.subprocess.check_output")
    def test_certificate_and_manifest(self, output):
        cert = "Signer #1 certificate SHA-256 digest: " + "ab" * 32
        name, code = versions.check()
        package = f"package: name='io.rein.agent' versionCode='{code}' versionName='{name}'"
        output.side_effect = [cert, package]
        sign.verify("agent.apk")
        for bad in (cert.replace("ab", "00"), cert + "\n" + cert, cert + "\nCN=Android Debug"):
            output.side_effect = [bad]
            with self.assertRaises(ValueError):
                sign.verify("agent.apk")
        for bad in (package + "\napplication-debuggable", package.replace("agent", "fixture"),
                    package.replace(name, "wrong"), package.replace("versionCode=", "other=")):
            output.side_effect = [cert, bad]
            with self.assertRaises(ValueError):
                sign.verify("agent.apk")

    @patch.dict("os.environ", {"VERSION": "v0.1.0", "RELEASE_APK": "agent.apk"})
    @patch("release.prepare")
    @patch("sign.verify", side_effect=ValueError("invalid signature"))
    def test_verify_before_packaging(self, verify, prepare):
        with self.assertRaises(ValueError):
            release.main()
        verify.assert_called_once_with(Path("agent.apk"))
        prepare.assert_not_called()

    @patch("draft.output")
    def test_require_checks_and_new_tag(self, output):
        success = '[{"conclusion":"success","headSha":"abc"}]'
        for runs in ("[]", success.replace("abc", "def"), success.replace("success", "failure")):
            output.side_effect = [runs]
            with self.assertRaises(SystemExit):
                draft.preflight("v0.1.0", "abc")
        output.side_effect = [success, '[{"ref":"refs/tags/v0.1.0"}]']
        with self.assertRaises(SystemExit):
            draft.preflight("v0.1.0", "abc")

    @patch("draft.revision", return_value="abc")
    @patch("draft.preflight")
    @patch("draft.verify_archives")
    @patch("draft.subprocess.run")
    def test_explicit_draft(self, run, verify, preflight, revision):
        with patch("sys.argv", ["draft.py", "v0.1.0"]):
            draft.main()
        preflight.assert_not_called()
        self.assertEqual([call.args[0][0] for call in run.call_args_list], ["make", "make"])
        with patch("sys.argv", ["draft.py", "v0.1.0", "--draft"]), \
                patch("pathlib.Path.read_text", return_value="sha  archive.tar.gz\n"):
            draft.main()
        command = run.call_args.args[0]
        self.assertEqual(command[:4], ["gh", "release", "create", "v0.1.0"])
        self.assertIn("--draft", command)
        self.assertEqual(command[command.index("--target") + 1], "abc")
        self.assertIn(draft.DIST / "archive.tar.gz", command)

    @patch("sign.subprocess.run")
    @patch("sign.verify")
    def test_failed_signing_check_preserves_previous_output(self, verify, run):
        with tempfile.TemporaryDirectory() as tmp:
            target = Path(tmp) / "signed.apk"
            target.write_bytes(b"previous")
            verify.side_effect = ValueError("bad certificate")
            settings = {"REIN_KEYSTORE": str(Path(tmp) / "placeholder"),
                        "REIN_KEY_ALIAS": "test", "REIN_CERT_SHA256": "ab" * 32}
            Path(settings["REIN_KEYSTORE"]).touch()
            with patch.dict("os.environ", settings), patch.object(sign, "SIGNED", target):
                with self.assertRaisesRegex(ValueError, "bad certificate"):
                    sign.main()
            self.assertEqual(target.read_bytes(), b"previous")
            self.assertEqual(run.call_args.args[0][1], "sign")
            verify.assert_called_once()

    @patch("draft.revision", side_effect=["abc", "def"])
    @patch("draft.preflight")
    @patch("draft.verify_archives")
    @patch("draft.subprocess.run")
    def test_changed_commit_prevents_upload(self, run, verify, preflight, revision):
        with patch("sys.argv", ["draft.py", "v0.1.0", "--draft"]):
            with self.assertRaisesRegex(SystemExit, "Checkout changed"):
                draft.main()
        self.assertEqual([call.args[0][0] for call in run.call_args_list], ["make", "make"])
