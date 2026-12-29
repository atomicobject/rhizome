import { test, type Page } from "@playwright/test";

import { content, leaf } from "./kb";

// The Knowledge Base experience across AO KB shapes: playwright.ao-kb.config.ts runs these tests on
// the booking fixture (one product, a full product model) and on the product fixture (an account
// with product alpha selected, holding only features). What differs by fixture is in FIXTURES; a kind
// a KB lacks leaves its sections out, with no error in the browser.

type Fixture = {
  /** The KB's title: its map of content, else the vault's folder. */
  title: string;
  /** The links from Knowledge to the full lists. */
  holds: string[];
  /** Home's row for Knowledge. */
  knowledge: string;
  /** Product filter choices; none when every claim belongs to one product. */
  products: string[];
  claim: { path: string; headline: string };
  concept: { path: string; title: string };
  source: { path: string; title: string };
  artifact: { path: string; title: string };
  /** A feature, opened from its kind's list, and the claims its supported_by resolves to. */
  feature: {
    list: string;
    /** The list's rows: its own type's records, one origin at a time. */
    rows: string[];
    title: string;
    key: string;
    claims: string[];
    unresolved: string[];
  };
  /** System's tabs in the page's header: Map and Overview, then one per lens the model fills. */
  systemTabs: string[];
};

const FIXTURES = {
  booking: {
    title: "booking",
    holds: ["All 22 claims", "All 9 sources"],
    knowledge: "7 topics, 9 sources",
    products: [],
    claim: {
      path: "assertions/clinic-patient-books-own-slot.md",
      headline: "Patients book their own slots",
    },
    concept: { path: "concepts/self-service.md", title: "Self Service" },
    source: { path: "sources/clinic-operations-sync.md", title: "Clinic operations sync" },
    artifact: { path: "artifacts/booking-prd.md", title: "Booking product brief" },
    feature: {
      list: "/notes/aokb-model-feature-single",
      rows: ["Book an appointment", "Cancel an appointment"],
      title: "Book an appointment",
      key: "FEAT-book",
      claims: ["Patients book their own slots", "Patients book their own slots"],
      unresolved: ["a-missing"],
    },
    systemTabs: ["Map", "Overview", "People & screens 5"],
  },
  product: {
    title: "Account",
    holds: ["All 8 claims", "The source"],
    knowledge: "1 topic, 1 source, 8 claims in no topic",
    products: ["All products", "Alpha", "Beta"],
    claim: { path: "assertions/shared.md", headline: "Synthetic shared.md" },
    concept: { path: "concepts/alpha/record.md", title: "Synthetic alpha" },
    source: { path: "sources/alpha/record.md", title: "Synthetic alpha" },
    artifact: { path: "artifacts/01_define/alpha/record.md", title: "Synthetic alpha" },
    feature: {
      list: "/notes/aokb-model-feature-product",
      // The account's own features are on the account origin's page.
      rows: ["Alpha feature"],
      title: "Alpha feature",
      key: "FEAT-collision",
      // Exact AO ids and selected file stems resolve; a repeated stem, another product's claim,
      // and path or case variants do not.
      claims: [
        "Synthetic shared.md",
        "Synthetic alpha/claim.md",
        "Synthetic alpha/collision.md",
        "Synthetic alpha/claim.md",
        "Synthetic alpha/collision.md",
        "Synthetic untagged.md",
      ],
      unresolved: [
        "a-missing",
        "a-ambiguous",
        "selected",
        "beta-only",
        "claim.md",
        "assertions/shared",
        "Shared",
      ],
    },
    systemTabs: ["Map", "Overview"],
  },
} satisfies Record<string, Fixture>;

export const AREAS = [
  {
    name: "Knowledge",
    view: "overview",
    tabs: ["Topics", "Map", "Holdings by topic", "Sources by date"],
  },
  { name: "Decisions", view: "decisions", tabs: ["Tensions & conflicts", "Open questions"] },
  { name: "System", view: "system", tabs: ["Map", "Overview"] },
  {
    name: "Definition & delivery",
    view: "delivery",
    tabs: ["Scope & horizons", "Readiness", "Deliverables", "Briefings"],
  },
  { name: "Curation", view: "review", tabs: ["Inbox", "Check first", "Gaps & drift"] },
] as const;

// The project names its fixture: booking or product.
export const fixture = () =>
  test.info().project.name === "product" ? FIXTURES.product : FIXTURES.booking;

export const rail = (page: Page) => page.getByRole("complementary", { name: "Notes navigation" });

export const panel = (page: Page) =>
  rail(page).locator("iframe.panel-frame[data-shown]").contentFrame();

export const h1 = (page: Page, name: string) =>
  content(page).getByRole("heading", { name, exact: true, level: 1 });

/** Opens the record beside a list on its own page. */
export const openLeaf = (page: Page) =>
  leaf(page).getByRole("link", { name: "Open", exact: true }).click();
