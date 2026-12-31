#!/usr/bin/env python3
"""Fast safety tests for the Bash runner; fake executables, no hotel or cgroup."""
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import unittest

RUNNER = Path(__file__).with_name("capacity.sh").resolve()

SERVER = """#!/usr/bin/env python3
import os, pathlib, socket, time
assert 'HMS_PAYSTACK_SECRET' not in os.environ
pathlib.Path('cloud').mkdir()
with socket.socket() as s:
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(('127.0.0.1', 8090))
    s.listen()
    while True:
        conn, _ = s.accept()
        conn.close()
"""
REPORT = "echo '| Request | Count | Median | 95% | 99% | Slowest |'\n"

class CapacitySafety(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="capacity test ")
        self.work = Path(self.temp.name)
        self.write("hms", SERVER)
        self.write("hmsload", "#!/bin/bash\n" + REPORT)
        self.env = dict(os.environ, REAL="1", LIGHT="0", IDLE="0", CORES="1",
                        ROOMS="1", DUR="1s", MEMMAX="", HMS_PAYSTACK_SECRET="must-not-leak")

    def tearDown(self):
        self.temp.cleanup()

    def write(self, name, data):
        file = self.work / name
        file.write_text(data)
        file.chmod(0o700)

    def run_capacity(self):
        return subprocess.run(["bash", str(RUNNER), str(self.work)],
                              env=self.env, text=True, capture_output=True, timeout=80)

    def test_existing_data_is_never_deleted(self):
        (self.work / "cloud").mkdir()
        marker = self.work / "cloud" / "keep"
        marker.write_text("important")
        run = self.run_capacity()
        self.assertNotEqual(run.returncode, 0)
        self.assertEqual(marker.read_text(), "important")
        self.assertIn("already exists", run.stderr)

    def test_existing_listener_refused(self):
        with socket.socket() as sock:
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            sock.bind(("127.0.0.1", 8090))
            sock.listen()
            run = self.run_capacity()
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("must be free", run.stderr)

    def test_normal_run_uses_clean_environment(self):
        run = self.run_capacity()
        self.assertEqual(run.returncode, 0, run.stdout + run.stderr)
        self.assertIn("Review the reported errors", (self.work / "res/summary.md").read_text())

    def test_missing_report_fails(self):
        self.write("hmsload", "#!/bin/bash\nexit 0\n")
        run = self.run_capacity()
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("Missing final measurement table", (self.work / "res/summary.md").read_text())

    def test_load_failure_is_retained(self):
        self.write("hmsload", "#!/bin/bash\necho failure\nexit 7\n")
        run = self.run_capacity()
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("failure", (self.work / "res/run.txt").read_text())

    def test_dead_platform_is_not_success(self):
        self.write("hmsload", "#!/bin/bash\nwhile [[ $# != 0 && $1 != -pid ]]; do shift; done\nkill -TERM \"$2\"\nsleep .2\n" + REPORT)
        run = self.run_capacity()
        self.assertNotEqual(run.returncode, 0, run.stdout + run.stderr)
        self.assertIn("platform stopped", (self.work / "res/summary.md").read_text())

    def test_invalid_memory_value_refused(self):
        self.env["MEMMAX"] = "garbage"
        run = self.run_capacity()
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("invalid MEMMAX", run.stderr)

if __name__ == "__main__":
    unittest.main()
