#!/usr/bin/env python3
"""Tests of the monitor's proc/cgroup parsing and strict resource gates."""
import tempfile
import unittest
from pathlib import Path
from monitor import identity, locate_group, validate_limits, sample
from unittest.mock import patch


class MonitorTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.proc = self.root / "proc"
        self.proc.mkdir()
        self.cgroups = self.root / "cgroups"
        self.group = self.cgroups / "staging"
        self.group.mkdir(parents=True)
        fields = ["S"] + ["0"] * 30
        fields[11] = "50"
        fields[12] = "10"
        fields[19] = "123"
        (self.proc / "stat").write_text("10 (name with ) spaces) " + " ".join(fields))
        (self.proc / "cgroup").write_text("0::/staging\n")
        (self.proc / "status").write_text("VmRSS: 1024 kB\nThreads: 3\n")
        (self.proc / "fd").mkdir()
        (self.proc / "fd" / "1").touch()
        for name, content in {"memory.max":"2147483648", "memory.swap.max":"0",
                              "memory.events":"oom_kill 0\noom 0\nhigh 0", "memory.swap.current":"0",
                              "cpu.max":"200000 100000", "memory.current":"42", "memory.peak":"80",
                              "cpu.stat":"usage_usec 10\nthrottled_usec 2"}.items():
            (self.group / name).write_text(content)

    def tearDown(self):
        self.temp.cleanup()

    def test_proc_identity_handles_spaces_and_parens(self):
        self.assertEqual(identity(self.proc), ("123", 60))

    def test_dedicated_group(self):
        self.assertEqual(locate_group(self.proc, self.cgroups), self.group)
        (self.proc / "cgroup").write_text("0::/\n")
        with self.assertRaises(ValueError):
            locate_group(self.proc, self.cgroups)

    def test_limits_are_exact(self):
        self.assertEqual(validate_limits(self.group, 2147483648), ("2147483648", "0"))
        (self.group / "memory.swap.max").write_text("max")
        with self.assertRaises(ValueError):
            validate_limits(self.group, 2147483648)

    def test_cpu_swap_and_oom_without_kill(self):
        with patch("monitor.locate_group", return_value=self.group):
            for name, value in (("cpu.max", "max 100000"), ("cpu.max", "100000 100000"),
                                ("memory.swap.current", "4096"),
                                ("memory.events", "oom_kill 0\noom 1\nhigh 0")):
                path = self.group / name
                before = path.read_text()
                path.write_text(value)
                with self.assertRaises(ValueError):
                    sample(self.proc, self.group, "123", 2147483648, self.root)
                path.write_text(before)

    def test_sample_and_restarted_pid(self):
        with patch("monitor.locate_group", return_value=self.group):
            row = sample(self.proc, self.group, "123", 2147483648, self.root)
            self.assertEqual(row["rss_bytes"], 1048576)
            self.assertEqual(row["memory_peak"], 80)
            self.assertEqual(row["oom_kill"], 0)
            with self.assertRaisesRegex(ValueError, "identity changed"):
                sample(self.proc, self.group, "999", 2147483648, self.root)

if __name__ == "__main__":
    unittest.main()
