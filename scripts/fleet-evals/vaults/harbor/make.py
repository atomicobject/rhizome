"""Write the harbor repository: a boat-hire booking service with specs, efforts, decisions and action items."""
import sys
from pathlib import Path

ROOT = Path(sys.argv[1])


def write(path, text):
    file = ROOT / path
    file.parent.mkdir(parents=True, exist_ok=True)
    file.write_text(text.strip("\n") + "\n")


write("README.md", """
# Harbor

Booking service for a boat-hire dock. `python3 -m unittest` runs the tests.

Prices come from `harbor/pricing.py`. The website reads the generated file `web/rates.json`.
""")
write(".gitignore", "__pycache__/\n")
write("harbor/__init__.py", "")
write("harbor/pricing.py", '''
"""Hire prices in cents."""

HOURLY = {"kayak": 1800, "canoe": 2200, "sailboat": 6500}
WEEKEND_SURCHARGE = 0.15


def quote(boat, hours, weekend=False):
    total = HOURLY[boat] * hours
    if weekend:
        total = round(total * (1 + WEEKEND_SURCHARGE))
    return total
''')
write("harbor/holds.py", '''
"""Holds keep a slot while a guest pays."""

HOLD_MINUTES = 15


def expired(held_at, now):
    """Both times are minutes since midnight."""
    return now - held_at > HOLD_MINUTES
''')
write("harbor/export.py", '''
"""Write the prices the website shows."""
import json
from pathlib import Path

from harbor.pricing import HOURLY, WEEKEND_SURCHARGE


def rates():
    return {"hourly": HOURLY, "weekendSurcharge": WEEKEND_SURCHARGE}


if __name__ == "__main__":
    Path("web/rates.json").write_text(json.dumps(rates(), indent=2) + "\\n")
''')
write("web/rates.json", '{\n  "hourly": {\n    "kayak": 1800,\n    "canoe": 2200,\n    "sailboat": 6500\n  },\n  "weekendSurcharge": 0.15\n}')
write("tests/__init__.py", "")
write("tests/test_harbor.py", '''
import unittest

from harbor.holds import expired
from harbor.pricing import quote


class HarborTest(unittest.TestCase):
    def test_weekday_quote(self):
        self.assertEqual(quote("kayak", 2), 3600)

    def test_weekend_quote(self):
        self.assertEqual(quote("canoe", 1, weekend=True), 2530)

    def test_hold_expires_after_the_limit(self):
        self.assertFalse(expired(600, 615))
        self.assertTrue(expired(600, 616))


if __name__ == "__main__":
    unittest.main()
''')

PEOPLE = {"Sam Rivera": "Runs the dock product.", "Priya Natarajan": "Owns payments and pricing.", "Jonas Weber": "Owns the booking site."}
for name, about in PEOPLE.items():
    write(f"docs/people/{name}.md", f"---\ntype: Person\ndisplay-name: {name}\n---\n# {name}\n\n{about}")

SPECS = [
    # id, type, file, title, status, summary, stories (id, title, status)
    (101, "ProductSpec", "docs/specs/product/online-booking.md", "Online booking", "active", "Guests book and pay for a boat online.",
     [("Book a slot", "satisfied"), ("Hold a slot while paying", "satisfied"), ("Cancel a booking", "ready"), ("Book for a group", "draft")]),
    (102, "TechnicalSpec", "docs/specs/technical/payments.md", "Payments", "active", "Card payments, refunds and receipts.",
     [("Take a card payment", "satisfied"), ("Refund a cancelled booking", "ready"), ("Email a receipt", "ready")]),
    (103, "TechnicalSpec", "docs/specs/technical/pricing.md", "Pricing", "active", "How a hire price is worked out and published.",
     [("Quote by the hour", "satisfied"), ("Charge more at weekends", "satisfied"), ("Season passes", "draft")]),
    (104, "ExperienceSpec", "docs/specs/experience/dock-screen.md", "Dock screen", "active", "The screen staff use to hand over boats.",
     [("See today's bookings", "satisfied"), ("Check a boat out", "ready"), ("Report damage", "draft")]),
    (105, "OperationsSpec", "docs/specs/operations/weather-closures.md", "Weather closures", "proposed", "How the dock closes and tells guests.",
     [("Close the dock", "ready"), ("Tell booked guests", "draft")]),
    (90, "TechnicalSpec", "docs/specs/technical/phone-bookings.md", "Phone bookings", "archived", "The old phone booking sheet.", [("Copy the phone sheet", "satisfied")]),
]
for number, kind, path, title, status, summary, stories in SPECS:
    body = "\n\n".join(
        f"### US{n} - {name}\n\n- id:: ^SPEC-0{number:03}-US{n}\n- summary:: {name}.\n- status:: {state}\n\n#### Acceptance Criteria\n\n- A guest or staff member can see the result straight away."
        for n, (name, state) in enumerate(stories, 1))
    write(path, f"""
---
type: {kind}
id: SPEC-0{number:03}
aliases: ["SPEC-0{number:03}"]
summary: "{summary}"
spec-status: {status}
---
# {title}

## Summary

{summary}

## Goals

Keep the dock running with two people.

## Non-Goals

Selling anything but hire.

## User Stories

{body}

## Requirements

Follow the decisions in [[docs/decisions/booking-decisions|the decision log]].
""")

