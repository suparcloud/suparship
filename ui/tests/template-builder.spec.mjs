import { test, expect } from "@playwright/test";
const url = "http://127.0.0.1:5188/templates";
const button = (page, name) => page.getByRole("button", { name, exact: true });
async function setup(page) {
  const writes = [];
  let t = {
    name: "web",
    title: "Web",
    category: "web",
    engine: "helm",
    version: "1.0",
    secretInputs: [],
    source: { origin: "synced", externalRepo: "acme" },
  };
  await page.route("**/api/**", (route) => {
    const req = route.request(),
      path = new URL(req.url()).pathname.split("/api/v1")[1];
    const reply = (json) => route.fulfill({ json });
    if (req.url().endsWith("/api/v2/projects"))
      return reply({
        projects: [
          {
            id: "demo",
            name: "Demo",
            services: [],
            canManage: true, sourceProject: "org",
            sourceApp: "demo",
          },
        ],
      });
    if (path === "/auth/me")
      return reply({ username: "alice", role: "org_admin" });
    if (path === "/templates/import/preview")
      return reply({
        summary: { chartName: "api", chartVersion: "2" },
        chartFiles: [],
        templateYAML:
          "metadata:\n  name: api\n  version: '2'\nspec:\n  title: API\n  category: web\n  engine:\n    type: helm",
      });
    if (path?.endsWith("/effective-values"))
      return reply({
        values: {},
        layers: ["Chart"],
        chartDefaultsAvailable: true,
      });
    if (req.method() !== "GET") {
      writes.push([path, req.postData()]);
      if (path === "/templates/import") {
        t = { ...t, name: "api", title: "API", editable: true };
        return reply({ name: "api", version: "2" });
      }
      if (req.method() === "PATCH") t = { ...t, ...req.postDataJSON() };
    }
    if (path === "/templates")
      return reply({ templates: [{ ...t, source: "acme" }] });
    if (path === "/templates/" + t.name) return reply(t);
    if (path?.endsWith("/versions"))
      return reply({ versions: [{ version: "0.9" }] });
    if (path === "/org/environments")
      return reply({ environments: [{ name: "staging" }] });
    if (path === "/clusters") return reply({ clusters: [] });
    return reply({});
  });
  return writes;
}
test("synced template stages changes across navigation and publishes only on review", async ({
  page,
}) => {
  const writes = await setup(page);
  await page.goto(url);
  await page.getByText("Edit in builder", { exact: false }).click();
  await button(page, "Override metadata").click();
  await page.getByLabel("Title", { exact: true }).fill("New web");
  await button(page, "Apply to draft").click();
  await button(page, "Versions").click();
  await expect(page.getByText("v0.9")).toBeVisible();
  await page.getByText("← Templates", { exact: true }).click();
  await page.getByText("Resume draft", { exact: false }).click();
  await button(page, "Preview").click();
  await expect(page.getByText(/No curated fields/)).toBeVisible();
  await button(page, "Review publication").click();
  expect(writes).toEqual([]);
  await button(page, "Publish template").click();
  await expect(page.getByText("Availability and deletion")).toBeVisible();
  expect(writes.length).toBe(1);
  expect(JSON.parse(writes[0][1]).title).toBe("New web");
});
test("chart upload enters builder before import", async ({ page }) => {
  const writes = await setup(page);
  await page.goto(url);
  await page.getByText("+ New template").click();
  await page
    .locator("input[type=file]")
    .setInputFiles({
      name: "api.tgz",
      mimeType: "application/gzip",
      buffer: Buffer.from("fixture"),
    });
  await button(page, "Continue to builder").click();
  await button(page, "Form").click();
  await button(page, "Delivery").click();
  await button(page, "Overview").click();
  await button(page, "Edit metadata").click();
  await page.getByLabel("Title", { exact: true }).fill("API v2");
  await button(page, "Apply to draft").click();
  await button(page, "Review publication").click();
  expect(writes).toEqual([]);
  await button(page, "Publish template").click();
  await expect(page).toHaveURL(url + "/api");
  expect(writes[0][1]).toContain("title: API v2");
});
test("retry after partial publication does not replay metadata or drop other layers", async ({
  page,
}) => {
  const writes = await setup(page);
  const original = {
    clusterValues: { east: { replicas: 4 } },
    envValues: { prod: { enabled: true } },
  };
  let attempts = 0;
  await page.route("**/templates/web/overrides", (route) => {
    if (route.request().method() === "GET")
      return route.fulfill({ json: original });
    expect(route.request().postDataJSON()).toMatchObject(original);
    attempts++;
    return route.fulfill({ status: attempts === 1 ? 503 : 200, json: {} });
  });
  await page.goto(url + "/web");
  await button(page, "Override metadata").click();
  await page.getByLabel("Title", { exact: true }).fill("Web v2");
  await button(page, "Apply to draft").click();
  await button(page, "Overrides").click();
  await page
    .locator(".cm-content[contenteditable=true]")
    .first()
    .fill("replicas: 2");
  await button(page, "Apply to draft").click();
  await button(page, "Review publication").click();
  await expect(page.locator("main pre:visible")).toContainText("replicas: 2");
  await button(page, "Publish template").click();
  await expect(page.getByText(/Overrides pending/)).toBeVisible();
  await button(page, "Publish template").click();
  await expect(page.getByText("Availability and deletion")).toBeVisible();
  expect(writes).toHaveLength(1);
  expect(attempts).toBe(2);
});
test("catalog, source management and mobile layout", async ({ page }) => {
  await setup(page);
  await page.route("**/templates/registry", (route) =>
    route.fulfill({
      json: {
        configured: true,
        registry: {
          builtIn: [],
          external: [{ name: "acme", repoURL: "https://example.org/charts" }],
          sources: [{ name: "web", externalRepo: "acme" }],
        },
      },
    }),
  );
  await page.goto(url);
  await expect(
    page.getByText("Edit in builder", { exact: false }),
  ).toBeVisible();
  await page.getByText("External sources", { exact: true }).click();
  await page.setViewportSize({width:390,height:844});
  const sources = page.locator("table.mobile-records");
  await expect(sources).toBeVisible();
  expect(await sources.evaluate(el => el.scrollWidth <= el.parentElement.clientWidth + 2)).toBe(true);
  if(process.env.DIFF_SHOTS) await sources.screenshot({path:process.env.DIFF_SHOTS+"/template-sources.png"});
  await page.setViewportSize({width:1440,height:1000});
  await page.getByText("Templates (1)").click();
  await page.getByText("web →").click();
  await expect(button(page, "Override metadata")).toBeVisible();
  await page.screenshot({ path: test.info().outputPath("builder.png") });
  await page.setViewportSize({ width: 390, height: 844 });
  for (const tab of [
    "Overview",
    "Chart",
    "Overrides",
    "Form",
    "Delivery",
    "Preview",
    "Review publication",
  ]) {
    await button(page, tab).click();
    expect(
      await page.locator("main").evaluate((m) => m.scrollWidth - m.clientWidth),
      tab,
    ).toBeLessThan(3);
  }
});
test("stale drafts cannot overwrite a changed template", async ({ page }) => {
  const writes = await setup(page);
  await page.goto(url + "/web");
  await button(page, "Override metadata").click();
  await page.getByLabel("Title", { exact: true }).fill("Web v2");
  await button(page, "Apply to draft").click();
  await page.route("**/templates/web", (route) =>
    route.fulfill({ json: { name: "web", version: "2.0" } }),
  );
  await button(page, "Review publication").click();
  await button(page, "Publish template").click();
  await expect(page.getByText(/changed upstream/)).toBeVisible();
  expect(writes).toHaveLength(0);
});
test("metadata edits always require publication", async ({page}) => {
  const writes = await setup(page);
  await page.goto(url + "/web");
  await button(page, "Override metadata").click();
  await page.getByLabel("Title", { exact: true }).fill("Web draft");
  await button(page, "Apply to draft").click();
  await expect(button(page, "Review publication")).toBeEnabled();
  expect(writes).toHaveLength(0);
});

