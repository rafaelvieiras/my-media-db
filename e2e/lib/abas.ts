import { expect, type Page } from "@playwright/test";

// abrirAba opens a sub-page of the entity detail (issue #163). The detail stopped being one
// long scroll: cast, seasons, artwork and files live in their own panels, so a test that
// asserts on one of those sections opens the panel first — the same click the owner makes.
export async function abrirAba(
  page: Page,
  nome: "Main" | "Cast" | "Seasons" | "Artwork" | "Files",
) {
  const aba = page.getByRole("tab", { name: new RegExp(`^${nome}`) });
  await expect(aba).toBeVisible();
  await aba.click();
}
