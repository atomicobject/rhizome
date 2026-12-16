import unittest
from concurrent.futures import ThreadPoolExecutor
from threading import Event
from unittest.mock import Mock

from fleet import Fleet, State


class FleetTests(unittest.TestCase):
    def setUp(self):
        self.backend = Mock()
        self.backend.start.side_effect = lambda v: "task-" + v
        self.identity = Mock()
        self.now = 0
        self.reader = Mock()
        self.reader.request.return_value = ["opaque"]
        self.connect = Mock(return_value=self.reader)
        self.pool = Fleet(
            self.backend,
            self.identity,
            ["a", "b"],
            self.connect,
            idle=5,
            clock=lambda: self.now,
        )

    def search(self, user="u1", vault="a"):
        return self.pool.request(user, vault, "search", "term")

    def test_cold_denial_and_stale_read_do_not_launch(self):
        self.identity.authorize.side_effect = PermissionError
        with self.assertRaises(PermissionError):
            self.search()
        self.identity.authorize.side_effect = None
        with self.assertRaises(LookupError):
            self.pool.request("u1", "a", "read", "id")
        self.backend.start.assert_not_called()

    def test_coalesces_and_expires(self):
        with ThreadPoolExecutor(4) as ex:
            self.assertEqual(
                list(ex.map(self.search, ["u1", "u2"] * 8)), [["opaque"]] * 16
            )
        self.backend.start.assert_called_once_with("a")
        self.pool.revoke("u1")
        with self.assertRaises(PermissionError):
            self.search()
        self.search("u2")
        self.now = 5
        self.pool.expire()
        self.pool.expire()
        self.backend.stop.assert_called_once_with("task-a")
        self.assertEqual(self.pool.leases["a"].state, State.ABSENT)

    def test_revoke_during_launch(self):
        def start(_):
            self.pool.revoke("u1")
            return "late"

        self.backend.start.side_effect = start
        with self.assertRaises(PermissionError):
            self.search()
        self.connect.assert_not_called()
        self.backend.stop.assert_called_once_with("late")

    def test_late_result_not_returned(self):
        entered, release = Event(), Event()

        def delayed(*args):
            entered.set()
            self.assertTrue(release.wait(3))
            return ["late"]

        self.reader.request.side_effect = delayed
        with ThreadPoolExecutor(2) as ex:
            result = ex.submit(self.search)
            self.assertTrue(entered.wait(3))
            self.pool.invalidate("a")
            self.pool.expire()
            release.set()
            with self.assertRaises(PermissionError):
                result.result()
        self.pool.expire()
        self.backend.stop.assert_called_once()
        self.search()
        self.assertEqual(self.backend.start.call_count, 2)

    def test_active_reader_checks_access_without_host_management_calls(self):
        self.search()
        self.identity.authorize.reset_mock()
        self.search("u2")
        self.identity.authorize.assert_called_with("u2", "a", "search")
        self.backend.healthy.assert_not_called()

    def test_host_lost_search_can_recover(self):
        self.search()
        self.now = 45
        self.backend.healthy.return_value = False
        self.search()
        self.assertEqual(self.connect.call_count, 2)
        self.assertGreater(
            self.connect.call_args_list[1].args[1],
            self.connect.call_args_list[0].args[1],
        )

    def test_stop_failure_fences_until_reconciled(self):
        self.search()
        self.backend.stop.side_effect = RuntimeError
        with self.assertRaises(RuntimeError):
            self.pool.drain("a")
        with self.assertRaises(PermissionError):
            self.search()
        self.backend.stop.side_effect = None
        self.pool.expire()
        self.search()
        self.assertEqual(self.backend.start.call_count, 2)

    def test_driver_deadline(self):
        self.reader.request.side_effect = lambda *args: setattr(self, "now", 400)
        with self.assertRaises(TimeoutError):
            self.search()

    def test_idle_readers_retired_automatically(self):
        retired = Event()
        self.backend.stop.side_effect = lambda _: retired.set()
        self.search()
        with self.pool.maintain(interval=0.01):
            self.now = 6
            self.assertTrue(retired.wait(2))
        self.backend.stop.assert_called_once()
