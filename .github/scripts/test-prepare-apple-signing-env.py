#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Unit tests for .github/scripts/prepare-apple-signing-env.py and app/scripts/with-ios-secrets.sh."""

from __future__ import annotations

import base64
import json
import os
import pathlib
import stat
import subprocess
import sys
import tempfile
import unittest


REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
PREPARE_SCRIPT = REPO_ROOT / ".github" / "scripts" / "prepare-apple-signing-env.py"
WITH_SECRETS_SCRIPT = REPO_ROOT / "app" / "scripts" / "with-ios-secrets.sh"

SAMPLE_P8_PEM = "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEF\n-----END PRIVATE KEY-----\n"
SAMPLE_SSH_PEM = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmU=\n-----END OPENSSH PRIVATE KEY-----\n"


def parse_env_file(path: pathlib.Path) -> dict[str, str]:
    parsed: dict[str, str] = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if "=" in line:
            key, value = line.split("=", 1)
            parsed[key] = value
    return parsed


class PrepareAppleSigningEnvTest(unittest.TestCase):
    def test_boveda_files_take_precedence_over_direct_secrets(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            temp_root = pathlib.Path(temporary_directory)
            runner_temp = temp_root / "runner-temp"
            boveda_directory = runner_temp / "boveda"
            boveda_directory.mkdir(parents=True)
            github_env = temp_root / "github.env"
            github_env.touch()

            written = {
                "appstore_connect_key_id": str(boveda_directory / "asc_key_id"),
                "appstore_connect_issuer_id": str(boveda_directory / "asc_issuer_id"),
                "appstore_connect_private_key_base64": str(boveda_directory / "asc_key.b64"),
                "match_password": str(boveda_directory / "match_password"),
                "match_ssh_private_key_base64": str(boveda_directory / "match_ssh.b64"),
            }
            pathlib.Path(written["appstore_connect_key_id"]).write_text("BOVEDAKEY1\n", encoding="utf-8")
            pathlib.Path(written["appstore_connect_issuer_id"]).write_text("boveda-issuer-uuid\n", encoding="utf-8")
            pathlib.Path(written["appstore_connect_private_key_base64"]).write_text(
                base64.b64encode(SAMPLE_P8_PEM.encode("utf-8")).decode("utf-8"),
                encoding="utf-8",
            )
            pathlib.Path(written["match_password"]).write_text("boveda-match-pass\n", encoding="utf-8")
            pathlib.Path(written["match_ssh_private_key_base64"]).write_text(
                base64.b64encode(SAMPLE_SSH_PEM.encode("utf-8")).decode("utf-8"),
                encoding="utf-8",
            )

            env = os.environ.copy()
            env.update(
                {
                    "RUNNER_TEMP": str(runner_temp),
                    "GITHUB_ENV": str(github_env),
                    "BOVEDA_WRITTEN_FILES": json.dumps(written),
                    "DIRECT_ASC_KEY_ID": "STALEKEY99",
                    "DIRECT_ASC_ISSUER_ID": "stale-issuer",
                    "DIRECT_ASC_KEY_P8": "stale-key",
                    "DIRECT_MATCH_PASSWORD": "stale-password",
                    "DIRECT_MATCH_SSH_PRIVATE_KEY": "stale-ssh",
                    "DIRECT_APPLE_TEAM_ID": "WFR732PRT8",
                }
            )

            result = subprocess.run(
                [sys.executable, str(PREPARE_SCRIPT), "--skip-ssh-keyscan"],
                env=env,
                capture_output=True,
                text=True,
                check=True,
            )

            exported = parse_env_file(github_env)
            self.assertEqual("BOVEDAKEY1", exported["APP_STORE_CONNECT_API_KEY_ID"])
            self.assertEqual("boveda-issuer-uuid", exported["APP_STORE_CONNECT_API_KEY_ISSUER_ID"])
            self.assertEqual("boveda-match-pass", exported["MATCH_PASSWORD"])
            self.assertEqual("WFR732PRT8", exported["APPLE_TEAM_ID"])

            p8_path = pathlib.Path(exported["APP_STORE_CONNECT_API_KEY_PATH"])
            ssh_path = runner_temp / "match_deploy_key"
            self.assertEqual(SAMPLE_P8_PEM, p8_path.read_text(encoding="utf-8"))
            self.assertEqual(SAMPLE_SSH_PEM, ssh_path.read_text(encoding="utf-8"))
            self.assertEqual(0o600, stat.S_IMODE(p8_path.stat().st_mode))
            self.assertEqual(0o600, stat.S_IMODE(ssh_path.stat().st_mode))
            self.assertIn("::add-mask::BOVEDAKEY1", result.stdout)
            self.assertIn("::add-mask::MIIEvQIBADANBgkqhkiG9w0BAQEF", result.stdout)

    def test_direct_secret_fallback_and_raw_pem_support(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            temp_root = pathlib.Path(temporary_directory)
            runner_temp = temp_root / "runner-temp"
            runner_temp.mkdir()
            github_env = temp_root / "github.env"
            github_env.touch()

            env = os.environ.copy()
            env.pop("BOVEDA_WRITTEN_FILES", None)
            env.update(
                {
                    "RUNNER_TEMP": str(runner_temp),
                    "GITHUB_ENV": str(github_env),
                    "DIRECT_ASC_KEY_ID": "DIRECTKEY1",
                    "DIRECT_ASC_ISSUER_ID": "direct-issuer",
                    "DIRECT_ASC_KEY_P8": SAMPLE_P8_PEM.strip(),
                    "DIRECT_MATCH_PASSWORD": "direct-match-password",
                    "DIRECT_MATCH_SSH_PRIVATE_KEY": SAMPLE_SSH_PEM.strip(),
                }
            )

            subprocess.run(
                [sys.executable, str(PREPARE_SCRIPT), "--skip-ssh-keyscan"],
                env=env,
                capture_output=True,
                text=True,
                check=True,
            )

            exported = parse_env_file(github_env)
            self.assertEqual("DIRECTKEY1", exported["APP_STORE_CONNECT_API_KEY_ID"])
            self.assertEqual(SAMPLE_P8_PEM, pathlib.Path(exported["APP_STORE_CONNECT_API_KEY_PATH"]).read_text(encoding="utf-8"))
            self.assertEqual(SAMPLE_SSH_PEM, (runner_temp / "match_deploy_key").read_text(encoding="utf-8"))

    def test_fails_closed_when_required_credentials_are_missing(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            temp_root = pathlib.Path(temporary_directory)
            runner_temp = temp_root / "runner-temp"
            runner_temp.mkdir()
            github_env = temp_root / "github.env"
            github_env.touch()

            env = {
                "PATH": os.environ.get("PATH", ""),
                "RUNNER_TEMP": str(runner_temp),
                "GITHUB_ENV": str(github_env),
            }
            result = subprocess.run(
                [sys.executable, str(PREPARE_SCRIPT), "--skip-ssh-keyscan"],
                env=env,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertNotEqual(0, result.returncode)
            self.assertIn("Missing required Apple signing credentials", result.stderr)
            self.assertIn("BOVEDA_URL", result.stderr)


class WithAppleSecretsShellWrapperTest(unittest.TestCase):
    def test_fetches_scoped_boveda_secrets_and_cleans_up_temp_p8(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            temp_root = pathlib.Path(temporary_directory)
            fake_bin = temp_root / "bin"
            fake_bin.mkdir()
            invocation_log = temp_root / "boveda.log"
            capture_json = temp_root / "captured.json"

            p8_b64 = base64.b64encode(SAMPLE_P8_PEM.encode("utf-8")).decode("utf-8")
            stub_boveda = fake_bin / "boveda"
            stub_boveda.write_text(
                f"""#!/usr/bin/env python3
import pathlib, sys
args = sys.argv[1:]
with open({str(invocation_log)!r}, "a", encoding="utf-8") as fh:
    fh.write(" ".join(args) + "\\n")
if "--profile" in args:
    profile_index = args.index("--profile")
    args = args[:profile_index] + args[profile_index + 2:]
assert args[0] == "secret" and args[1] == "get", args
name = args[2]
out_file = args[args.index("--out-file") + 1]
values = {{
    "appstore_connect_key_id": "KEYFROMBOV",
    "appstore_connect_issuer_id": "issuer-from-boveda",
    "appstore_connect_private_key_base64": {p8_b64!r},
    "match_password": "match-pass-from-boveda",
}}
pathlib.Path(out_file).write_text(values[name], encoding="utf-8")
""",
                encoding="utf-8",
            )
            stub_boveda.chmod(0o755)

            probe_command = fake_bin / "probe-fastlane"
            probe_command.write_text(
                f"""#!/usr/bin/env python3
import json, os, pathlib, stat
p8_path = pathlib.Path(os.environ["APP_STORE_CONNECT_API_KEY_PATH"])
payload = {{
    "key_id": os.environ["APP_STORE_CONNECT_API_KEY_ID"],
    "issuer_id": os.environ["APP_STORE_CONNECT_API_KEY_ISSUER_ID"],
    "match_password": os.environ.get("MATCH_PASSWORD", ""),
    "p8_path": str(p8_path),
    "p8_content": p8_path.read_text(encoding="utf-8"),
    "p8_mode": stat.S_IMODE(p8_path.stat().st_mode),
}}
pathlib.Path({str(capture_json)!r}).write_text(json.dumps(payload), encoding="utf-8")
""",
                encoding="utf-8",
            )
            probe_command.chmod(0o755)

            env = {
                "PATH": f"{fake_bin}:{os.environ.get('PATH', '')}",
                "OBSERVE_BOVEDA_PROJECT": "cafecito",
                "OBSERVE_BOVEDA_ENV": "prod",
                "OBSERVE_BOVEDA_PATH": "/signing/apple",
                "OBSERVE_BOVEDA_PROFILE": "operator-test",
            }
            subprocess.run(
                ["bash", str(WITH_SECRETS_SCRIPT), str(probe_command), "mac", "build"],
                env=env,
                check=True,
                capture_output=True,
                text=True,
            )

            captured = json.loads(capture_json.read_text(encoding="utf-8"))
            self.assertEqual("KEYFROMBOV", captured["key_id"])
            self.assertEqual("issuer-from-boveda", captured["issuer_id"])
            self.assertEqual("match-pass-from-boveda", captured["match_password"])
            self.assertEqual(SAMPLE_P8_PEM, captured["p8_content"])
            self.assertEqual(0o600, captured["p8_mode"])
            self.assertFalse(
                pathlib.Path(captured["p8_path"]).exists(),
                "temporary decoded .p8 file must be removed on exit",
            )

            calls = invocation_log.read_text(encoding="utf-8")
            self.assertIn("--profile operator-test", calls)
            self.assertIn("--project cafecito --env prod --path /signing/apple", calls)
            self.assertIn("secret get match_password", calls)

    def test_notarize_skips_match_password_and_dry_run_skips_boveda(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            temp_root = pathlib.Path(temporary_directory)
            fake_bin = temp_root / "bin"
            fake_bin.mkdir()
            invocation_log = temp_root / "boveda.log"
            p8_b64 = base64.b64encode(SAMPLE_P8_PEM.encode("utf-8")).decode("utf-8")

            stub_boveda = fake_bin / "boveda"
            stub_boveda.write_text(
                f"""#!/usr/bin/env python3
import pathlib, sys
args = sys.argv[1:]
with open({str(invocation_log)!r}, "a", encoding="utf-8") as fh:
    fh.write(" ".join(args) + "\\n")
name = args[2]
out_file = args[args.index("--out-file") + 1]
values = {{
    "appstore_connect_key_id": "KEYNOTARY",
    "appstore_connect_issuer_id": "issuer-notary",
    "appstore_connect_private_key_base64": {p8_b64!r},
}}
pathlib.Path(out_file).write_text(values[name], encoding="utf-8")
""",
                encoding="utf-8",
            )
            stub_boveda.chmod(0o755)

            env = {"PATH": f"{fake_bin}:{os.environ.get('PATH', '')}"}
            subprocess.run(
                ["bash", str(WITH_SECRETS_SCRIPT), "true", "mac", "notarize", "dry_run:true"],
                env=env,
                check=True,
            )
            self.assertFalse(invocation_log.exists(), "dry_run:true must not invoke boveda")

            subprocess.run(
                ["bash", str(WITH_SECRETS_SCRIPT), "true", "mac", "notarize"],
                env=env,
                check=True,
            )
            calls = invocation_log.read_text(encoding="utf-8")
            self.assertIn("secret get appstore_connect_key_id", calls)
            self.assertNotIn("match_password", calls)


if __name__ == "__main__":
    unittest.main()
