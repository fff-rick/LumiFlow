import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import tempfile
import unittest

from init_fusion_env import initialize

ROOT = Path(__file__).resolve().parents[2]


class FusionSecretsTest(unittest.TestCase):
    def test_private_random_file_and_no_overwrite(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "fusion.env"
            self.assertTrue(initialize(path))
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
            original = path.read_bytes()
            values = dict(line.split("=", 1) for line in original.decode().splitlines() if line and not line.startswith("#"))
            passwords = [value for name, value in values.items() if name != "ADMIN"]
            self.assertEqual(len(passwords), 6)
            self.assertTrue(all(re.fullmatch(r"[0-9a-f]{64}", value) for value in passwords))
            self.assertEqual(len(set(passwords)), 6)
            self.assertFalse(initialize(path))
            self.assertEqual(path.read_bytes(), original)
            result = subprocess.run(["python3", str(ROOT / "live-platform/scripts/init_fusion_env.py"), str(path)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0)
            self.assertTrue(all(value not in result.stdout + result.stderr for value in passwords))

    @unittest.skipUnless(shutil.which("docker"), "Docker Compose CLI unavailable")
    def test_compose_wiring_missing_values_and_mode_override(self):
        if subprocess.run(["docker", "compose", "version"], capture_output=True).returncode:
            self.skipTest("Docker Compose plugin unavailable")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "fusion.env"
            initialize(path)
            values = dict(line.split("=", 1) for line in path.read_text().splitlines() if line and not line.startswith("#"))
            env = os.environ.copy()
            for name in [*values, "FLUXFEED_ENV"]:
                env.pop(name, None)
            command = ["docker", "compose", "--env-file", str(path), "--project-directory", str(ROOT / "live-platform"), "-f", str(ROOT / "live-platform/docker-compose.yml"), "-f", str(ROOT / "live-platform/docker-compose.integration.yml"), "config", "--format", "json"]
            result = subprocess.run(command, env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, "valid development configuration was rejected")
            services = json.loads(result.stdout)["services"]
            api = services["fluxfeed-api"]["environment"]
            worker = services["fluxfeed-worker"]["environment"]
            self.assertEqual(api["FLUXFEED_ENV"], "development")
            for name in ["FLUXFEED_JWT_SECRET", "FLUXFEED_INTERNAL_TOKEN", "FLUXFEED_DATABASE_PASSWORD", "FLUXFEED_REDIS_PASSWORD", "ADMIN_PW"]:
                self.assertEqual(api[name], values[name])
                self.assertEqual(worker[name], values[name])
            self.assertEqual(services["fluxfeed-mysql"]["environment"]["MYSQL_PASSWORD"], api["FLUXFEED_DATABASE_PASSWORD"])
            self.assertEqual(services["fluxfeed-mysql"]["environment"]["MYSQL_ROOT_PASSWORD"], values["FLUXFEED_MYSQL_ROOT_PASSWORD"])
            self.assertEqual(services["fluxfeed-redis"]["environment"]["REDIS_PASSWORD"], api["FLUXFEED_REDIS_PASSWORD"])
            env["FLUXFEED_ENV"] = "production"
            result = subprocess.run(command, env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0)
            self.assertEqual(json.loads(result.stdout)["services"]["fluxfeed-api"]["environment"]["FLUXFEED_ENV"], "production")
            path.write_text("")
            result = subprocess.run(command, env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0, "missing secrets unexpectedly accepted")
            self.assertTrue(all(value not in result.stderr for name, value in values.items() if name != "ADMIN"))

    @unittest.skipUnless(shutil.which("docker"), "Docker Compose CLI unavailable")
    def test_standalone_can_disable_bootstrap_and_preserves_production_mode(self):
        if subprocess.run(["docker", "compose", "version"], capture_output=True).returncode:
            self.skipTest("Docker Compose plugin unavailable")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "standalone.env"
            # Only interpolation is tested; these are template placeholders, never live credentials.
            lines = (ROOT / "FluxFeed/.env.example").read_text().splitlines()
            path.write_text("\n".join(line for line in lines if not line.startswith(("ADMIN=", "ADMIN_PW="))))
            env = os.environ.copy()
            env.pop("ADMIN", None)
            env.pop("ADMIN_PW", None)
            env["FLUXFEED_ENV"] = "production"
            command = ["docker", "compose", "--env-file", str(path), "-f", str(ROOT / "FluxFeed/apps/docker-compose.yml"), "config", "--format", "json"]
            result = subprocess.run(command, env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, "standalone configuration was rejected")
            services = json.loads(result.stdout)["services"]
            self.assertEqual(services["api"]["environment"]["ADMIN"], "")
            self.assertEqual(services["api"]["environment"]["ADMIN_PW"], "")
            for name in ["api", "worker"]:
                self.assertEqual(services[name]["environment"]["FLUXFEED_ENV"], "production")


if __name__ == "__main__":
    unittest.main()
