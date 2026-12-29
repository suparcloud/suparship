import { test, expect } from "@playwright/test";

const base = "http://127.0.0.1:5188/settings/org";
async function fixture(page, role = "org_admin") {
  const writes = [];
  await page.route("**/api/**", (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (request.method() !== "GET") writes.push([path, request.postDataJSON()]);
    if (path === "/api/v2/projects")
      return route.fulfill({ status: 404, json: {} });
    if (path.endsWith("/auth/me"))
      return route.fulfill({ json: { username: "alice", role } });
    if (path.endsWith("/org/environments"))
      return route.fulfill({
        json: {
          environments: [
            {
              name: "production",
              order: 20,
              clusterRefs: ["eu-west", "us-east"],
              deployMode: "all",
            },
            { name: "staging", order: 10, clusterRefs: ["kind-dev"] },
          ],
        },
      });
    if (path.endsWith("/org/change-reviews"))
      return route.fulfill({
        json: {
          version: "1",
          configured: false,
          inherited: true,
          repository: "org/platform-apps",
          branch: "main",
        },
      });
    return route.fulfill({
      json: { name: "demo", displayName: "Acme Studio" },
    });
  });
  return writes;
}

test("workspace settings preserve deep links and the write contract", async ({
  page,
}) => {
  const writes = await fixture(page);
  await page.goto(base + "?tab=change-reviews");
  await page.getByLabel("Authentication").selectOption("secret");
  await page.getByLabel("ArgoCD hostname").fill("argo.example.org");
  await expect(page.getByLabel("ArgoCD hostname")).toHaveValue(
    "argo.example.org",
  );
  await expect(page.getByLabel("ArgoCD hostname")).toHaveValue(
    "argo.example.org",
  );
  await page.getByLabel("Authentication").selectOption("default");
  await page
    .getByRole("button", { name: "Check existing connections" })
    .click();
  await expect
    .poll(() => writes)
    .toEqual([["/api/v1/org/change-reviews", { version: "1" }]]);
  await page.getByRole("link", { name: "All settings" }).click();
  await expect(
    page.getByRole("heading", { name: "Platform operations" }),
  ).toBeVisible();
  await expect(page.locator("main section a")).toHaveCount(17);
  await expect(page.locator("main ol li").first()).toContainText("staging");
  await expect(page.locator("main ol li").last()).toContainText(
    "eu-west · us-east",
  );
  await page.screenshot({ path: test.info().outputPath("directory.png") });
  await page.getByLabel("Find a setting").fill("access oidc");
  await expect(page.locator("main section a")).toHaveText(["Authentication"]);
  await page.getByLabel("Find a setting").fill("missing");
  await page.getByText("Clear search").click();
  await page.getByRole("link", { name: "Change reviews" }).click();
  await page.reload();
  await expect(page.getByLabel("Switch setting")).toHaveValue(
    "/settings/org?tab=change-reviews",
  );
  await page.getByLabel("Switch setting").selectOption("/settings/org");
  await expect(page).toHaveURL(base);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByLabel("Toggle navigation").click();
  await page.getByRole("link", { name: "Organization", exact: true }).click();
  await expect(page.getByLabel("Find a setting")).toBeVisible();
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
  await page.locator("main").evaluate((el) => el.scrollTo(0, el.scrollHeight));
  await expect(
    page.getByRole("link", { name: "Manage", exact: true }),
  ).toBeInViewport();
  await page.screenshot({ path: test.info().outputPath("mobile.png") });
  expect(writes).toHaveLength(1);
});

test("preview hides platform navigation from viewers", async ({ page }) => {
  await fixture(page, "viewer");
  await page.goto(base);
  await expect(page.getByRole("link", { name: "Organization" })).toHaveCount(0);
  await expect(page.getByLabel("Switch setting")).toHaveCount(0);
});

async function platform(page) {
  const writes = await fixture(page);
  const ref = {
    envKey: "REFERENCE",
    provider: "vault",
    secretName: "example",
    secretKey: "key",
  };
  const configs = {
    "/org/envconfig": { vars: { LOG_LEVEL: "info", TIMEOUT: "10" } },
    "/org/envconfig/production": { vars: { LOG_LEVEL: "warn" } },
    "/clusters/eu-west/envconfig": { vars: { LOG_LEVEL: "error" } },
    "/clusters/eu-west/envconfig?env=production": {
      vars: { REGION: "eu" },
      secretRefs: [ref],
    },
  };
  const keys = { "/org/secrets/global": ["TOKEN"] };
  await page.route("**/api/v1/**", async (route) => {
    const req = route.request(),
      url = new URL(req.url()),
      path = url.pathname.slice(7) + url.search;
    const respond = (json) => route.fulfill({ json });
    if (path === "/clusters")
      return respond({
        clusters: ["eu-west", "us-east", "kind-dev"].map((name) => ({
          name,
          status: "ready",
        })),
      });
    if (!path.includes("/envconfig") && !path.startsWith("/org/secrets/"))
      return route.fallback();
    if (req.method() !== "GET") writes.push([path, req.postDataJSON()]);
    if (path.includes("/envconfig")) {
      if (req.method() === "PUT") configs[path] = req.postDataJSON();
      return respond(configs[path] ?? {});
    }
    if (req.method() === "POST")
      keys[path] = Object.keys(req.postDataJSON().entries);
    if (req.method() === "DELETE")
      keys[path.slice(0, path.lastIndexOf("/"))] = [];
    return respond({
      keys: (keys[path] || []).map((key) => ({ key })),
      secretName: "shared",
    });
  });
  return { writes, ref };
}