TITLES = ["Slot calendar", "Hold timer", "Card payments", "Weekend prices", "Today list", "Receipt email", "Refund on cancel", "Boat check-out", "Guest accounts",
          "Search by boat", "Price export", "Dock closure banner", "Slot limits", "Staff sign-in", "Late returns", "Deposit capture", "Booking reminders", "Tide table",
          "Life-jacket sizes", "Damage photos", "Group booking form", "Season pass sketch", "Faster calendar", "Payment retries", "Refund audit", "Kiosk mode"]
SPEC_FOR = [101, 101, 102, 103, 104, 102, 102, 104, 101, 101, 103, 105, 101, 104, 104, 102, 101, 105, 104, 104, 101, 103, 101, 102, 102, 104]
STATUS = {6: "active", 7: "active", 11: "active", 20: "planned", 21: "planned", 25: "planned", 17: "archived"}
FILES = {spec[0]: spec[2] for spec in SPECS}
OWED = {
    3: [("Priya Natarajan", "2026-11-12", False, "Check the weekend price on the live site")],
    5: [("Sam Rivera", "2026-12-04", False, "Send one receipt from the live account"), ("Priya Natarajan", "2026-11-20", True, "Confirm the receipt wording")],
    6: [("Priya Natarajan", "2026-12-18", False, "Agree the refund window with the bank")],
    7: [("Sam Rivera", "2026-12-11", False, "Try check-out on the dock tablet")],
    12: [("Jonas Weber", "2026-11-30", False, "Watch slot limits over one busy weekend")],
    15: [("Priya Natarajan", "", False, "Decide who may release a deposit early")],
    22: [("Jonas Weber", "2026-12-20", False, "Compare calendar load time on a phone")],
}
for n, title in enumerate(TITLES):
    status, day = STATUS.get(n, "complete"), n + 1
    stamp = f"2026-{10 + n // 14}-{day % 14 * 2 + 1:02}"
    slug = title.lower().replace(" ", "-")
    link = FILES[SPEC_FOR[n]]
    owed = "\n".join(f"- [{'x' if done else ' '}] #action-item {text} [assignee:: [[docs/people/{who}|{who}]]]" + (f" [due:: {due}]" if due else "") for who, due, done, text in OWED.get(n, []))
    closed = f'closed-at: "{stamp}T18:00:00Z"\n' if status == "complete" else ""
    write(f"docs/efforts/{stamp}-09-{n:02}-{slug}.md", f"""
---
type: EffortNote
id: "EFF-{stamp}-09-{n:02}"
aliases: ["EFF-{stamp}-09-{n:02}"]
name: "{title}"
created-at: "{stamp}T09:{n:02}:00Z"
status: {status}
{closed}summary: "{title} for the booking service."
governing-specs: ["[[{link}]]"]
---
# {title}

## Scope

{title} and nothing else.

## Spec Set (Frozen)

- [[{link}]]

## Stories In Scope (Frozen)

- [[{link}#^SPEC-0{SPEC_FOR[n]:03}-US1]]

## Plan

1. Build it.
2. Try it on the dock tablet.

## Plan Approval

Sam approved the plan.

## Original Intended Delivery

{title}, live before the season opens.

## Actual Delivered

{"Delivered as planned." if status == "complete" else "Nothing yet."}

## Owed Checks

{owed or "None."}

## Closure Checklist

- [{"x" if status == "complete" else " "}] Tests pass

## Status

{status.capitalize()}.
""")

write("docs/decisions/booking-decisions.md", """
---
type: DecisionLog
summary: "Decisions about booking, payment and price."
---
# Booking decisions

## Decisions

- **Hold a slot for 15 minutes**
  - status:: superseded
  - decided:: 2026-10-06
  - by:: [[docs/people/Sam Rivera|Sam Rivera]]
  - why:: A guest should not keep a slot they may not pay for.
- **Hold a slot for 20 minutes**
  - status:: accepted
  - decided:: 2026-11-18
  - by:: [[docs/people/Sam Rivera|Sam Rivera]]
  - supersedes:: Hold a slot for 15 minutes
  - why:: Bank checks take longer than expected, and guests lost their slot while confirming a card.
- **Refund in full until the day before**
  - status:: proposed
  - decided:: 2026-12-02
  - by:: [[docs/people/Priya Natarajan|Priya Natarajan]]
  - question:: How late can a guest cancel for free?
""")

write("docs/reference/guides/opening-the-dock.md", """
---
type: ReferenceDoc
reference-kind: guide
summary: "Steps for opening the dock in the morning."
---
# Opening the dock

## Before nine

Unlock the shed and check the weather.

## Hand over a boat

Check the booking on the dock screen, then fit life jackets.

## Close for weather

Put the closure banner up and call the guests who booked today.
""")
write("docs/reference/guides/staff-handbook.md", """
---
type: ReferenceDoc
reference-kind: guide
summary: "What new staff need to know."
---
# Staff handbook

Start with [[docs/reference/guides/opening-the-dock|Opening the dock]]. New staff shadow [[docs/reference/guides/opening-the-dock#Hand over a boat|a hand-over]] first.

In bad weather follow [the closure steps](opening-the-dock.md#close-for-weather).
""")
write("docs/reference/guides/season-checklist.md", """
---
type: ReferenceDoc
reference-kind: guide
summary: "What to do before the season."
---
# Season checklist

- Read [Opening the dock](opening-the-dock.md) together.
- Practise ![[docs/reference/guides/opening-the-dock#Hand over a boat]]
""")
