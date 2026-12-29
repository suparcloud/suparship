import { test, expect } from "@playwright/test";

async function setup(page, { disabled = false, failSave = false } = {}) {
  await page.route("**/api/v2/projects", route => route.fulfill({json:{projects:[{id:"project-"+"a".repeat(32),name:"crm",canManage: true, sourceProject:"crm",sourceApp:"crm",services:[]}]}}));
  const requests = [];
  const saves = [];
  await page.route("**/api/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/auth/me"))
      return route.fulfill({ json: { username: "alice", role: "org_admin" } });
    if (path.endsWith("/assistant/status"))
      return route.fulfill({
        json: {
          providers: disabled
            ? []
            : [
                { name: "openai", model: "configured-openai" },
                { name: "claude", model: "configured-claude" },
              ],
        },
      });
    if (path.endsWith("/assistant/chat")) {
      requests.push(route.request().postDataJSON());
      return route.fulfill({
        json: {
          message: "Add a replicas field while preserving existing fields.",
          proposal: {
            template: "web",
            revision: "revision-1",
            overrideRevision: "2",
            before: [
              { path: "image.repository", title: "Image", type: "string" },
            ],
            fields: [
              { path: "image.repository", title: "Image", type: "string" },
              {
                path: "replicaCount",
                title: "Replicas",
                type: "number",
                min: 1,
                max: 10,
              },
            ],
          },
        },
      });
    }
    if (path.endsWith("/assistant/template-form")) {
      saves.push(route.request().postDataJSON());
      return route.fulfill({
        status: failSave ? 409 : 200,
        json: failSave
          ? {
              error:
                "template changed since this proposal; request and review a fresh proposal",
            }
          : { saved: true },
      });
    }
    if (path === "/api/v1/templates")
      return route.fulfill({
        json: {
          templates: [
            {
              name: "web",
              title: "Web",
              version: "1",
              category: "web",
              engine: "helm",
            },
          ],
        },
      });
    if (path === "/api/v1/templates/web")
      return route.fulfill({
        json: {
          name: "web",
          title: "Web",
          version: "1",
          category: "web",
          engine: "helm",
          editable: true,
          inputs: [],
          advancedInputs: [],
          secretInputs: [],
          presets: [],
          developerValues: [],
          images: [],
          defaultValues: {},
        },
      });
    if (path.endsWith("/effective-values"))
      return route.fulfill({
        json: {
          values: {},
          developerValues: [],
          layers: [],
          chartDefaultsAvailable: true,
        },
      });
    if (path.endsWith("/org/environments"))
      return route.fulfill({ json: { environments: [{name:"staging",order:1}] } });
    if (path.endsWith("/clusters"))
      return route.fulfill({ json: { clusters: [] } });
    if (path.endsWith("/projects"))
      return route.fulfill({ json: { projects: [] } });
    return route.fulfill({ json: {} });
  });
  return { requests, saves };
}
test("general workspace retains conversations and requires review before saving a real proposal", async ({
  page,
}) => {
  const { requests, saves } = await setup(page);
  await page.goto("http://127.0.0.1:5188/assistant");
  const nav = page.getByRole("navigation");
  await expect(nav.getByRole("link", {name:"Assistant"})).toHaveText("Assistant");
  await expect(
    page.getByRole("heading", { name: "What would you like to configure?" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Context: Workspace" }).click();
  await page.getByRole("button", { name: "Template: web" }).click();
  await page
    .getByLabel("Message assistant", { exact: true })
    .fill("Add replicas to this form");
  await page.getByLabel("Model provider").selectOption("claude");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Proposed template form" }),
  ).toBeVisible();
  expect(requests[0].provider).toBe("claude");
  expect(requests[0].context.template).toBe("web");
  expect(saves).toHaveLength(0);
  await page.getByRole("button", { name: "Form preview" }).click();
  await expect(page.getByText("Preview only.", { exact: false })).toBeVisible();
  await page.getByRole("button", { name: "Review changes" }).click();
  await expect(
    page.getByRole("heading", { name: "Review template form" }),
  ).toBeVisible();
  expect(saves).toHaveLength(0);
  await page
    .getByRole("button", { name: "Save template form", exact: true })
    .click();
  await expect(page.getByRole("heading", { name: "Form saved" })).toBeVisible();
  expect(saves[0].revision).toBe("revision-1");
  expect(saves[0].fields).toHaveLength(2);
  await page.getByRole("button", { name: "New chat", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "What would you like to configure?" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Conversations" }).click();
  await page.getByRole("button", { name: /Add replicas to this form/ }).click();
  await expect(page.getByRole("heading", { name: "Form saved" })).toBeVisible();
});
test("floating widget follows page context and keeps the same conversation when expanded", async ({
  page,
}) => {
  const { requests } = await setup(page);
  await page.goto("http://127.0.0.1:5188/templates");
  await page.getByRole("button", { name: "Assistant", exact: true }).click();
  const widget = page.getByRole("region", { name: "Assistant", exact: true });
  await expect(
    widget.getByText("Help choose a template", { exact: true }),
  ).toBeVisible();
  await widget
    .getByLabel("Message assistant", { exact: true })
    .fill("How do I choose?");
  await widget.getByRole("button", { name: "Send", exact: true }).click();
  await expect(
    widget.getByText("How do I choose?", { exact: true }),
  ).toBeVisible();
  expect(requests[0].context.page).toBe("templates");
  await widget.getByRole("link", { name: "Open page" }).click();
  await expect(page).toHaveURL(/\/assistant$/);
  await expect(
    page.getByRole("log").getByText("How do I choose?", { exact: true }),
  ).toBeVisible();
});
test("stale proposal save leaves the proposal available and shows the conflict", async ({
  page,
}) => {
  await setup(page, { failSave: true });
  await page.goto("http://127.0.0.1:5188/assistant");
  await page.getByRole("button", { name: "Context: Workspace" }).click();
  await page.getByRole("button", { name: "Template: web" }).click();
  await page
    .getByLabel("Message assistant", { exact: true })
    .fill("Add replicas");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await page.getByRole("button", { name: "Review changes" }).click();
  await page
    .getByRole("button", { name: "Save template form", exact: true })
    .click();
  await expect(page.getByRole("alert")).toContainText("template changed");
  await expect(
    page.getByRole("heading", { name: "Form saved" }),
  ).not.toBeVisible();
});
test("unconfigured providers show actionable status without fake chat replies", async ({
  page,
}) => {
  await setup(page, { disabled: true });
  await page.goto("http://127.0.0.1:5188/assistant");
  await expect(page.getByRole("status")).toContainText(
    "Assistant is not configured",
  );
  await expect(
    page.getByRole("button", { name: "Send", exact: true }),
  ).not.toBeVisible();
});

test("compose directly and read formatted replies on desktop and mobile", async ({
  page,
}) => {
  await setup(page);
  const sent = [];
  await page.route("**/api/v1/assistant/chat", (route) => {
    sent.push(route.request().postDataJSON());
    return route.fulfill({
      json: {
        message:
          "Which project should the app belong to? You have access to `crm`, `voiceai`, and `platform`.\n\nTo get started, choose a **project** and tell me:\n\n1. Which environment should it run in?\n2. What kind of app are you deploying?",
      },
    });
  });
  await page.goto("http://127.0.0.1:5188/assistant");
  const input = page.getByLabel("Message assistant");
  await expect(input).toBeVisible();
  await page.getByRole("button", { name: "Help create an app" }).click();
  await expect(input).toHaveValue("Help create an app");
  await input.press("Enter");
  const log = page.getByRole("log");
  await expect(log.locator("code").first()).toHaveText("crm");
  await expect(log.locator("ol li")).toHaveCount(2);
  expect(sent[0].context.page).toBe("workspace");
  await page.setViewportSize({ width: 390, height: 760 });
  await expect(input).toBeInViewport();
  await expect(
    page.getByRole("button", { name: "Toggle navigation" }),
  ).toBeVisible();
  await input.fill("crm");
  await input.press("Shift+Enter");
  await expect(input).toHaveValue("crm\n");
  await input.press("Enter");
  await expect(log.locator("article")).toHaveCount(2);
  await expect(input).toBeInViewport();
  expect(
    await page.evaluate(() => document.body.scrollWidth),
  ).toBeLessThanOrEqual(390);
  await page.getByRole("button", { name: "New chat" }).click();
  await page.getByRole("button", { name: "Context: Workspace" }).click();
  await page.getByRole("searchbox").fill("web");
  await page.getByRole("button", { name: "Template: web" }).click();
  await expect(
    page.getByRole("button", { name: "Context: Template: web" }),
  ).toBeVisible();
});

test("a failed first message stays available for retry", async ({ page }) => {
  await setup(page);
  await page.route("**/api/v1/assistant/chat", (route) =>
    route.fulfill({ status: 503, json: { error: "Provider unavailable" } }),
  );
  await page.goto("http://127.0.0.1:5188/assistant");
  const input = page.getByLabel("Message assistant");
  await input.fill("Explain this template");
  await input.press("Enter");
  await expect(page.getByRole("alert")).toContainText("Provider unavailable");
  await expect(input).toHaveValue("Explain this template");
  await expect(
    page.getByRole("button", { name: "Send", exact: true }),
  ).toBeEnabled();
});

test("review a worker draft in the service editor without writing", async ({
  page,
}) => {
  await setup(page);
  const writes = [];
  const draft = {
    project: "crm",
    app: "crm",
    environment: "staging-eks-01",
    component: "worker",
    template: "worker",
    version: "2.0",
  };
  const environment = {
    envName: draft.environment,
    envType: "staging",
    status: { phase: "healthy", components: [] },
    urls: [],
    deploy: true,
  };
  await page.route("**/api/v1/assistant/chat", (route) =>
    route.fulfill({ json: { message: "Review this worker.", draft } }),
  );
  await page.route("**/api/v1/templates", (route) =>
    route.fulfill({
      json: {
        templates: ["web", "worker"].map((name) => ({
          name,
          title: name,
          category: name,
          version: "2.0",
          engine: "helm",
        })),
      },
    }),
  );
  await page.route("**/api/v1/projects/crm/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (route.request().method() !== "GET") writes.push(path);
    const app = {
      name: "crm",
      project: "crm",
      template: { name: "web", version: "2.0" },
      values: {},
      secretRefs: [],
      deliveryMode: "direct",
      cd: {},
      environments: [environment],
      components: [
        {
          name: "web",
          type: "web",
          template: "web",
          templateVersion: "2.0",
          values: {},
          envValues: {},
          envVars: [],
          images: [],
        },
      ],
    };
    return route.fulfill({
      json: path.endsWith("/apps/crm")
        ? { app }
        : path.includes("/environments/")
          ? { environment }
          : { keys: [], platform: [], vars: [], secrets: [], stages: [] },
    });
  });
  await page.goto("http://127.0.0.1:5188/assistant");
  const input = page.getByLabel("Message assistant");
  await input.fill("add a worker component in the crm app for staging eks 01");
  await input.press("Enter");
  await page.getByRole("link", { name: "Review service" }).click();
  const drawer = page.getByRole("dialog", { name: "Add service" });
  await expect(drawer).toBeVisible();
  await expect(drawer.locator('input[value="worker"]')).toBeVisible();
  await expect(drawer.locator('input[value="web"]')).toBeHidden();
  expect(writes).toEqual([]);
});

test("first service suggestion opens the selected template for configuration", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/api/v1/assistant/chat", (route) =>
    route.fulfill({
      json: {
        message: "Review the web template.",
        draft: { project: "crm", template: "web", version: "1" },
      },
    }),
  );
  await page.goto("http://127.0.0.1:5188/assistant");
  const input = page.getByLabel("Message assistant");
  await input.fill("create a web app in crm");
  await input.press("Enter");
  await page.getByRole("link", { name: "Configure service" }).click();
  await expect(page.getByLabel(/Service name/i).first()).toBeVisible();
});
