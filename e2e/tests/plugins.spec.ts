import type { APIRequestContext } from "@playwright/test";
import { expect, test } from "../fixtures";

// Bring the persisted TMDB row AND the running boot snapshot to disabled.
// Works even while the server is restarting or while the DB row and the boot
// snapshot drifted (enabled false with restart_required true). Used by the
// afterEach cleanup and by the restart journey before it starts.
async function settleDisabled(request: APIRequestContext): Promise<void> {
  for (let attempt = 0; attempt < 240; attempt++) {
    let state: { enabled: boolean; restart_required: boolean } | undefined;
    try {
      const res = await request.get("/api/v1/plugins/tmdb");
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
      if (!state.enabled && !state.restart_required) return;
      if (state.enabled) {
        try {
          const put = await request.put("/api/v1/plugins/tmdb/enabled", {
            data: { enabled: false },
          });
          if (put.ok()) state = { ...state, enabled: false };
        } catch {
          // server went down between GET and PUT: the next loop retries
        }
      }
      if (state.restart_required) {
        try {
          // 202 asks the boot loop to restart; 503 means it is already going
          // down. Either way wait and re-check on the next loop.
          await request.post("/api/v1/system/restart");
        } catch {
          // restarting: keep polling
        }
      }
    }
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  throw new Error("TMDB plugin did not settle to disabled");
}

// Plugins management journeys (ADR-0062): the Plugins page replaces the legacy
// Integrations screen as the home for provider configuration. The e2e server
// runs the real binary with the fake provider (global-setup.ts) and no real
// credentials; the bundled TMDB plugin is seeded disabled and can be enabled
// from the UI, which exercises the in-app restart and the plugin child boot.

test.describe("Plugins page", () => {
  test.afterEach(async ({ request }, testInfo) => {
    testInfo.setTimeout(120_000);
    // Never leave the bundled plugin enabled (or with a stale boot snapshot)
    // for the journeys that follow, even if a step failed before the UI
    // restored the disabled state.
    await settleDisabled(request);
  });

  test("list shows built-in TMDB and the trust warning, links to the legacy screen and redirects the old TMDB route", async ({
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

    // Built-in TMDB card is listed with its built-in badge.
    const tmdbCard = page.locator('a[href="/dashboard/plugins/tmdb"]');
    await expect(tmdbCard).toBeVisible();
    await expect(tmdbCard).toContainText("TMDB");
    await expect(tmdbCard.getByText("Built-in")).toBeVisible();

    // Legacy link navigates to the legacy integrations screen with its banner.
    await page.getByRole("link", { name: "Legacy integrations" }).click();
    await expect(page).toHaveURL(/\/dashboard\/integrations$/);
    const legacyBanner = page.getByTestId("legacy-integrations-banner");
    await expect(legacyBanner).toBeVisible();
    await expect(legacyBanner.getByText("Integrations are legacy")).toBeVisible();

    // The old TMDB integration URL redirects to the plugin detail.
    await page.goto("/dashboard/integrations/tmdb");
    await expect(page).toHaveURL(/\/dashboard\/plugins\/tmdb$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "TMDB" }),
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

  test("enabling and disabling TMDB triggers the in-app restart and restores disabled at the end", async ({
    page,
    request,
  }) => {
    test.setTimeout(150_000);

    // Normalize both the row and the running boot snapshot so the UI offers
    // Enable (reused persistent servers may have drifted after a failed run).
    await settleDisabled(request);

    await page.goto("/dashboard/plugins/tmdb");
    await expect(
      page.getByRole("heading", { level: 1, name: "TMDB" }),
    ).toBeVisible();

    const enableButton = page.getByRole("button", { name: "Enable" });
    await expect(enableButton).toBeVisible();

    // Enable: PUT answers restart_required and the UI automatically asks for
    // the in-app restart.
    const enableResponse = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/plugins/tmdb/enabled") &&
        res.request().method() === "PUT",
    );
    const firstRestart = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/system/restart") &&
        res.request().method() === "POST",
    );
    await enableButton.click();
    expect((await enableResponse).status()).toBe(200);
    expect((await firstRestart).status()).toBe(202);

    // The bootstrap boots the bundled plugin child (empty credentials are
    // valid); the UI settles on the fresh instance with the plugin running.
    await expect(page.getByRole("button", { name: "Disable" })).toBeVisible({
      timeout: 65_000,
    });
    await expect(
      page.getByTestId("plugin-status-running").first(),
    ).toBeVisible();
    await expect(page.getByTestId("restart-progress")).toHaveCount(0);

    // Disable: same auto-restart round trip, back to the disabled state.
    const disableResponse = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/plugins/tmdb/enabled") &&
        res.request().method() === "PUT",
    );
    const secondRestart = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/v1/system/restart") &&
        res.request().method() === "POST",
    );
    await page.getByRole("button", { name: "Disable" }).click();
    expect((await disableResponse).status()).toBe(200);
    expect((await secondRestart).status()).toBe(202);

    await expect(page.getByRole("button", { name: "Enable" })).toBeVisible({
      timeout: 65_000,
    });
    await expect(
      page.getByTestId("plugin-status-disabled").first(),
    ).toBeVisible();
    await expect(page.getByTestId("restart-progress")).toHaveCount(0);
  });
});
