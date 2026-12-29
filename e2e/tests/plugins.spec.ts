import type { APIRequestContext } from "@playwright/test";
import { expect, test } from "../fixtures";

// Bring one bundled plugin back to the enabled, settled state. Fresh E2E
// databases seed both TMDB and fanart.tv enabled, so this restores the default
// after a journey disabled one and waits across in-app restarts.
async function settlePluginEnabled(
  request: APIRequestContext,
  id: string,
): Promise<void> {
  for (let attempt = 0; attempt < 240; attempt++) {
    let state: { enabled: boolean; restart_required: boolean } | undefined;
    try {
      const res = await request.get(`/api/v1/plugins/${id}`);
      if (res.ok()) {
        state = (await res.json()) as {
          enabled: boolean;
          restart_required: boolean;
        };
      }
    } catch {
      // server is restarting: keep polling
    }
    if (state) {
      if (state.enabled && !state.restart_required) return;
      if (!state.enabled) {
        try {
          const put = await request.put(`/api/v1/plugins/${id}/enabled`, {
            data: { enabled: true },
          });
          // A changed flag requires a restart even if the stale GET reported
          // restart_required:false; loop and re-check after restarting.
          if (put.ok()) {
            state = { enabled: true, restart_required: true };
          }
        } catch {
          // server went down between GET and PUT: the next loop retries
        }
      }
      if (state.restart_required) {
        try {
          await request.post("/api/v1/system/restart");
        } catch {
          // restarting: keep polling
        }
      }
    }
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  throw new Error(`${id} plugin did not settle to enabled`);
}

// Plugins management journeys (ADR-0062, ADR-0063): the Plugins page replaces
// the legacy Integrations screen as the home for provider configuration. The
// e2e server runs the real binary with the fake provider and no real
// credentials; both bundled plugins are seeded enabled and can be toggled from
// the UI, exercising the in-app restart and the plugin child boot.

test.describe("Plugins page", () => {
  test.afterEach(async ({ request }, testInfo) => {
    testInfo.setTimeout(120_000);
    await settlePluginEnabled(request, "tmdb");
    await settlePluginEnabled(request, "fanarttv");
  });

  test("list shows both built-in plugins, the trust warning, links to the legacy screen and redirects old routes", async ({
    page,
  }) => {
    await page.goto("/dashboard/plugins");
    await expect(
      page.getByRole("heading", { level: 1, name: "Plugins" }),
    ).toBeVisible();

    // The trust warning is part of the list screen and cannot be missed.
    const warning = page.getByTestId("plugins-admin-warning");
    await expect(warning).toBeVisible();
    await expect(
      warning.getByText("Installing a plugin means trusting its binary"),
    ).toBeVisible();
    await expect(warning).toContainText(
      /runs with the application’s permissions/,
    );

    // Both bundled plugins are listed with their built-in badge.
    const tmdbCard = page.locator('a[href="/dashboard/plugins/tmdb"]');
    await expect(tmdbCard).toBeVisible();
    await expect(tmdbCard).toContainText("TMDB");
    await expect(tmdbCard.getByText("Built-in")).toBeVisible();

    const fanartCard = page.locator('a[href="/dashboard/plugins/fanarttv"]');
    await expect(fanartCard).toBeVisible();
    await expect(fanartCard).toContainText("fanart.tv");
    await expect(fanartCard.getByText("Built-in")).toBeVisible();
    // Both bundled plugin children are running on a fresh database.
    await expect(
      tmdbCard.getByTestId("plugin-status-running"),
    ).toBeVisible();
    await expect(
      fanartCard.getByTestId("plugin-status-running"),
    ).toBeVisible();

    // Legacy link navigates to the legacy integrations screen with its banner.
    await page.getByRole("link", { name: "Legacy integrations" }).click();
    await expect(page).toHaveURL(/\/dashboard\/integrations$/);
    const legacyBanner = page.getByTestId("legacy-integrations-banner");
    await expect(legacyBanner).toBeVisible();
    await expect(legacyBanner.getByText("Integrations are legacy")).toBeVisible();
    await expect(
      page.locator('a[href="/dashboard/integrations/tmdb"]'),
    ).toHaveCount(0);
    await expect(
      page.locator('a[href="/dashboard/integrations/fanarttv"]'),
    ).toHaveCount(0);

    // Old integration URLs redirect to the plugin detail pages.
    await page.goto("/dashboard/integrations/tmdb");
    await expect(page).toHaveURL(/\/dashboard\/plugins\/tmdb$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "TMDB" }),
    ).toBeVisible();

    await page.goto("/dashboard/integrations/fanarttv");
    await expect(page).toHaveURL(/\/dashboard\/plugins\/fanarttv$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "fanart.tv" }),
    ).toBeVisible();
  });

  test("TMDB plugin detail keeps partial save and clear semantics for credentials", async ({
    page,
    request,
  }) => {
    // Credentials live in integration_config (outside the library reset):
    // start the journey from a clean TMDB configuration.
    const reset = await request.put("/api/v1/plugins/tmdb/config", {
      data: { values: { token: null, api_key: null } },
    });
    expect(reset.ok()).toBeTruthy();

    await page.goto("/dashboard/plugins/tmdb");
    await expect(
      page.getByRole("heading", { level: 1, name: "TMDB" }),
    ).toBeVisible();

    const token = page.getByLabel("Read Access Token (v4)", { exact: true });
    const apiKey = page.getByLabel("API Key (v3)", { exact: true });
    await expect(token).toBeVisible();
    await expect(apiKey).toBeVisible();

    // Both fields are secrets: masked, empty, with no source caption or Clear.
    await expect(token).toHaveAttribute("type", "password");
    await expect(apiKey).toHaveAttribute("type", "password");
    await expect(token).toHaveValue("");
    await expect(apiKey).toHaveValue("");
    await expect(page.getByText(/^Set (?:in the panel|by )/)).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Clear" })).toHaveCount(0);

    // Secret field: show/hide toggle works.
    await page
      .getByRole("button", { name: "Show Read Access Token (v4)" })
      .click();
    await expect(token).toHaveAttribute("type", "text");
    await page
      .getByRole("button", { name: "Hide Read Access Token (v4)" })
      .click();
    await expect(token).toHaveAttribute("type", "password");

    // Save only the token: the success message says it applies live and the
    // secret never comes back rehydrated; api_key stays untouched.
    await token.fill("tmdb-token-e2e");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(
      page.getByText("Saved. It applies to the plugin immediately."),
    ).toBeVisible();
    await expect(token).toHaveValue("");
    await expect(page.getByText("Set in the panel.")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Clear" })).toBeVisible();
    await expect(apiKey).toHaveValue("");

    // Back to the list: the Configured badge reflects the saved credential.
    await page.getByRole("link", { name: "Back to plugins" }).click();
    await expect(page).toHaveURL(/\/dashboard\/plugins$/);
    const tmdbCard = page.locator('a[href="/dashboard/plugins/tmdb"]');
    await expect(tmdbCard.getByText("Configured")).toBeVisible();

    // Clear sends null, the caption/Clear disappear and the badge goes away.
    await tmdbCard.click();
    await expect(page).toHaveURL(/\/dashboard\/plugins\/tmdb$/);
    await expect(token).toHaveValue("");
    await page.getByRole("button", { name: "Clear" }).click();
    await page.getByRole("button", { name: "Save" }).click();
    await expect(
      page.getByText("Saved. It applies to the plugin immediately."),
    ).toBeVisible();
    await expect(page.getByText(/^Set (?:in the panel|by )/)).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Clear" })).toHaveCount(0);

    await page.getByRole("link", { name: "Back to plugins" }).click();
    await expect(tmdbCard.getByText("Configured")).toHaveCount(0);
  });

  test("fanart.tv plugin detail saves a live secret and multi selection", async ({
    page,
    request,
  }) => {
    const reset = await request.put("/api/v1/plugins/fanarttv/config", {
      data: { values: { api_key: null, tipos: null } },
    });
    expect(reset.ok()).toBeTruthy();

    await page.goto("/dashboard/plugins/fanarttv");
    await expect(
      page.getByRole("heading", { level: 1, name: "fanart.tv" }),
    ).toBeVisible();

    const apiKey = page.getByLabel("API Key (pessoal)", { exact: true });
    await expect(apiKey).toBeVisible();
    await expect(apiKey).toHaveAttribute("type", "password");
    await expect(apiKey).toHaveValue("");

    const movie = page.getByLabel("Filme", { exact: true });
    const tv = page.getByLabel("Série (traz temporada)", { exact: true });
    const artist = page.getByLabel("Artista (traz álbum)", { exact: true });
    await expect(movie).not.toBeChecked();
    await expect(tv).not.toBeChecked();
    await expect(artist).not.toBeChecked();

    await apiKey.fill("fanart-key-e2e");
    await movie.check();
    await artist.check();
    await page.getByRole("button", { name: "Save" }).click();
    await expect(
      page.getByText("Saved. It applies to the plugin immediately."),
    ).toBeVisible();
    await expect(apiKey).toHaveValue("");
    await expect(page.getByText("Set in the panel.")).toHaveCount(2);
    const keyClear = apiKey
      .locator("xpath=../..")
      .getByRole("button", { name: "Clear" });
    await expect(keyClear).toBeVisible();
    await expect(movie).toBeChecked();
    await expect(tv).not.toBeChecked();
    await expect(artist).toBeChecked();

    const detail = await request.get("/api/v1/plugins/fanarttv");
    expect(detail.ok()).toBeTruthy();
    const body = (await detail.json()) as {
      configured: boolean;
      config_fields: { name: string; value?: string; defined: boolean }[];
    };
    expect(body.configured).toBeTruthy();
    const tipos = body.config_fields.find((f) => f.name === "tipos");
    expect(tipos?.value).toBe("movie,artista");

    // Clear the key only: the plugin becomes unconfigured while the multi
    // selection stays saved.
    await keyClear.click();
    await page.getByRole("button", { name: "Save" }).click();
    await expect(
      page.getByText("Saved. It applies to the plugin immediately."),
    ).toBeVisible();
    await expect(page.getByText("Set in the panel.")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Clear" })).toHaveCount(1);
    await expect(movie).toBeChecked();
    await expect(artist).toBeChecked();

    const afterClear = await request.get("/api/v1/plugins/fanarttv");
    expect(afterClear.ok()).toBeTruthy();
    expect(((await afterClear.json()) as { configured: boolean }).configured).toBe(
      false,
    );

    await page.getByRole("link", { name: "Back to plugins" }).click();
    await expect(
      page.locator('a[href="/dashboard/plugins/fanarttv"]').getByText("Configured"),
    ).toHaveCount(0);
  });

  test("disabling and enabling TMDB triggers the in-app restart", async ({
    page,
    request,
  }) => {
    test.setTimeout(150_000);

    await settlePluginEnabled(request, "tmdb");

    await page.goto("/dashboard/plugins/tmdb");
    await expect(
      page.getByRole("heading", { level: 1, name: "TMDB" }),
    ).toBeVisible();

    const disableButton = page.getByRole("button", { name: "Disable" });
    await expect(disableButton).toBeVisible({ timeout: 65_000 });
    await expect(
      page.getByTestId("plugin-status-running").first(),
    ).toBeVisible();

    // Disable: PUT answers restart_required and the UI automatically asks for
    // the in-app restart.
    const disableResponse = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/plugins/tmdb/enabled") &&
        res.request().method() === "PUT",
    );
    const firstRestart = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/system/restart") &&
        res.request().method() === "POST",
    );
    await disableButton.click();
    expect((await disableResponse).status()).toBe(200);
    expect((await firstRestart).status()).toBe(202);

    await expect(page.getByRole("button", { name: "Enable" })).toBeVisible({
      timeout: 65_000,
    });
    await expect(
      page.getByTestId("plugin-status-disabled").first(),
    ).toBeVisible();
    await expect(page.getByTestId("restart-progress")).toHaveCount(0);

    // Enable: same auto-restart round trip, back to a running child.
    const enableResponse = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/plugins/tmdb/enabled") &&
        res.request().method() === "PUT",
    );
    const secondRestart = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/system/restart") &&
        res.request().method() === "POST",
    );
    await page.getByRole("button", { name: "Enable" }).click();
    expect((await enableResponse).status()).toBe(200);
    expect((await secondRestart).status()).toBe(202);

    await expect(page.getByRole("button", { name: "Disable" })).toBeVisible({
      timeout: 65_000,
    });
    await expect(
      page.getByTestId("plugin-status-running").first(),
    ).toBeVisible();
  });
});
