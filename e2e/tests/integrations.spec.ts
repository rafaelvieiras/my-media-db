import { expect, test } from "../fixtures";

// Legacy integrations screen (ADR-0062, ADR-0063): `/dashboard/integrations`
// now lists only the remaining in-process integrations (TheTVDB, AcoustID)
// under a legacy banner that links to the Plugins page. TMDB and fanart.tv
// credentials moved to their bundled plugins at `/dashboard/plugins/{id}`. The
// e2e server starts with the fake provider (MYMEDIADB_FAKE_PROVIDER=1,
// global-setup.ts) and WITHOUT any integration env vars, so the TVDB field
// starts with `origem:"nenhum"` (no caption, no Clear button).

test("legacy journey: configure and clear TheTVDB, then follow the legacy banner to Plugins", async ({
  page,
  request,
}) => {
  // The integration_config table is outside the library reset; make the
  // journey independent from any previous run sharing the database.
  const reset = await request.put("/api/v1/integrations/tvdb", {
    data: { valores: { api_key: null } },
  });
  expect(reset.ok()).toBeTruthy();

  await page.goto("/dashboard/integrations");
  await expect(page).toHaveURL(/\/dashboard\/integrations$/);
  await expect(
    page.getByRole("heading", { level: 1, name: "Integrations" }),
  ).toBeVisible();

  // Legacy banner + link to the Plugins page (TMDB is no longer listed here).
  const banner = page.getByTestId("legacy-integrations-banner");
  await expect(banner).toBeVisible();
  await expect(banner.getByText("Integrations are legacy")).toBeVisible();
  const goToPlugins = banner.getByRole("link", { name: "Go to Plugins" });
  await expect(goToPlugins).toHaveAttribute("href", "/dashboard/plugins");
  await expect(
    page.locator('a[href="/dashboard/integrations/tmdb"]'),
  ).toHaveCount(0);
  await expect(
    page.locator('a[href="/dashboard/integrations/fanarttv"]'),
  ).toHaveCount(0);
  await expect(
    page.locator('a[href="/dashboard/integrations/acoustid"]'),
  ).toBeVisible();

  // TheTVDB card starts unconfigured.
  const tvdbCard = page.locator('a[href="/dashboard/integrations/tvdb"]');
  await expect(tvdbCard).toBeVisible();
  await expect(tvdbCard.getByText("Not configured")).toBeVisible();

  await tvdbCard.click();
  await expect(page).toHaveURL(/\/dashboard\/integrations\/tvdb$/);
  await expect(
    page.getByRole("heading", { level: 1, name: "TheTVDB" }),
  ).toBeVisible();

  // Single secret field of the TheTVDB descriptor.
  const apiKey = page.getByLabel("API Key (projeto)", { exact: true });
  await expect(apiKey).toBeVisible();
  await expect(apiKey).toHaveAttribute("type", "password");
  await expect(apiKey).toHaveValue("");
  await expect(page.getByText(/^Set (?:in the panel|by )/)).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Clear" })).toHaveCount(0);

  // Secret field: never pre-filled, show/hide toggle works.
  await page
    .getByRole("button", { name: "Show API Key (projeto)" })
    .click();
  await expect(apiKey).toHaveAttribute("type", "text");
  await page
    .getByRole("button", { name: "Hide API Key (projeto)" })
    .click();
  await expect(apiKey).toHaveAttribute("type", "password");

  // Save applies live (no restart) and the secret field comes back empty with
  // the database source caption + Clear button.
  await apiKey.fill("tvdb-key-e2e");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(
    page.getByText("Saved. It applies on the next request, no restart needed."),
  ).toBeVisible();
  await expect(apiKey).toHaveValue("");
  await expect(page.getByText("Set in the panel.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Clear" })).toBeVisible();

  // Back to the list: the badge already reflects the saved key.
  await page.getByRole("link", { name: "Back to integrations" }).click();
  await expect(page).toHaveURL(/\/dashboard\/integrations$/);
  await expect(tvdbCard.getByText("Configured")).toBeVisible();

  // Clear sends null; the caption and Clear button disappear and the list
  // badge returns to "Not configured".
  await tvdbCard.click();
  await expect(page).toHaveURL(/\/dashboard\/integrations\/tvdb$/);
  await expect(apiKey).toHaveValue("");
  await page.getByRole("button", { name: "Clear" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(
    page.getByText("Saved. It applies on the next request, no restart needed."),
  ).toBeVisible();
  await expect(page.getByText(/^Set (?:in the panel|by )/)).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Clear" })).toHaveCount(0);
  await page.getByRole("link", { name: "Back to integrations" }).click();
  await expect(tvdbCard.getByText("Not configured")).toBeVisible();

  // The banner link leads to the Plugins page, and the legacy link there
  // leads back to this screen.
  await goToPlugins.click();
  await expect(page).toHaveURL(/\/dashboard\/plugins$/);
  await expect(
    page.getByRole("heading", { level: 1, name: "Plugins" }),
  ).toBeVisible();
  await page.getByRole("link", { name: "Legacy integrations" }).click();
  await expect(page).toHaveURL(/\/dashboard\/integrations$/);
  await expect(banner).toBeVisible();
});

test("unknown slug shows the error state", async ({ page }) => {
  await page.goto("/dashboard/integrations/nao-existe");
  await expect(page.getByText("Could not load the integration")).toBeVisible();
  await expect(page.getByText("integração desconhecida")).toBeVisible();
});

test("dashboard sidebar marks the Plugins link as active on the /dashboard/plugins route", async ({
  page,
}) => {
  await page.goto("/dashboard/plugins");
  const nav = page.getByRole("navigation", { name: "Administration" });
  await expect(nav.getByRole("link", { name: "Plugins" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  // Integrations left the sidebar: it is reached from the Plugins page.
  await expect(nav.getByRole("link", { name: "Integrations" })).toHaveCount(0);
});
