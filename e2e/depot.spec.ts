import { type BrowserContext, type Page, expect, test } from "@playwright/test";

// The enrollment link comes from "depot admin enroll --name e2e", run
// before the test; the database already holds the two items of
// testdata/items.csv.
const enrollLink = process.env.ENROLL_LINK ?? "";

/** Gives the page a virtual platform passkey authenticator. */
async function addAuthenticator(context: BrowserContext, page: Page): Promise<void> {
  const cdp = await context.newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
}

/** Makes a JPEG with a canvas in the page. */
async function jpeg(page: Page): Promise<Buffer> {
  const url = await page.evaluate(() => {
    const c = document.createElement("canvas");
    c.width = 800;
    c.height = 600;
    const g = c.getContext("2d")!;
    g.fillStyle = "#ff7a33";
    g.fillRect(0, 0, 800, 600);
    g.fillStyle = "#0d1422";
    g.fillRect(200, 150, 400, 300);
    return c.toDataURL("image/jpeg", 0.9);
  });
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

/** Opens the home page and types text into its search box. */
async function search(page: Page, text: string): Promise<void> {
  await page.goto("/");
  await page.locator("#search").fill(text);
}

test("enroll, add with a photo, find, sign in to an address, edit, merge, delete", async ({ browser }) => {
  expect(enrollLink, "ENROLL_LINK must be set").toContain("/enroll#t=");
  const context = await browser.newContext({ viewport: { width: 390, height: 844 } });

  // Two kinds of failed requests are expected; any other fails the test.
  const failures: string[] = [];
  const allowed = { me: 0, conflict: 0 };
  context.on("response", (r) => {
    if (r.status() < 400) return;
    const path = new URL(r.url()).pathname;
    const method = r.request().method();
    if (r.status() === 401 && method === "GET" && path === "/api/me") allowed.me++;
    else if (r.status() === 409 && method === "PATCH" && /^\/api\/items\/\d+$/.test(path)) allowed.conflict++;
    else failures.push(`${method} ${path}: ${r.status()}`);
  });
  context.on("console", (m) => {
    if (m.type() !== "error") return;
    // The browser logs each failed request; the response check covers them.
    if (/^Failed to load resource: the server responded with a status of (401|409)\b/.test(m.text())) return;
    failures.push(`console: ${m.text()}`);
  });
  context.on("weberror", (e) => failures.push(`page error: ${e.error().message}`));

  const page = await context.newPage();
  await addAuthenticator(context, page);

  // Enroll a passkey with the one-time link; this also signs in.
  await page.goto(enrollLink);
  await page.getByLabel("Device name").fill("e2e phone");
  await page.getByRole("button", { name: "Create passkey" }).click();
  await expect(page).toHaveURL(/\/$/);
  await expect(page.locator(".card")).toHaveCount(2);

  // Add an item with a photo. The form suggests the next free number.
  await page.goto("/items/new");
  await expect(page.locator("#f-number")).toHaveValue("3");
  await page.locator("#f-contents").fill("Çocuk kitapları");
  await page.locator("#f-category").fill("Books");
  await page.locator("#f-location").fill("Attic");
  await page.locator("input[type=file][multiple]").setInputFiles({ name: "photo.jpg", mimeType: "image/jpeg", buffer: await jpeg(page) });
  await expect(page.locator(".strip canvas")).toHaveCount(1);
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page).toHaveURL(/\/items\/\d+$/);
  await expect(page.locator(".photos button")).toHaveCount(1);
  const address = new URL(page.url()).pathname;

  // Search without the Turkish letters finds it, and only it.
  await search(page, "cocuk");
  await expect(page.locator(".card")).toHaveCount(1);
  await expect(page.locator(".card")).toContainText("Çocuk kitapları");

  // Open its address while signed out, and land on it after signing in.
  await page.locator("#menu-button").click();
  await page.locator("#sign-out").click();
  await expect(page.getByRole("button", { name: "Sign in with passkey" })).toBeVisible();
  await page.goto(address + "?from=e2e");
  await page.getByRole("button", { name: "Sign in with passkey" }).click();
  await expect(page).toHaveURL(address + "?from=e2e");
  await expect(page.locator(".item-head h1")).toBeVisible();

  // Edit the location.
  await page.getByRole("link", { name: "Edit" }).click();
  await page.locator("#f-location").fill("Garage shelf");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page).toHaveURL(new RegExp(address + "$"));
  await expect(page.locator("main")).toContainText("Garage shelf");

  // Tab A opens the form; tab B changes the tags and saves; tab A changes
  // the contents and saves. The second save merges both changes.
  const tabA = page;
  const tabB = await context.newPage();
  await tabA.goto(address + "/edit");
  await expect(tabA.locator("#f-contents")).toHaveValue("Çocuk kitapları");
  await tabB.goto(address + "/edit");
  await tabB.locator("#f-tags").fill("kids");
  await tabB.locator("#f-tags").press("Enter");
  await tabB.getByRole("button", { name: "Save" }).click();
  await expect(tabB).toHaveURL(new RegExp(address + "$"));
  await tabB.close();
  await tabA.locator("#f-contents").fill("Çocuk kitapları ve oyuncaklar");
  await tabA.getByRole("button", { name: "Save" }).click();
  await expect(tabA).toHaveURL(new RegExp(address + "$"));
  await expect(tabA.locator("main")).toContainText("Saved. This item had changed meanwhile (by e2e); both changes are kept.");
  await expect(tabA.locator("main")).toContainText("Çocuk kitapları ve oyuncaklar");
  await expect(tabA.locator("main")).toContainText("kids");

  // Delete it; search no longer finds it, and the imported items stay.
  await page.goto(address + "/edit");
  await page.getByRole("button", { name: "Delete item" }).click();
  await expect(page.locator("#confirm-text")).toHaveText("Delete box 3 and its photo?");
  await page.locator("#confirm-yes").click();
  await expect(page).toHaveURL(/\/$/);
  await search(page, "cocuk");
  await expect(page.locator("main")).toContainText("Nothing found.");
  await expect(page.locator(".card")).toHaveCount(0);
  await search(page, "");
  await expect(page.locator(".card")).toHaveCount(2);

  expect(failures).toEqual([]);
  expect(allowed.me, "the signed-out GET /api/me answers 401").toBeGreaterThan(0);
  expect(allowed.conflict, "the merge step's PATCH answers 409").toBeGreaterThan(0);
  await context.close();
});
