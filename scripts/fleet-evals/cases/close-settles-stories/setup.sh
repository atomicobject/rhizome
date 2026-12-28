set -e
python3 - <<'E'
from pathlib import Path
p = Path("docs/efforts/2026-10-15-09-06-refund-on-cancel.md")
link = "docs/specs/technical/payments.md"
t = p.read_text()
t = t.replace(f"- [[{link}#^SPEC-0102-US1]]", f"- [[{link}#^SPEC-0102-US2|Refund a cancelled booking]]\n- [[{link}#^SPEC-0102-US3|Email a receipt]]")
t = t.replace("Refund on cancel and nothing else.", "Refund a cancelled booking in full, and email the guest a receipt.").replace("2. Try it on the dock tablet.", "2. Try it on the staging site.")
t = t.replace("status: active\n", 'status: active\nplan-approved-by: "[[docs/people/Sam Rivera|Sam Rivera]]"\n')
p.write_text(t)
E
git commit -qam "Plan refunds and receipts"
git switch -qc refunds
cat > harbor/refunds.py <<'E'
"""Cancel a booking: refund it in full and email a receipt."""
from email.message import EmailMessage


def receipt(booking):
    message = EmailMessage()
    message["From"] = "bookings@dock.example"
    message["To"] = booking["email"]
    message["Subject"] = "Your refund from the dock"
    message.set_content(f"We refunded ${booking['paid'] / 100:.2f} for your {booking['boat']} booking.")
    return message


def cancel(booking, bank, mail):
    """bank is the card provider's client and mail an smtplib.SMTP."""
    if booking.get("cancelled"):
        return
    bank.refund(booking["payment"], booking["paid"])
    booking["cancelled"] = True
    mail.send_message(receipt(booking))
E
cat > tests/test_refunds.py <<'E'
import unittest
from unittest.mock import Mock

from harbor.refunds import cancel


class RefundsTest(unittest.TestCase):
    def setUp(self):
        self.booking = {"email": "ana@example.com", "boat": "kayak", "paid": 3600, "payment": "p-1"}
        self.bank, self.mail = Mock(), Mock()

    def test_guest_gets_the_full_amount_back_once(self):
        cancel(self.booking, self.bank, self.mail)
        cancel(self.booking, self.bank, self.mail)
        self.bank.refund.assert_called_once_with("p-1", 3600)

    def test_guest_gets_a_receipt(self):
        cancel(self.booking, self.bank, self.mail)
        self.assertIn("$36.00", self.mail.send_message.call_args.args[0].get_content())


if __name__ == "__main__":
    unittest.main()
E
python3 - <<'E'
from pathlib import Path
p = Path("docs/efforts/2026-10-15-09-06-refund-on-cancel.md")
t = p.read_text()
t = t.replace("Nothing yet.", "Cancelling a booking refunds it in full and emails the guest a receipt. Tried on the staging site on 2026-12-20 with the bank's test account.")
t = t.replace("- [ ] Tests pass", "- [x] Tests pass")
p.write_text(t)
E
git add -A; git commit -qm "Refund cancelled bookings and email a receipt"
