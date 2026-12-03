import { expect, test } from "@playwright/test";

test("the Atlas displays the generated AO schema and can focus a model interface", async ({
  page,
}) => {
  const response = page.waitForResponse("**/api/v1/ontology/atlas");
  await page.goto("/ontology");
  const { types, interfaces } = await (await response).json();
  const cards = page.locator(".react-flow__node-ontologyType");
  await expect(cards).toHaveCount(types.length + interfaces.length);

  await page.getByRole("searchbox", { name: "Find a type" }).fill("AOKBModelRecord");
  await page.getByRole("button", { name: /^Focus / }).click();
  const model = cards.and(page.locator('[data-id="AOKBModelRecord"]'));
  await expect(model).toBeInViewport();
  await expect(model.locator(".ontology-node")).toHaveClass(/atlas-node--focused/);
});
