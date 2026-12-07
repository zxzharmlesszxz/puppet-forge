const { test, expect } = require("@playwright/test");

async function signIn(page, token = "admin-token") {
  await page.goto("/manage/login");
  await page.locator("#token").fill(token);
  await Promise.all([
    page.waitForURL("**/manage"),
    page.locator('button[type="submit"]').click(),
  ]);
}

test("token login supports opaque browser origins without Fetch Metadata", async ({ page }) => {
  await page.route("**/manage/login", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    const headers = await route.request().allHeaders();
    headers.origin = "null";
    delete headers["sec-fetch-site"];
    delete headers.referer;
    await route.continue({ headers });
  });
  await signIn(page);
  await expect(page).toHaveURL(/\/manage$/);
  await page.locator(".administration-menu > summary").click();
  const globalAccess = page.getByRole("link", { name: "Global access", exact: true });
  await expect(globalAccess).toBeVisible();
  await globalAccess.click();
  await expect(page).toHaveURL(/\/manage\/admin\/access$/);
  await expect(page.getByRole("heading", { name: "Global Access", exact: true }).first()).toBeVisible();
});

test("archive documents cannot run scripts with management cookies", async ({ page }) => {
  await signIn(page);
  const requests = [];
  page.on("request", (request) => requests.push(new URL(request.url()).pathname));
  const response = await page.goto("/modules/teamname/module-00/versions/1.0.0/files/attack.html");
  expect(response.headers()["content-security-policy"]).toContain("sandbox;");
  await expect(page.locator("h1")).toHaveText("Untrusted archive");
  expect(await page.evaluate(() => window.archiveScriptRan)).toBeUndefined();
  expect(requests).not.toContain("/manage");
  expect(requests).not.toContain("/browser-fixture/executed");
});

test("team access forms align groups and emails across roles and screen sizes", async ({ page }) => {
  await signIn(page);
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    for (const path of ["/manage/teams/teamname/access", "/manage/teams/new"]) {
      await page.goto(path);
      const roles = page.locator(".team-access-role");
      await expect(roles.locator("legend")).toHaveText(["Readers", "Administrators"]);
      const layout = await roles.evaluateAll((sections) => sections.map((section) =>
        Array.from(section.querySelectorAll("textarea")).map((field) => {
          const { x, y, width, height } = field.getBoundingClientRect();
          return { name: field.name, x, y, width, height };
        })
      ));
      expect(layout.map((row) => row.map((field) => field.name))).toEqual([
        ["oidc_reader_groups", "oidc_emails"],
        ["oidc_team_admin_groups", "oidc_team_admin_emails"],
      ]);
      for (const [groups, emails] of layout) {
        expect(groups.width).toBeCloseTo(emails.width, 0);
        expect(groups.height).toBeCloseTo(emails.height, 0);
        if (width > 760) {
          expect(groups.y).toBeCloseTo(emails.y, 0);
          expect(emails.x).toBeGreaterThan(groups.x + groups.width);
        } else {
          expect(groups.x).toBeCloseTo(emails.x, 0);
          expect(emails.y).toBeGreaterThanOrEqual(groups.y + groups.height);
        }
      }
      expect(layout[0][0].x).toBeCloseTo(layout[1][0].x, 0);
      expect(layout[0][1].x).toBeCloseTo(layout[1][1].x, 0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await page.locator('[name="oidc_reader_groups"]').fill("example-readers\nother-readers");
      await expect(page.locator('[name="oidc_reader_groups"]')).toBeFocused();
    }
  }
});

test("layouts load embedded styles and deferred scripts", async ({ page }) => {
  const failedAssets = [];
  const errors = [];
  page.on("response", (response) => {
    if (new URL(response.url()).pathname.startsWith("/assets/") && !response.ok()) {
      failedAssets.push(response.url());
    }
  });
  page.on("pageerror", (error) => errors.push(error.message));

  await signIn(page);
  for (const path of ["/", "/modules/teamname/module-00", "/manage", "/manage/modules", "/manage/teams", "/manage/teams/teamname/modules"]) {
    await page.goto(path);
    await expect(page.locator("main")).toHaveCount(1);
    await expect(page.locator("style, script:not([src])")).toHaveCount(0);
    const sources = await page.locator('link[rel="stylesheet"], script[src]').evaluateAll((elements) => elements.map((element) => element.getAttribute("href") || element.getAttribute("src")));
    expect(new Set(sources).size).toBe(sources.length);
    await expect(page.locator('link[href="/assets/base.css"]')).toHaveCount(1);
    await expect(page.locator("h1")).toBeVisible();
    await expect(page.locator(".site-footer")).toHaveCount(1);
    await expect(page.locator(".site-version")).toHaveText(/\S+/);
    await expect(page.locator(".site-footer")).toContainText("Denys Razumov");
  }
  expect(failedAssets).toEqual([]);
  expect(errors).toEqual([]);
});

