import { test, expect } from "@playwright/test";
import assert from "node:assert/strict";
for (const scenario of ["drawer-error","drawer-direct","multi","preview","enabled", "single-app", "disabled", "html", "unlinked", "arbitrary", "delete-all", "direct-arbitrary", "stale", "wrong-component"]) {
test(`values editor peer review: ${scenario}`, async ({page}) => {
 const proposals = [];
 const complex = {image:{tag:"v2"},args:["--verbose","--listen=8080"],nested:{list:[1,{enabled:true}],nullable:null},"literal.key":{},empty:[]};

 const errors = [];
 page.on("pageerror", error => errors.push(error.message));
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
  if (scenario === "single-app") { app.components = app.components.slice(0,1); app.envRawValues = {staging:{replicaCount:1}}; }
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
    if (path.endsWith("/draft/apply-reviewed")) {
      proposals.push(route.request().postDataJSON());
      return route.fulfill({json:{state:"merged"}});
    }
    if (path.endsWith("/services/web/preview")) return route.fulfill({status:404,json:{error:"unavailable"}});
    if (path.endsWith("/change-requests")) {
      reviewReads++;
      if (scenario === "disabled") return route.fulfill({status:404,contentType:"application/json",body:'{"error":"disabled"}'});
      if (scenario === "html") return route.fulfill({status:200,contentType:"text/html",body:"<!doctype html><html>app</html>"});
      if (route.request().method() === "POST") {
        proposals.push(route.request().postDataJSON());
        if(scenario==="multi") return route.fulfill({json:{head:"batch",checkedAt:"2026-01-01T00:00:00Z",desiredDiff:"Web and valkey changes",diff:"Live changes"}});
        if(scenario==="preview") return route.fulfill({json:{id:"draft",ready:true,head:"abc123",checkedAt:"2026-01-01T00:00:00Z",desiredDiff:'Modified Deployment/web\nBefore:\n{"replicas":1}\nProposed:\n{"replicas":3}\n\n',diff:"No live differences."}});
        return route.fulfill({status:scenario === "stale" ? 409 : 202,contentType:"application/json",body:JSON.stringify(scenario === "stale" ? {error:"saved values changed since editing began"} : {id:"request-1",state:"preparing"})});
      }
      return route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({scope:{component:scenario === "single-app" ? "" : scenario === "wrong-component" ? "worker" : "web"},identity:scenario === "unlinked" ? {} : {login:"alice"},canEdit:true,requests:[]})});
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
      if (scenario === "drawer-error" && route.request().method() === "PATCH")
        return route.fulfill({status:409,json:{error:"Save conflict"}});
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
 await expect(page.locator(".component-table-row")).toHaveCount(scenario === "single-app" ? 1 : 8);
 await page.getByRole("button",{name:/^Values/}).first().click();
 const editor = page.getByRole("dialog").locator(".cm-content");
 await editor.fill(["arbitrary","direct-arbitrary"].includes(scenario) ? JSON.stringify(complex) : scenario === "delete-all" ? "{}" : "replicaCount: 3");
 await expect(editor).toContainText(["arbitrary","direct-arbitrary"].includes(scenario) ? "v2" : scenario === "delete-all" ? "{}" : "replicaCount: 3");
 if(scenario==="drawer-error"){
   await page.getByRole("button",{name:"Save changes (1)"}).click();
   await expect(page.locator(".component-draft-bar [role=alert]")).toBeVisible();
   await expect(editor).toBeVisible();
   await expect(editor).toContainText("replicaCount: 3");
   await expect(page.getByRole("button",{name:"Save changes (1)"})).toBeEnabled();
   return;
 }
 if(scenario==="drawer-direct"){
   const drawer=page.getByRole("dialog");
   await expect(page.getByLabel("Review changes before saving")).not.toBeChecked();
   await expect(drawer.getByLabel("Review changes before saving")).toHaveCount(0);
   await expect(drawer.getByRole("button",{name:/Save changes/})).toHaveCount(0);
   await page.getByRole("button",{name:"Save changes (1)"}).click();
   await expect(drawer).toBeHidden();
   await expect(page.getByText("Values saved for staging.")).toBeVisible();
   await expect.poll(()=>writes.length).toBe(1);
   await expect(page.getByRole("dialog",{name:"Review service changes"})).toHaveCount(0);
   assert.equal(reviewReads,0);
   return;
 }
 await page.getByRole("button",{name:"Close component drawer"}).click();
 const pending=page.getByRole("region",{name:"Pending service changes"});
 const optIn=pending.getByLabel("Review changes before saving");
 await expect(optIn).not.toBeChecked();
 if (scenario==="direct-arbitrary") {
  await pending.getByRole("button",{name:"Save changes (1)"}).click();
  await expect(pending).toHaveCount(0);
  assert.deepEqual(writes,[{envComponentValues:{staging:{web:complex}}}]);
  assert.equal(reviewReads,0);
  return;
 }
 if(scenario==="multi"){
  await page.getByRole("button",{name:/^Values/}).nth(1).click();
  await editor.fill("replicaCount: 4");
  await expect(editor).toContainText("replicaCount: 4");
  await page.getByRole("button",{name:"Close component drawer"}).click();
  await optIn.check();
  await pending.getByRole("button",{name:"Review changes (2)"}).click();
  const modal=page.getByRole("dialog",{name:"Review service changes"});
  await modal.getByRole("button",{name:"Preview ArgoCD diff"}).click();
  await expect(modal).toContainText("Web and valkey changes");
  await expect(modal.getByRole("button",{name:"Apply reviewed changes"})).toHaveCount(0);
  await modal.getByRole("button",{name:"Live → proposed"}).click();
  await expect(modal).toContainText("Live changes");
  assert.equal(proposals.length,1);
  assert.equal(proposals[0].preview,true);
  assert.deepEqual(Object.fromEntries(proposals[0].components.map(c=>[c.component,c.values.replicaCount])),{web:3,"valkey-internal":4});
  await modal.getByLabel("Request peer review").check();
  await modal.getByLabel("Review title").fill("Review both");
  await modal.getByRole("button",{name:"Create review request"}).click();
  await expect(modal).toHaveCount(0);
  assert.deepEqual(proposals[1],{components:proposals[0].components,title:"Review both"});
  assert.equal(writes.length,0);
  return;
 }
 await optIn.check();
 await pending.getByRole("button",{name:"Review changes (1)"}).click();
 const dialog = page.getByRole("dialog",{name:"Review service changes"});
 const submit = dialog.getByRole("button",{name:"Create review request",exact:true});
 await expect(dialog.getByLabel("Request peer review")).not.toBeChecked();
 assert.equal(proposals.length,0);
 const previewButton = dialog.getByRole("button",{name:"Preview ArgoCD diff"});
 if (scenario === "disabled" || scenario === "html") {
  await expect(previewButton).toBeDisabled();
  await expect(dialog.getByRole("button",{name:"Check availability again"})).toBeVisible();
  await expect(dialog.getByRole("button",{name:"Apply changes"})).toBeEnabled();
 }
 if (scenario==="preview") {
  await page.setViewportSize({width:1100,height:420});
  await dialog.evaluate(el=>{el.scrollTop=0});
  await expect(previewButton).toBeInViewport({ratio:1});
  await expect(dialog).toContainText("+replicaCount: 3");
  await dialog.getByRole("button",{name:"Preview ArgoCD diff"}).click();
  await expect(dialog).toContainText("Modified Deployment/web");
  await expect(dialog).toContainText("-replicas: 1");
  await page.screenshot({path:test.info().outputPath("argo-preview.png")});
  assert.equal(proposals[0].preview,true);
  assert.equal(writes.length,0);
  await dialog.getByRole("button",{name:"Live → proposed"}).click();
  await expect(dialog).toContainText("No live differences.");
  await dialog.getByRole("button",{name:"Apply changes"}).click();
  await expect(dialog).toHaveCount(0);
  assert.deepEqual(proposals[1],{head:"abc123",compared:"2026-01-01T00:00:00Z"});
  assert.deepEqual(errors,[]);
  return;
 }
 await dialog.getByLabel("Request peer review").check();
 await expect(dialog.getByRole("button",{name:"Apply changes"})).toHaveCount(0);
 if (scenario === "unlinked" || scenario === "enabled" || scenario === "single-app" || scenario === "arbitrary" || scenario === "delete-all" || scenario === "stale") {
  await dialog.getByLabel("Review title").fill("Scale web staging");
  await expect(submit).toBeEnabled();
  if (scenario === "enabled") await page.screenshot({path:test.info().outputPath("request-review-from-values.png")});
  await submit.click();
  assert.deepEqual(proposals,[{title:"Scale web staging",values:scenario === "arbitrary" ? complex : scenario === "delete-all" ? {} : {replicaCount:3},valuesBefore:{replicaCount:1},component:scenario === "single-app" ? "" : "web"}]);
  if (["unlinked","enabled","single-app","arbitrary","delete-all"].includes(scenario)) {
   await expect(page.getByRole("status")).toContainText("Active values are unchanged");
   await expect(dialog).toHaveCount(0);
   await page.getByRole("button",{name:/^Values/}).first().click();
   await expect(page.getByRole("dialog").locator(".cm-content")).toContainText("replicaCount: 1");
  } else {
   await expect(dialog.getByRole("alert")).toContainText("saved values changed");
   await dialog.getByRole("button",{name:"Keep editing"}).click();
   await page.getByRole("button",{name:/^Values/}).first().click();
   await expect(page.getByRole("dialog").locator(".cm-content")).toContainText("replicaCount: 3");
  }
 } else {
  const messages = {disabled:"Peer reviews are not enabled",html:"unexpected response","wrong-component":"different component"};
  await expect(dialog).toContainText(messages[scenario]);
  await expect(submit).toBeDisabled();
  await dialog.getByLabel("Request peer review").uncheck();
  await expect(dialog.getByRole("button",{name:"Apply changes"})).toBeEnabled();
  assert.equal(proposals.length,0);
 }
 if (scenario === "disabled" || scenario === "html") {
  await dialog.getByRole("button",{name:"Keep editing"}).click();
  await page.getByRole("button",{name:"Change reviews",exact:true}).click();
  if (scenario === "disabled") await expect(page.getByText("Reviews are disabled for this environment",{exact:false})).toBeVisible();
  else {
   await expect(page.getByRole("alert")).toContainText("unexpected response");
   await expect(page.getByText("Loading review configuration…")).toHaveCount(0);
   await expect(page.getByRole("button",{name:"Retry loading reviews"})).toBeVisible();
  }
  await page.getByRole("button",{name:"Overview",exact:true}).click();
  await optIn.check();
 await pending.getByRole("button",{name:"Review changes (1)"}).click();
  await dialog.getByRole("button",{name:"Apply changes"}).click();
  await expect(dialog).toHaveCount(0);
  assert.deepEqual(writes,[{envComponentValues:{staging:{web:{replicaCount:3}}}}]);
 } else assert.equal(writes.length,0,"requesting review must not directly save app values");
 assert.deepEqual(errors,[]);
});
}
