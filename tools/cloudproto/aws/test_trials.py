import unittest
from unittest.mock import Mock, patch

from fleet import Fleet
from trials import Probe, Trials


class TrialsTest(unittest.TestCase):
    def setUp(self):
        self.data = {
            v: [
                Probe(str(i), f"{v} {i} synthetic revision topic note".encode())
                for i in range(16)
            ]
            for v in ("a", "b")
        }
        self.active = set()
        self.minimum = 0
        self.backend = Mock()
        self.backend.start.side_effect = lambda v: self.active.add(v) or v
        self.backend.stop.side_effect = self.active.discard
        self.backend.lose.side_effect = self.active.discard
        self.backend.hosts.side_effect = lambda: list(
            range(max(self.minimum, len(self.active)))
        )
        self.backend.floor.side_effect = lambda count: setattr(self, "minimum", count)
        self.backend.healthy.side_effect = self.active.__contains__
        self.identity = Mock()

        def authorize(user, vault, op):
            if vault == "b" and user == "u2":
                raise PermissionError

        self.identity.authorize.side_effect = authorize
        self.wrong = False

        def connect(vault, generation, auth):
            reader = Mock()

            def request(user, op, value, authorize):
                authorize()
                if op == "search":
                    return [f"{generation}-{value}"] if value.isdigit() else ["0", "1"]
                return (
                    b"wrong"
                    if self.wrong
                    else self.data[vault][int(value.split("-")[-1])].body
                )

            reader.request.side_effect = request
            return reader

        self.emit = Mock()
        fleet = Fleet(self.backend, self.identity, self.data, connect)
        self.trials = Trials(fleet, self.data, self.emit, lambda: None)

    def test_states_and_correctness(self):
        self.trials.isolation()
        self.trials.scaling(True)
        self.trials.cold("a", 0)
        self.trials.cold("a", 1)
        self.trials.warm("a", 4, 12)
        events = [c.args[0] for c in self.emit.call_args_list]
        self.assertEqual(events.count("cold"), 6)
        self.assertEqual(events.count("warm"), 2)
        self.assertIn("recovery", events)
        self.assertIn("driver_revocation", events)

    def test_managed_task_loss_restarts_reader_after_scale_in(self):
        self.trials.scaling(False)
        self.backend.lose.assert_not_called()
        events = self.emit.call_args_list
        recovery = next(
            i for i, call in enumerate(events) if call.args[0] == "recovery"
        )
        self.assertEqual(events[recovery - 1].kwargs["hosts"], 1)
        self.assertEqual(events[recovery].kwargs["loss"], "task")
        self.assertGreaterEqual(events[recovery].kwargs["recovery_ms"], 0)

    def test_wrong_answer_invalidates_run(self):
        self.wrong = True
        with self.assertRaisesRegex(RuntimeError, "wrong note"):
            self.trials.cold("a", 0)
        self.assertNotIn("cold", [c.args[0] for c in self.emit.call_args_list])

    def test_must_observe_ready_reservation_and_physical_zero(self):
        self.backend.floor.side_effect = None
        self.backend.floor.return_value = ["reserved"]
        self.backend.hosts.side_effect = [["host"], ["host"], [], []]
        self.backend.healthy.side_effect = [False, True]
        self.trials.host_count = Mock(side_effect=[1, 1, 1, 0])
        with patch("trials.time.sleep") as wait:
            self.trials.set_floor(1)
            self.backend.floor.return_value = []
            self.trials.set_floor(0)
        self.assertEqual(wait.call_count, 2)
