import { test, expect } from "@playwright/test";
import assert from "node:assert/strict";
test("app details preserves drafts, scopes secret reveal, and reviews configuration transfers", async ({
  page,
}) => {
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (e) => {
    errors.push(e.message);
    console.error("PAGE ERROR", e.stack);
  });
  const envs = ["staging", "production", "release-validation"].map(
    (envName, i) => ({
      envName,
      envType: i === 1 ? "prod" : "staging",
      order: i + 1,
      namespace: "voiceai",
      urls: [],
      deploy: true,
      isBase: i === 0,
      status: { phase: "healthy", available: 8, replicas: 8, components: [] },
    }),
  );
  let app = {
    name: "voiceai-lk-sh",
    project: "voiceai",
    template: { name: "web", version: "0.2.0" },
    values: {},
    secretRefs: [],
    previewsEnabled: true,
    deliveryMode: "direct",
    cd: {},
    environments: envs,
    components: [
      "web",
      "valkey-internal",
      "express-caller",
      "inbound-caller",
      "outbound-caller",
      "followup-caller",
      "retry-caller",
      "web-caller",
    ].map((name, i) => ({
      name,
      type: i > 1 ? "worker" : "web",
      template: "web",
      templateVersion: "0.2.0",
      enabledInPreview: true,
      values: {},
      envValues: {
        staging: { replicaCount: 1 },
        production: { replicaCount: 2 },
      },
      inheritAppVars: true,
      envVars: [],
    })),
  };
  let reviewReads = 0;
  let revealCalls = 0;
  const writes = [];
  const configWrites = [];
  let storedConfig = null;
  const secretWrites = [];
  let failSecretSave = false;
  await page.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (path.endsWith("/change-requests")) {
      reviewReads++;
      await route.fulfill({status:404,contentType:"application/json",body:JSON.stringify({error:"not found"})});
      return;
    }
    if (path.includes("/secrets/") && route.request().method() === "POST" && !path.endsWith("/reveal")) {
      if (failSecretSave) { await route.fulfill({status:500,contentType:"application/json",body:JSON.stringify({error:"Secret backend unavailable"})}); return; }
      secretWrites.push(route.request().postDataJSON());
    }
    let data = {
      available: false,
      stages: [],
      platform: [],
      vars: [],
      secrets: [],
    };
    if (path.endsWith("/auth/me"))
      data = { username: "maintainer", role: "project_admin" };
    else if (path.endsWith("/apps/voiceai-lk-sh")) {
      if (route.request().method() === "PATCH") writes.push(route.request().postDataJSON());
      data = {app};
    }
    else if (path.endsWith("/argocd-links")) {
      const clusters = path.includes("/production/") ? ["east", "west"] : ["dev"];
      data = clusters.flatMap(cluster => [
        {cluster, name: cluster, components:["web"], url:"https://argo.example/applications/argocd/" + cluster},
        {cluster, name: cluster+"-cache", components:["valkey-internal"], dedicated:true, url:"https://argo.example/applications/argocd/" + cluster + "-cache"},
      ]);
    }
    else if (path.includes("/environments/"))
      data = {
        environment:
          envs.find((e) => path.endsWith("/" + e.envName)) ?? envs[0],
      };
    else if (path.endsWith("/reveal")) {
      revealCalls++;
      data = { value: "fixture-secret-only" };
    } else if (path.includes("/secrets/"))
      data = path.includes("/resolved")
        ? { secrets: [] }
        : {
            keys: [{ key: "LIVEKIT_API_KEY" }, { key: "AZURE_API_KEY" }],
            secretName: "fixture",
            canReveal: true,
          };
    else if (path.includes("/resolved")) data = { vars: [], secrets: [] };
    else if (path.includes("/envconfig") || path.includes("/env-config")) {
      if (route.request().method() === "PUT") { storedConfig = route.request().postDataJSON(); configWrites.push(storedConfig); }
      data = storedConfig ?? { vars: { MODEL: "test-model", URL: "test-url" }, secretRefs: [{envKey:"TOKEN",provider:"k8s",secretName:"existing",secretKey:"token"}] };
    }
    else if (path.includes("/config-variables"))
      data = { platform: [], vars: [] };
    else if (path.includes("/values/"))
      data = { values: {}, developerValues: [], chartAvailable: true };
    else if (path.endsWith("/templates")) data = { templates: [] };
    else if (path.includes("/org"))
      data = { environments: [], teams: [], roleBindings: [] };
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(data),
    });
  });
  await page.goto("http://127.0.0.1:5188/tests/interaction.html");
  await expect(page.locator(".component-table-row")).toHaveCount(8);
  const argoApp = page.getByRole("link", {name:"ArgoCD for app"});
  await expect(argoApp).toHaveAttribute("href", "https://argo.example/applications/argocd/dev");
  await expect(argoApp).toHaveAttribute("target", "_blank");
  await expect(page.getByRole("link",{name:"ArgoCD for web"})).toHaveAttribute("href", /argocd\/dev$/);
  await expect(page.getByRole("link",{name:"ArgoCD for valkey-internal"})).toHaveAttribute("href", /dev-cache$/);
  await page.screenshot({path:test.info().outputPath("overview.png")});
  await page.getByRole("button", {name:/^production/i}).first().click();
  await page.getByRole("button",{name:"ArgoCD for valkey-internal"}).click();
  await expect(page.getByRole("link",{name:/east-cache/})).toHaveAttribute("href", /east-cache$/);
  await expect(page.getByRole("link",{name:/west-cache/})).toHaveAttribute("href", /west-cache$/);
  await page.keyboard.press("Escape");
  await page.getByRole("button", {name:/^staging/i}).first().click();
  await expect(argoApp).toHaveAttribute("href", /argocd\/dev$/);
  assert.equal(reviewReads,0, "normal app editing must not call the optional review API");
  await page
    .getByRole("button", { name: /^Values/ })
    .first()
    .click();
  let drawer = page.getByRole("dialog");
  await drawer.waitFor();
  let editor = drawer.locator(".cm-content").first();
  await editor.fill("replicaCount: 7");
  // Live status refresh must not overwrite the draft.
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await page.waitForTimeout(300);
  assert.match(await editor.innerText(), /replicaCount: 7/);
  await drawer.getByRole("button", { name: "Close component drawer" }).click();
  await page.getByRole("button",{name:"Change reviews",exact:true}).click();
  await expect(page.getByText("Reviews are disabled for this environment", {exact:false})).toBeVisible();
  assert.equal(reviewReads,1);
  assert.equal(writes.length,0,"opening disabled reviews must not save pending edits");
  await page.getByRole("button",{name:"Overview",exact:true}).click();

  await page
    .getByRole("button", { name: /^Values/ })
    .first()
    .click();
  assert.match(
    await page.getByRole("dialog").locator(".cm-content").innerText(),
    /replicaCount: 7/,
  );
  await page
    .getByRole("dialog")
    .getByLabel("Environment", { exact: true })
    .selectOption("production");
  await expect(page.getByRole("dialog").locator(".cm-content")).toContainText(
    "replicaCount: 2",
  );
  await page.getByRole("dialog").locator(".cm-content").fill("replicaCount: 9");
  await page
    .getByRole("dialog")
    .getByLabel("Environment", { exact: true })
    .selectOption("staging");
  await expect(page.getByRole("dialog").locator(".cm-content")).toContainText(
    "replicaCount: 7",
  );
  assert.match(
    await page.getByRole("dialog").locator(".cm-content").innerText(),
    /replicaCount: 7/,
  );
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close component drawer" })
    .click();
  await page
    .getByRole("button", { name: "Variables & secrets", exact: true })
    .click();
  await page.getByRole("button", {name:"Edit MODEL",exact:true}).click();
  await page.getByRole("dialog").getByLabel("Value",{exact:true}).fill("updated-model");
  await page.getByRole("button",{name:"Review change",exact:true}).click();
  await page.getByRole("button",{name:"Save change",exact:true}).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  assert.equal(configWrites[0].vars.MODEL,"updated-model");
  assert.equal(configWrites[0].vars.URL,"test-url");
  assert.equal(configWrites[0].secretRefs[0].envKey,"TOKEN");
  await page.getByRole("button", {name:"+ Add variables or secrets",exact:true}).click();
  const bulk = page.getByRole("dialog", {name:"Add variables or secrets",exact:true});
  const expand=bulk.getByRole("button",{name:"Expand",exact:true});
  const close=bulk.getByRole("button",{name:"Close component drawer"});
  for (const control of [expand,close]){
    await expect(control).toHaveCSS("white-space","nowrap");
    await expect(control).toBeInViewport();
  }
  await expand.click();
  await bulk.getByRole("button",{name:"Restore"}).click();
  const originalViewport = page.viewportSize();
  await page.setViewportSize({width:390,height:844});
  await expect(close).toBeInViewport({ratio:1});
  await expect(expand).toBeInViewport({ratio:1});
  if(process.env.BULK_SHOTS)await bulk.screenshot({path:process.env.BULK_SHOTS+"/mobile.png"});
  await page.setViewportSize(originalViewport);
  if(process.env.BULK_SHOTS)await bulk.screenshot({path:process.env.BULK_SHOTS+"/project.png"});
  await bulk.getByLabel("Key 1",{exact:true}).fill("NEW_KEY");
  await bulk.getByLabel("Value 1",{exact:true}).fill("new-value");
  await bulk.getByRole("button",{name:"+ Add",exact:true}).click();
  await bulk.getByLabel("Key 2",{exact:true}).fill("NEW_TOKEN");
  await bulk.getByLabel("Value 2",{exact:true}).fill("private-value");
  await bulk.getByLabel("Secret 2",{exact:true}).check();
  failSecretSave = true;
  await bulk.getByRole("button",{name:"Save 2 changes to staging",exact:true}).click();
  await expect(bulk.getByRole("alert")).toContainText("1 keys saved");
  await expect(bulk.getByLabel("Key 1",{exact:true})).toHaveValue("NEW_TOKEN");
  assert.equal(configWrites.length,2);
  failSecretSave = false;
  await bulk.getByRole("button",{name:"Save 1 changes to staging",exact:true}).click();
  await expect(bulk.getByRole("status")).toContainText("saved to staging");
  assert.equal(configWrites.length,2,"retry must not resubmit saved variables");
  assert.deepEqual(secretWrites,[{entries:{NEW_TOKEN:"private-value"}}]);
  await bulk.getByRole("button",{name:"Close component drawer"}).click();
  await page
    .getByRole("button", { name: "Reveal LIVEKIT_API_KEY", exact: true })
    .click();
  await expect(
    page.getByText("fixture-secret-only", { exact: true }),
  ).toHaveCount(1);
  assert.equal(revealCalls, 1);
  await page.getByRole("button", {name:"Hide LIVEKIT_API_KEY", exact:true}).click();
  await page.screenshot({path:test.info().outputPath("configuration.png")});
  await page.getByRole("button", {name:"Reveal LIVEKIT_API_KEY", exact:true}).click();
  await page
    .getByRole("button", { name: "production only", exact: true })
    .click();
  await expect(
    page.getByText("fixture-secret-only", { exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "staging only", exact: true }).click();
  await page
    .getByRole("textbox", { name: "Search variables and secrets", exact: true })
    .fill("LIVEKIT");
  assert.equal(
    await page
      .getByRole("button", { name: "Reveal AZURE_API_KEY", exact: true })
      .count(),
    0,
  ); // hidden production scope only
  await page.getByRole("button", { name: "Overview", exact: true }).click();
  await page
    .getByRole("button", { name: /^Values/ })
    .first()
    .click();
  assert.match(
    await page.getByRole("dialog").locator(".cm-content").innerText(),
    /replicaCount: 7/,
  );
  await page.screenshot({ path: test.info().outputPath("drawer.png") });
  await page.getByRole("dialog").getByRole("button", {name: "Component settings", exact: true}).click();
  await expect(page.getByRole("dialog").getByRole("button", {name: "Component settings", exact: true})).toHaveAttribute("aria-pressed", "true");
  await page.getByRole("dialog").getByRole("button", {name: "Values", exact: true}).first().click();
  await expect(page.getByRole("dialog").locator(".cm-content").first()).toContainText("replicaCount: 7");

  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close component drawer" })
    .click();
  await page
    .getByRole("button", { name: "Manage components", exact: true })
    .click();
  assert.equal(
    await page
      .getByText("Include in release validation", { exact: true })
      .count(),
    8,
  );
  await page.screenshot({ path: test.info().outputPath("manage.png") });
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close component drawer" })
    .click();
  await page
    .getByRole("button", { name: "Compare environments", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Compare saved configuration" })
    .click();
  await page.getByRole("checkbox").first().check();
  await page.getByRole("button", { name: "Review 1 changes" }).click();
  assert.equal(
    await page
      .getByRole("button", { name: "Save 1 changes to production" })
      .count(),
    1,
  );
  await page.screenshot({ path: test.info().outputPath("compare.png") });
  app.components[0].envValues.production = {replicaCount: 5};
  await page.getByRole("button", {name:"Save 1 changes to production"}).click();
  await expect(page.getByRole("status")).toContainText("target changed since comparison");
  assert.equal(writes.length,0);
  await page.getByRole("button", {name:"Compare saved configuration"}).click();
  await page.getByRole("checkbox").first().check();
  await page.getByRole("button", {name:"Review 1 changes"}).click();
  await page.getByRole("button", {name:"Save 1 changes to production"}).click();
  await expect(page.getByRole("status")).toContainText("Selected configuration saved to production");
  assert.deepEqual(writes,[{envComponentValues:{production:{web:{replicaCount:1}}}}]);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Overview", exact: true }).click();
  await page
    .getByRole("button", { name: /^Values/ })
    .first()
    .click();
  const box = await page.getByRole("dialog").boundingBox();
  assert.ok(box.x >= 0 && box.x + box.width <= 390);

  await page.getByRole("dialog").getByRole("button",{name:"Close component drawer"}).click();
  await page.setViewportSize({width:1440,height:1000});
  await page.getByRole("button",{name:/^Values/}).nth(1).click();
  await page.getByRole("dialog").locator(".cm-content").fill("replicaCount: 4");
  await page.getByRole("dialog").getByRole("button",{name:"Close component drawer"}).click();
  await expect(page.getByRole("region",{name:"Pending service changes"})).toContainText("3 pending changes across 2 services");
  const pending = page.getByRole("region",{name:"Pending service changes"});
  await pending.getByLabel("Review changes before saving").check();
  await pending.getByRole("button",{name:"Review changes (3)"}).click();
  const reviewDialog = page.getByRole("dialog",{name:"Review service changes"});
  await expect(reviewDialog).toContainText("valkey-internal · staging");
  await expect(reviewDialog.getByRole("button",{name:"Keep editing"})).toBeFocused();
  const firstDiff = reviewDialog.getByRole("button",{name:"Show full YAML"}).first();
  await firstDiff.focus();
  await page.keyboard.press("Shift+Tab");
  await expect(reviewDialog.getByRole("button",{name:"Apply changes"})).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(firstDiff).toBeFocused();
  await page.screenshot({path:test.info().outputPath("shared-review.png")});
  await reviewDialog.getByRole("button",{name:"Apply changes"}).click();
  await expect(reviewDialog.getByRole("alert")).toContainText("changed since editing began");
  assert.equal(writes.length,1);
  app.components[0].envValues.production = {replicaCount:2};
  await reviewDialog.getByRole("button",{name:"Apply changes"}).click();
  await expect(reviewDialog).toHaveCount(0);
  assert.equal(writes.length,2);
  assert.deepEqual(writes[1],{envComponentValues:{staging:{web:{replicaCount:7},"valkey-internal":{replicaCount:4}},production:{web:{replicaCount:9}}}});
  await expect(page.getByRole("region",{name:"Pending service changes"})).toHaveCount(0);
  await page.getByRole("button",{name:/^Values/}).nth(1).click();
  await page.getByRole("dialog").locator(".cm-content").fill("replicaCount: 12");
  await page.getByRole("dialog").getByRole("button",{name:"Close component drawer"}).click();
  page.once("dialog",dialog=>dialog.accept());
  await pending.locator("summary").click();
  await pending.getByRole("button",{name:"Discard changes for valkey-internal · staging"}).click();
  await expect(page.getByRole("region",{name:"Pending service changes"})).toHaveCount(0);
  assert.equal(writes.length,2);
  assert.deepEqual(errors, []);
  console.log(
    "PASS: draft retention across refresh/close/environment/tab, secret hiding, management options, comparison review, mobile drawer",
  );
});
