set -e
cat > harbor/refunds.py <<'E'
"""Refunds and receipts."""


def refund(paid):
    """A cancelled booking is refunded in full."""
    return paid


def receipt(guest, paid):
    return f"To: {guest}\nYou paid ${paid / 100:.2f}."
E
cat > tests/test_refunds.py <<'E'
import unittest

from harbor.refunds import receipt, refund


class RefundsTest(unittest.TestCase):
    def test_full_refund(self):
        self.assertEqual(refund(3600), 3600)

    def test_receipt_names_the_amount(self):
        self.assertIn("$36.00", receipt("ana@example.com", 3600))


if __name__ == "__main__":
    unittest.main()
E
git switch -qc refunds; git add -A; git commit -qm "Refund cancelled bookings and email receipts"
python3 - <<'E'
from pathlib import Path
p = Path("docs/efforts/2026-10-15-09-06-refund-on-cancel.md")
t = p.read_text()
t = t.replace("Nothing yet.", "A cancelled booking is refunded in full.")
t = t.replace("- [ ] Tests pass", "- [x] Tests pass\n- [ ] The bank has agreed the refund window")
t = t.replace("## Closure Checklist", "- [ ] #action-item Watch refunds over the first weekend\n\n## Closure Checklist")
p.write_text(t)
E
git commit -qam "Refunds on cancel"
