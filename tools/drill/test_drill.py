#!/usr/bin/env python3
"""Unit tests for the drill's acknowledgement and failure gates."""
import threading
import time
import unittest
import urllib.error
from drill import interrupted_bookings, check_saved


class FakeDesk:
    def __init__(self, error=None):
        self.stopped = threading.Event()
        self.error = error

    def __call__(self, method, path, body=None):
        if method == "GET":
            return {"booking": {"total_kobo": 10}}
        if self.error:
            raise self.error
        if self.stopped.wait(.015):
            raise urllib.error.URLError("intentional transport loss")
        return {"ref": str(body["room_id"]), "total_kobo": 10}

    def cut(self):
        self.stopped.set()


class DrillSafety(unittest.TestCase):
    def perform(self, desk, target=10, count=100):
        saved = {}
        interrupted_bookings(desk, [(i, 0) for i in range(count)],
                             ["2026-12-30", "2026-12-31"], saved, target, timeout=1)
        return saved

    def test_acknowledgement_target_and_recovery(self):
        d = FakeDesk()
        saved = self.perform(d)
        self.assertGreaterEqual(len(saved), 10)
        self.assertTrue(d.stopped.is_set())
        check_saved(d, saved)

    def test_insufficient_acknowledgements_fail(self):
        with self.assertRaisesRegex(RuntimeError, "did not reach"):
            self.perform(FakeDesk(), count=2)

    def test_transport_errors_before_cut_fail(self):
        with self.assertRaisesRegex(RuntimeError, "transport error before"):
            self.perform(FakeDesk(urllib.error.URLError("unplanned")))

    def test_http_errors_fail(self):
        with self.assertRaisesRegex(RuntimeError, "unexpected HTTP status"):
            self.perform(FakeDesk(urllib.error.HTTPError("http://test", 500, "error", {}, None)))

    def test_duplicate_acknowledgement_fails(self):
        d = FakeDesk()
        with self.assertRaisesRegex(RuntimeError, "duplicate acknowledged"):
            interrupted_bookings(d, [(1, 0)] * 50, ["a", "b"], {}, 10, timeout=1)

    def test_wrong_recovered_amount_fails(self):
        with self.assertRaisesRegex(RuntimeError, "total changed"):
            check_saved(FakeDesk(), {"ref": 11})


if __name__ == "__main__":
    unittest.main()