test("platform overrides preserve local keys and references and restore inheritance", async ({
  page,
}) => {
  const { writes, ref } = await platform(page);
  await page.goto(base + "?tab=variables");
  const button = (name) => page.getByRole("button", { name, exact: true });
  await button("Cluster + environment").click();
  await page
    .getByRole("combobox", { name: "Environment", exact: true })
    .selectOption("production");
  await expect(
    page.getByRole("row").filter({ hasText: "LOG_LEVEL" }),
  ).toContainText("error");
  await expect(
    page.getByRole("row").filter({ hasText: "TOKEN" }),
  ).toContainText("••••");
  await expect(button("Reveal")).toHaveCount(0);
  await page.screenshot({
    animations: "disabled",
    path: test.info().outputPath("variables.png"),
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await button("Override LOG_LEVEL").scrollIntoViewIfNeeded();
  await expect(button("Override LOG_LEVEL")).toBeInViewport();
  await button("Override LOG_LEVEL").click();
  await expect(button("Cluster")).toBeDisabled();
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.getByLabel("Value", { exact: true }).fill("debug");
  await button("Review change").click();
  await button("Save change").click();
  await expect(button("Edit LOG_LEVEL")).toBeVisible();
  const path = "/clusters/eu-west/envconfig?env=production";
  expect(writes).toEqual([
    [path, { vars: { REGION: "eu", LOG_LEVEL: "debug" }, secretRefs: [ref] }],
  ]);
  await button("Edit LOG_LEVEL").click();
  page.once("dialog", (d) => d.accept());
  await button("Revert override").click();
  await expect(button("Override LOG_LEVEL")).toBeVisible();
  expect(writes.at(-1)).toEqual([
    path,
    { vars: { REGION: "eu" }, secretRefs: [ref] },
  ]);
  await button("Override TOKEN").click();
  await page.getByLabel("Replacement secret value").fill("fixture-replacement");
  await button("Review change").click();
  await button("Save change").click();
  await expect(button("Edit TOKEN")).toBeVisible();
  expect(writes.at(-1)).toEqual([
    "/org/secrets/env/production/cluster/eu-west",
    { entries: { TOKEN: "fixture-replacement" } },
  ]);
  await expect(page.locator("main")).not.toContainText("fixture-replacement");
  await button("Edit TOKEN").click();
  page.once("dialog", (d) => d.accept());
  await button("Revert override").click();
  await expect(button("Override TOKEN")).toBeVisible();
  expect(writes.at(-1)[0]).toBe(
    "/org/secrets/env/production/cluster/eu-west/TOKEN",
  );
  await button("Cluster").click();
  await button("+ Add variables").click();
  await expect(page.getByLabel("Secret 1")).toHaveCount(0);
  await page.getByLabel("Key 1").fill("FOO");
  await page.getByLabel("Value 1").fill("hello");
  await button("Save 1 changes to eu-west · All environments").click();
  await expect.poll(() => writes.at(-1)[0]).toBe("/clusters/eu-west/envconfig");
});

test("mixed global bulk entry and environment filtering use shared APIs", async ({
  page,
}) => {
  const { writes } = await platform(page);
  await page.goto(base + "?tab=variables");
  await page.getByText("+ Add variables or secrets", { exact: true }).click();
  await page.getByText("Paste .env text", { exact: true }).click();
  await page
    .getByLabel("Paste KEY=value entries")
    .fill("NEW_VAR=test\nNEW_KEY=private");
  await page.getByText("Add pasted entries").click();
  await page.getByLabel("Secret 2").check();
  await page
    .getByText("Save 2 changes to Organization", { exact: true })
    .click();
  await expect.poll(() => writes.length).toBe(2);
  expect(writes).toEqual([
    [
      "/org/envconfig",
      { vars: { LOG_LEVEL: "info", TIMEOUT: "10", NEW_VAR: "test" } },
    ],
    ["/org/secrets/global", { entries: { NEW_KEY: "private" } }],
  ]);
  await page
    .getByRole("button", { name: "Close component drawer", exact: true })
    .click();
  await page.getByRole("button", { name: "Environment", exact: true }).click();
  await page
    .getByRole("combobox", { name: "Environment", exact: true })
    .selectOption("production");
  await expect(
    page.getByRole("row").filter({ hasText: "LOG_LEVEL" }),
  ).toContainText("warn");
  await page.getByText("Local only").click();
  await expect(
    page.getByRole("row").filter({ hasText: "NEW_VAR" }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Edit LOG_LEVEL" }).click();
  await page.getByLabel("Value", { exact: true }).fill("info");
  await page.getByText("Review change", { exact: true }).click();
  await page.getByText("Save change", { exact: true }).click();
  await expect.poll(() => writes.at(-1)[0]).toBe("/org/envconfig/production");
});

test("shared secret outage leaves the variable editor available", async ({
  page,
}) => {
  const { writes } = await platform(page);
  await page.route("**/org/secrets/global", (route) =>
    route.fulfill({ status: 503, json: { error: "test outage" } }),
  );
  await page.goto(base + "?tab=variables");
  await expect(page.getByRole("alert")).toContainText("Refresh");
  await expect(page.getByText("LOG_LEVEL", { exact: true })).toBeVisible();
  expect(writes).toEqual([]);
});

test("all settings destinations render without writes", async ({ page }) => {
  const errors = [];
  page.on("pageerror", (err) => errors.push(err.message));
  const { writes } = await platform(page);
  const data = {
    "/org/integrations": {
      slack: { enabled: true, defaultChannel: "example" },
      github: { enabled: false },
    },
    "/org/ai": {
      ai: { provider: "openai", model: "sample-model" },
      configured: true,
    },
    "/org/secret-backend": { type: "k8s" },
    "/org/naming": { projectNamespace: "{project}-{env}" },
    "/org/routing-profiles": { routingProfiles: [] },
    "/org/endpoints": { secure: true },
    "/role-bindings": {
      roleBindings: [{ project: "*", group: "platform", role: "developer" }],
    },
    "/teams": { teams: [{ name: "voice", members: ["alice"] }] },
    "/projects": { projects: [{ name: "demo" }] },
    "/org/auth": { oidc: { enabled: false } },
    "/org/users": [{ username: "alice", status: "active" }],
    "/gitops/config": { configured: false, credentialsSet: false },
    "/registries": {
      registries: [
        {
          id: "test",
          url: "registry.example.org",
          enabled: true,
          provider: "generic",
        },
      ],
    },
    "/prerequisites": {
      ready: false,
      prerequisites: [{ name: "Argo CD", installed: true }],
    },
    "/credentials/health": { credentials: [], overallStatus: "healthy" },
  };
  await page.route("**/api/v1/**", (route) => {
    const key = new URL(route.request().url()).pathname.slice(7);
    if (data[key] && route.request().method() === "GET")
      return route.fulfill({ json: data[key] });
    return route.fallback();
  });
  await page.goto(base + "?tab=overview");
  await expect(page.locator("main section a")).toHaveCount(17);
  for (const width of [1920, 390]) {
    await page.setViewportSize({width, height: 1000});
    const gap = await page.locator("main").evaluate(main => {
      const style = getComputedStyle(main);
      const contentWidth = main.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
      return contentWidth - main.querySelector("section").parentElement.getBoundingClientRect().width;
    });
    expect(Math.abs(gap)).toBeLessThan(2);
    if (process.env.DIFF_SHOTS) await page.screenshot({path: process.env.DIFF_SHOTS + "/org-width-" + width + ".png", fullPage:true});
  }
  const links = await page
    .locator("main section a")
    .evaluateAll((links) =>
      links.slice(0, 16).map((a) => a.getAttribute("href")),
    );
  const texts = [
    "Acme Studio",
    "Deployment notifications",
    "sample-model",
    "All clusters",
    "Register cluster",
    "Installed prerequisites",
    "Manifest directory",
    "registry.example.org",
    "Reviewer access",
    "New team",
    "IdP group",
    "Local users",
    "LOG_LEVEL",
    "Provider",
    "Secure Endpoints",
    "Project namespace pattern",
  ];
  for (const [index, href] of links.entries()) {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await page
      .getByRole("link")
      .and(page.locator('main section a[href="' + href + '"]'))
      .first()
      .click();
    await expect(page.getByLabel("Switch setting")).toHaveValue(href);
    await expect(page.locator("main")).toContainText(texts[index], {
      timeout: 4000,
    });
    await page.screenshot({
      path: test.info().outputPath("page-" + index + ".png"),
      animations: "disabled",
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.screenshot({
      path: test.info().outputPath("phone-" + index + ".png"),
      animations: "disabled",
    });
    const records = page.locator("table.mobile-records");
    if (await records.count()) {
      expect(await records.evaluate(el => el.scrollWidth <= el.parentElement.clientWidth + 2)).toBe(true);
      if (process.env.DIFF_SHOTS) await records.screenshot({path:process.env.DIFF_SHOTS+"/settings-"+index+".png"});
    }
    const overflow = await page
      .locator("main")
      .evaluate((el) => el.scrollWidth - el.clientWidth);
    expect.soft(overflow, href).toBeLessThanOrEqual(2);
    await page.getByRole("link", { name: "All settings" }).click();
  }
  expect(writes).toEqual([]);
  expect(errors).toEqual([]);
});