test("builder previews and publishes a section with a typed default", async ({ page }) => {
  const writes = await setup(page);
  await page.goto(url);
  await page.getByText("Edit in builder").click();
  await button(page, "Form").click();
  const editor = page.locator("#developer-values");
  await button(editor, "Edit").click();
  await button(editor, "+ Add section").click();
  await editor.getByLabel("Section title").fill("Autoscaling");
  await editor.getByLabel("Expanded by default").check();
  await button(editor, "+ Add field").click();
  await editor.getByPlaceholder(/values path/).fill("autoscaling.enabled");
  await editor.getByLabel("Field type").selectOption("boolean");
  await editor.getByLabel("Default value").selectOption("false");
  await editor.getByLabel("Field section").selectOption({ label: "Autoscaling" });
  await editor.getByText("Preview form").click();
  await expect(button(editor, "Autoscaling")).toHaveAttribute("aria-expanded", "true");
  await button(editor, "Apply to draft").click();
  await button(page, "Review publication").click();
  await button(page, "Publish template").click();
  await expect(page.getByText("Availability and deletion")).toBeVisible();
  const patch = JSON.parse(writes[0][1]);
  expect(patch.developerValueSections[0]).toMatchObject({title:"Autoscaling",expanded:true});
  expect(patch.developerValues[0]).toMatchObject({
    section: patch.developerValueSections[0].id, default:false, type:"boolean",
  });
});
