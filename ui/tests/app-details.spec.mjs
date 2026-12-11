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
  const secretWrites = [];
  let configChanged = false;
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
      if (route.request().method() === "PUT") configWrites.push(route.request().postDataJSON());
      data = { vars: { MODEL: "test-model", URL: "test-url", ...(configChanged ? {CONCURRENT:"change"} : {}) }, secretRefs: [{envKey:"TOKEN",provider:"k8s",secretName:"existing",secretKey:"token"}] };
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
  await page.screenshot({path:test.info().outputPath("overview.png")});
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
  await expect(page.getByText("Optional reviews are not enabled", {exact:false})).toBeVisible();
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
  await page.getByRole("button", {name:"Bulk add",exact:true}).click();
  let bulk = page.getByRole("dialog", {name:"Bulk add variables or secrets",exact:true});
  await bulk.getByLabel("Paste KEY=value entries").fill('MODEL=new-model\nAPI_URL=https://example.com/?a=b\nEMPTY=');
  await bulk.getByRole("button", {name:"Review batch"}).click();
  await expect(bulk).toContainText("2 to add · 1 to replace");
  await expect(bulk).toContainText("staging");
  await page.screenshot({path:test.info().outputPath("bulk-configuration.png")});
  await bulk.getByRole("button", {name:"Save 3 variables",exact:true}).click();
  await expect(bulk).toHaveCount(0);
  assert.equal(configWrites.length,2, "batch must use one variable write");
  assert.deepEqual(configWrites[1].vars,{MODEL:"new-model", URL:"test-url", API_URL:"https://example.com/?a=b", EMPTY:""});
  assert.equal(configWrites[1].secretRefs[0].envKey,"TOKEN");

  await page.getByRole("button", {name:"Bulk add",exact:true}).click();
  bulk = page.getByRole("dialog", {name:"Bulk add variables or secrets",exact:true});
  await bulk.getByLabel("Paste KEY=value entries").fill('NEW=1\nNEW=2');
  await bulk.getByRole("button", {name:"Review batch"}).click();
  await expect(bulk.getByRole("alert")).toContainText("duplicate key NEW");
  await bulk.getByLabel("Paste KEY=value entries").fill('LIVEKIT_API_KEY=oops');
  await bulk.getByRole("button", {name:"Review batch"}).click();
  await expect(bulk.getByRole("alert")).toContainText("already exists as a secret");
  await bulk.getByLabel("Paste KEY=value entries").fill('NEW=1');
  await bulk.getByRole("button", {name:"Review batch"}).click();
  configChanged = true;
  await bulk.getByRole("button", {name:"Save 1 variable",exact:true}).click();
  await expect(bulk.getByRole("alert")).toContainText("Configuration changed");
  assert.equal(configWrites.length,2);
  configChanged = false;
  await bulk.getByRole("button", {name:"Close component drawer"}).click();

  await page.getByRole("button", {name:"Bulk add",exact:true}).click();
  bulk = page.getByRole("dialog", {name:"Bulk add variables or secrets",exact:true});
  await bulk.getByLabel("Save entries as").selectOption("secret");
  await bulk.getByLabel("Paste KEY=value entries").fill('LIVEKIT_API_KEY=batch-private-one\nSECOND_TOKEN=batch-private-two');
  await bulk.getByRole("button", {name:"Review batch"}).click();
  await expect(bulk).toContainText("1 to add · 1 to replace");
  await expect(bulk).not.toContainText("batch-private-one");
  await expect(bulk.locator("textarea")).toHaveCount(0);
  failSecretSave = true;
  await bulk.getByRole("button", {name:"Save 2 secrets",exact:true}).click();
  await expect(bulk.getByRole("alert")).toContainText("Secret backend unavailable");
  failSecretSave = false;
  await bulk.getByRole("button", {name:"Save 2 secrets",exact:true}).click();
  await expect(bulk).toHaveCount(0);
  assert.deepEqual(secretWrites,[{entries:{LIVEKIT_API_KEY:"batch-private-one",SECOND_TOKEN:"batch-private-two"}}]);
  assert.equal(revealCalls,0,"bulk editing must not reveal existing secrets");

  await page.getByRole("button", {name:"Bulk add",exact:true}).click();
  bulk = page.getByRole("dialog", {name:"Bulk add variables or secrets",exact:true});
  await bulk.getByLabel("Save entries as").selectOption("secret");
  await bulk.getByLabel("Paste KEY=value entries").fill('DRAFT=discard-me');
  await page.getByRole("button", {name:"production only",exact:true}).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.getByRole("button", {name:"staging only",exact:true}).click();
  await page.getByRole("button", {name:"Bulk add",exact:true}).click();
  bulk = page.getByRole("dialog", {name:"Bulk add variables or secrets",exact:true});
  await expect(bulk.getByLabel("Paste KEY=value entries")).toHaveValue("");
  await bulk.getByRole("button", {name:"Close component drawer"}).click();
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
  await expect(page.getByRole("region",{name:"Pending component changes"})).toContainText("3 pending changes across 2 components");
  await page.getByRole("region",{name:"Pending component changes"}).getByRole("button",{name:"Review & save (3)"}).click();
  const reviewDialog = page.getByRole("dialog",{name:"Review component changes"});
  await expect(reviewDialog).toContainText("valkey-internal · staging");
  await expect(reviewDialog.getByRole("button",{name:"Keep editing"})).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(reviewDialog.getByRole("button",{name:"Save all component changes"})).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(reviewDialog.getByRole("button",{name:"Keep editing"})).toBeFocused();
  await page.screenshot({path:test.info().outputPath("shared-review.png")});
  await reviewDialog.getByRole("button",{name:"Save all component changes"}).click();
  await expect(reviewDialog.getByRole("alert")).toContainText("changed since editing began");
  assert.equal(writes.length,1);
  app.components[0].envValues.production = {replicaCount:2};
  await reviewDialog.getByRole("button",{name:"Save all component changes"}).click();
  await expect(reviewDialog).toHaveCount(0);
  assert.equal(writes.length,2);
  assert.deepEqual(writes[1],{envComponentValues:{staging:{web:{replicaCount:7},"valkey-internal":{replicaCount:4}},production:{web:{replicaCount:9}}}});
  await expect(page.getByRole("region",{name:"Pending component changes"})).toHaveCount(0);
  await page.getByRole("button",{name:/^Values/}).nth(1).click();
  await page.getByRole("dialog").locator(".cm-content").fill("replicaCount: 12");
  await page.getByRole("dialog").getByRole("button",{name:"Close component drawer"}).click();
  page.once("dialog",dialog=>dialog.accept());
  await page.getByRole("button",{name:"Discard all",exact:true}).click();
  await expect(page.getByRole("region",{name:"Pending component changes"})).toHaveCount(0);
  assert.equal(writes.length,2);
  assert.deepEqual(errors, []);
  console.log(
    "PASS: draft retention across refresh/close/environment/tab, secret hiding, management options, comparison review, mobile drawer",
  );
});