test("shared section controller restores open module cards", async ({ page }) => {
  await signIn(page);
  await page.goto("/manage/modules");
  const module = page.locator("#item-teamname-module-00");
  await module.locator(":scope > summary").click();
  await expect(module).toHaveAttribute("open", "");
  await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem("puppet-forge:manage:open-sections") || "[]"))).toContain("module:teamname/module-00");
  await page.reload();
  await expect(module).toHaveAttribute("open", "");
});

test("pending counts are visible before expanding module cards on desktop and mobile", async ({ page }) => {
  await signIn(page);
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    for (const path of ["/manage/modules", "/manage/teams/teamname/modules"]) {
      await page.goto(path);
      const list = page.locator("#module-list");
      if (await list.count() && !(await list.evaluate((element) => element.open))) {
        await list.locator(":scope > summary").click();
      }
      const card = page.locator("#item-teamname-module-01");
      const summary = card.locator(":scope > summary");
      const badge = summary.locator(".pending-release-count");
      if (await card.evaluate((element) => element.open)) await summary.click();
      await expect(badge).toBeVisible();
      await expect(badge).toHaveText("2 pending");
      await expect(badge).toHaveAttribute("aria-label", "2 releases pending approval");
      await expect(summary.locator('.module-state[aria-label="available"]')).toBeVisible();
      expect(await badge.evaluate((element) => getComputedStyle(element).backgroundColor)).toBe("rgb(255, 243, 204)");
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await summary.click();
      await expect(card).toHaveAttribute("data-module-card-loaded", "true");
      await expect(badge).toHaveText("2 pending");
      await expect(page.locator("#item-teamname-module-00 > summary .pending-release-count")).toHaveCount(0);
    }
  }
});

test("module actions use accessible compact icons on desktop and mobile", async ({ page }) => {
  await signIn(page);
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/manage/modules");
    const module = page.locator("#item-teamname-module-00");
    const summary = module.locator(":scope > summary");
    if (!(await module.evaluate((element) => element.open))) await summary.click();
    await expect(module).toHaveAttribute("data-module-card-loaded", "true");
    const actions = module.locator(".module-action");
    expect(await actions.count()).toBeGreaterThan(3);
    for (const action of await actions.all()) {
      await expect(action).toHaveAttribute("title", /.+/);
      await expect(action).toHaveAttribute("aria-label", /.+/);
      await expect(action.locator('svg[aria-hidden="true"]')).toHaveCount(1);
      await expect(action).toHaveText("");
      const box = await action.boundingBox();
      if (!box) throw new Error("module action is not visible");
      expect(box.width).toBe(32);
      expect(box.height).toBe(32);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    const moderate = summary.getByRole("link", { name: "Moderate module", exact: true });
    await moderate.focus();
    await expect(moderate).toBeFocused();
    await moderate.press("Enter");
    await expect(page).toHaveURL(/\/moderate$/);
  }
});

test("shared styles preserve panel, badge, and control dimensions", async ({ page }) => {
  await signIn(page);
  await page.goto("/manage/modules");
  expect(await page.locator(".content-panel").first().evaluate((element) => getComputedStyle(element).padding)).toBe("22px");

  await page.goto("/manage/teams");
  expect(await page.locator(".team-row .badge").first().evaluate((element) => getComputedStyle(element).minHeight)).toBe("26px");

  await page.goto("/manage/teams/teamname/modules");
  await expect(page.locator("#team-module-archive")).toHaveCount(1);
  await page.locator('[data-section-key="upload-module"] > summary').click();
  await expect(page.locator("#team-module-archive")).toBeVisible();
  await expect(page.locator('form[action="/manage/modules"] input[name="reason"]')).toBeVisible();
  await expect(page.getByRole("button", { name: "Upload and allow", exact: true })).toBeVisible();
  const heights = await page.evaluate(() => [
    "#module-list > summary .badge", ".page-size-control select",
  ].map((selector) => {
    const element = document.querySelector(selector);
    if (!element) throw new Error(`missing control: ${selector}`);
    const style = getComputedStyle(element);
    return selector.endsWith(".badge") ? style.minHeight : style.height;
  }));
  expect(heights).toEqual(["24px", "32px"]);
});

test("publish tokens cannot use emergency web uploads", async ({ page }) => {
  await signIn(page, "browser-publish-token");
  await page.goto("/manage/modules");
  await expect(page.locator("#module-archive-input")).toHaveCount(0);
  await expect(page.locator(".replace-option input")).toHaveCount(0);
  const response = await page.request.post("/manage/modules", { form: { space: "teamname" } });
  expect(response.status()).toBe(403);
});

test("public and manage catalogs share the same search component", async ({ page }) => {
  await page.goto("/");
  const publicFilter = page.locator("#module-filter-form.list-filter");
  await expect(publicFilter).toBeVisible();
  const publicStyle = await publicFilter.locator('input[type="search"]').evaluate((element) => ({
    height: getComputedStyle(element).height,
    radius: getComputedStyle(element).borderRadius,
  }));

  await signIn(page);
  await page.goto("/manage/modules");
  const manageFilter = page.locator("#manage-module-filter.list-filter");
  await expect(manageFilter).toBeVisible();
  const manageStyle = await manageFilter.locator('input[type="search"]').evaluate((element) => ({
    height: getComputedStyle(element).height,
    radius: getComputedStyle(element).borderRadius,
  }));
  expect(manageStyle).toEqual(publicStyle);
});

