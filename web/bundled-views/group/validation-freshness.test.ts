import { expect, it } from "vitest";
import { checkedPhrase } from "./validation-freshness.tsx";

it("says when validation last finished", () => {
  const now = Date.UTC(2026, 10, 4, 18);

  expect(checkedPhrase(new Date(now), now)).toBe("just now");
  expect(checkedPhrase(new Date(now - 5 * 60_000), now)).toBe("5 minutes ago");
  expect(checkedPhrase(new Date(now - 2 * 3_600_000), now)).toBe("2 hours ago");
});
