"""Run the M2 gate up to its first write, without an Engine or a provider."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[3]


class ScanPreflight(unittest.TestCase):
    def test_only_matching_private_originals_reach_the_first_post(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            mounts = []
            for name in ("kimi", "deepseek"):
                source = work / (name + ".key")
                source.write_bytes(b"test-only-" + name.encode() + b"\n")
                source.chmod(0o400)
                mounts.append({"type": "bind", "source": str(source), "read_only": True,
                               "target": "/run/switchback-provider/" + source.name})
            (work / "config").write_text(json.dumps({"services": {
                service: {"volumes": mounts} for service in ("assistant-litellm", "switchback-backend")
            }}))
            for name, script in {
                "curl": 'case "$*" in *POST*) touch "$STUB/post"; exit 42 ;; *healthz) exit 0 ;; *) exit 43 ;; esac',
                "link": "exit 44", "jq": "echo '{}'", "shasum": "cat >/dev/null; echo test-only",
                "docker": """
case "$*" in
  *test-only-*) touch "$STUB/leak"; exit 1 ;;
  compose*' ps -q '*) printf '%064d\\n' 1 ;;
  compose*' config --format json --no-path-resolution') cat "$STUB/config" ;;
  inspect*State.Health.Status*) echo healthy ;;
  inspect*HostConfig.PortBindings*) echo '{}' ;;
  inspect*Config.Env*) echo SWITCHBACK_ASSISTANT_MODEL_PROFILE=kimi-code-assistant-openai-v1 ;;
  exec*' awk '*) echo 1 ;;
  'exec -i '*) shift 3; exec python3 -I -B -c "$5" "$STUB/${6##*/}" ;;
  *) exit 45 ;;
esac""",
            }.items():
                path = work / name
                path.write_text("#!/bin/sh\nset -eu\n" + script + "\n")
                path.chmod(0o700)
            original = work / "original"
            env = {"PATH": directory + os.pathsep + os.environ["PATH"], "STUB": directory,
                   "SWITCHBACK_M2_REAL_PROVIDER_SKIP_LOCAL_UP": "1",
                   "SWITCHBACK_M2_REAL_PROVIDER_DATA_ROOT": str(work / "result"),
                   "SWITCHBACK_M2_DEEPSEEK_SCAN_FILE": str(original)}
            for content, mode, matches in [(b"test-only-kimi\n", 0o400, False),
                                           (b"test-only-deepseek\n", 0o644, False),
                                           (b"test-only-deepseek\n", 0o600, True)]:
                original.unlink(missing_ok=True)
                original.write_bytes(content)
                original.chmod(mode)
                result = subprocess.run(["sh", str(ROOT / "scripts/run-m2-real-provider-acceptance")],
                                        cwd=work, env=env, capture_output=True, timeout=15)
                self.assertNotIn(b"test-only-", result.stdout + result.stderr)
                self.assertFalse((work / "leak").exists())
                self.assertEqual((work / "post").exists(), matches)
                if matches:
                    self.assertEqual(result.returncode, 42)
                else:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(b"SWITCHBACK_M2_DEEPSEEK_SCAN_FILE", result.stderr)
