import base64
import sys
import unittest
from unittest.mock import Mock, patch

from driver import Connector, Revision, check_transport, checked_transfer_delta
from mailbox_transport import MailboxMetrics
from trials import Probe


class ConnectorTests(unittest.TestCase):
    def setUp(self):
        self.emit = Mock()
        self.connector = Connector("run", Mock(), Mock(), self.emit)
        self.key = Mock()
        self.key.wrap.return_value = b"opaque"
        self.mail = Mock()
        self.mail.metrics = MailboxMetrics()
        self.mail.exchange.return_value = {"answer": "ciphertext"}
        self.rev = Revision(
            "a",
            "r",
            b"test-only-key",
            b"sealed",
            [Probe("example-query", b"example-note")],
        )
        self.connector.targets["a"] = self.rev, self.mail, {}, self.key
        self.session = Mock()
        self.attest = Mock()
        mocks = {"attest": self.attest, "protocol": Mock(Session=self.session)}
        mods = patch.dict(sys.modules, mocks)
        mods.start()
        self.addCleanup(mods.stop)

    def test_wrong_document_never_reaches_key(self):
        def start(exchange, verify, wrap, ciphertext, authorize):
            verify(b"nonce", b"doc", b"pub")
            wrap(b"other", None)

        self.session.return_value.start.side_effect = start
        with self.assertRaises(PermissionError):
            self.connector("a", 1, Mock())
        self.key.wrap.assert_not_called()

    def test_release_cannot_precede_challenge(self):
        def start(exchange, verify, wrap, ciphertext, authorize):
            verify(b"nonce", b"doc", b"pub")
            wrap(b"doc", None)

        self.session.return_value.start.side_effect = start
        with self.assertRaises(PermissionError):
            self.connector("a", 1, Mock())
        self.key.wrap.assert_not_called()

    def test_replay_after_new_generation(self):
        def start(exchange, verify, wrap, ciphertext, authorize):
            verify(b"nonce", b"doc", b"pub")
            exchange({"challenge": "sealed"})
            self.mail.metrics = MailboxMetrics(substituted_refs=1, substituted_bytes=6)
            wrap(b"doc", b"secret")
            wrap(b"doc", None)

        self.session.return_value.start.side_effect = start
        self.connector("a", 1, Mock())
        with self.assertRaises(PermissionError):
            self.connector("a", 2, Mock())
        self.assertEqual(self.key.wrap.call_count, 2)

    def test_revocation_while_waiting_for_kms(self):
        def start(exchange, verify, wrap, ciphertext, authorize):
            verify(b"nonce", b"doc", b"pub")
            exchange({"key": wrap(b"doc", b"secret").decode()})

        self.session.return_value.start.side_effect = start
        check = Mock(side_effect=[None, None, PermissionError()])
        with self.assertRaises(PermissionError):
            self.connector("a", 1, check)
        self.key.wrap.assert_called_once()
        self.mail.exchange.assert_not_called()

    def test_reference_counts_invalidate_cold_upload_and_warm_refetch(self):
        baseline = MailboxMetrics()
        after = MailboxMetrics(
            substituted_refs=1, substituted_bytes=11, relay_guest_ms=5
        )
        self.assertEqual(checked_transfer_delta(baseline, after, 11)["relay_guest_ms"], 5)
        with self.assertRaises(RuntimeError):
            checked_transfer_delta(baseline, baseline, 11)
        with self.assertRaises(RuntimeError):
            checked_transfer_delta(baseline, after, 0)

    def test_transport_leak(self):
        for leaked in ("secret", base64.b64encode(b"secret").decode()):
            with self.assertRaises(RuntimeError):
                check_transport({"msg": leaked}, [b"secret"])