test("public search and pagination update only the module list", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("#module-list .row")).toHaveCount(20);
  const navigation = page.locator(".public-navigation");
  const navigationHTML = await navigation.innerHTML();
  let documentRequests = 0;
  page.on("request", (request) => {
    if (request.resourceType() === "document") documentRequests++;
  });

  await page.locator("#module-filter").fill("module-24");
  await expect(page.locator("#module-list .row")).toHaveCount(1);
  await expect(page.locator("#module-list .name")).toContainText("teamname/module-24");
  await expect(page.locator("#module-filter")).toBeFocused();

  await page.locator("#module-filter").pressSequentially("-missing");
  await expect(page.locator("#module-list .row")).toHaveCount(0);
  await expect(page.locator("#module-filter")).toHaveValue("module-24-missing");
  await expect(page.locator("#module-filter")).toBeFocused();

  await page.locator("#module-list .list-filter-clear").click();
  await expect(page.locator("#module-list .row")).toHaveCount(20);
  await expect(page.locator("#module-filter")).toHaveValue("");
  expect(await navigation.innerHTML()).toBe(navigationHTML);
  expect(documentRequests).toBe(0);
});

test("overview lists paginate independently and page size survives reload", async ({ page }) => {
  await signIn(page);
  const modules = page.locator("#modules");
  const teams = page.locator("#teams");
  const initialTeams = await teams.innerHTML();

  await modules.locator('select[name="modules_per_page"]').selectOption("10");
  await expect(modules.locator(".item-list li")).toHaveCount(10);
  expect(await teams.innerHTML()).toBe(initialTeams);

  await page.reload();
  await expect(modules.locator('select[name="modules_per_page"]')).toHaveValue("10");
  await expect(modules.locator(".item-list li")).toHaveCount(10);
});

test("module title stays inside its card on mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/modules/teamname/module-00");

  const title = await page.locator(".hero h1").boundingBox();
  const hero = await page.locator(".hero").boundingBox();
  const copyLink = await page.locator("#copy-version-link").boundingBox();
  expect(title).not.toBeNull();
  expect(hero).not.toBeNull();
  expect(copyLink).not.toBeNull();
  expect(title.x + title.width).toBeLessThanOrEqual(hero.x + hero.width);
  expect(copyLink.x + copyLink.width).toBeLessThanOrEqual(390);
});

test("README tables render and scroll within mobile content", async ({ page }) => {
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/modules/teamname/module-00");
    const table = page.locator("#readme table");
    await expect(table).toBeVisible();
    await expect(table.locator("th")).toHaveText(["APL key", "Type", "Default"]);
    await expect(table.locator("tbody tr")).toHaveCount(2);
    expect(await table.evaluate((element) => getComputedStyle(element).overflowX)).toBe("auto");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    if (width === 390) {
      expect(await table.evaluate((element) => element.scrollWidth)).toBeGreaterThan(await table.evaluate((element) => element.clientWidth));
    }
  }
});

test("README allows trusted badges and captions unavailable images", async ({ page, baseURL }) => {
  const badge = { contentType: "image/svg+xml", body: '<svg xmlns="http://www.w3.org/2000/svg" width="80" height="20"><rect width="80" height="20" fill="green"/></svg>' };
  await page.route("https://images.example.test/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/redirect.svg" || path === "/blocked-redirect.svg") {
      const target = path === "/redirect.svg"
        ? new URL("/browser-fixture/badge.svg", baseURL).href
        : "https://blocked.example.test/badge.svg";
      return route.fulfill({ status: 302, headers: { Location: target }, body: "" });
    }
    return route.fulfill(path === "/badge.svg" ? badge : { status: 404, contentType: "text/plain", body: "missing" });
  });
  await page.addInitScript(() => {
    window.blockedImages = [];
    document.addEventListener("securitypolicyviolation", (event) => {
      if (event.effectiveDirective === "img-src") window.blockedImages.push(event.blockedURI);
    });
  });
  await page.goto("/modules/upstream/module-34");
  const readme = page.locator("#readme");
  const allowed = readme.locator('img[alt="Allowed badge"]');
  await expect(allowed).toBeVisible();
  await expect.poll(() => allowed.evaluate((image) => image.naturalWidth)).toBe(80);
  const redirected = readme.locator('img[alt="Redirected badge"]');
  await expect(redirected).toBeVisible();
  await expect.poll(() => redirected.evaluate((image) => image.naturalWidth)).toBe(40);
  await expect(readme).toContainText("Missing badge");
  await expect(readme).toContainText("Image unavailable");
  await expect(readme).toContainText("Blocked badge");
  await expect(readme).toContainText("Blocked redirect");
  await expect(readme.locator("img")).toHaveCount(2);
  await expect.poll(() => page.evaluate(() => window.blockedImages)).toContain("https://blocked.example.test/badge.svg");
});
