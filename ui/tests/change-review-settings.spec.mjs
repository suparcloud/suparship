import { test, expect } from "@playwright/test";

test("reviews reuse existing connections and show only missing access", async ({ page }) => {
  const errors=[];page.on("pageerror",e=>errors.push(e.message));
  let saved={version:"",configured:false,inherited:true,repository:"org/platform-apps",branch:"main"};
  const writes=[];let reject=false;
  await page.route("**/api/v1/**",async route=>{
    if(route.request().url().endsWith("/org/change-reviews")){
      if(route.request().method()==="PUT"){
        const body=route.request().postDataJSON();writes.push(body);
        if(reject)return route.fulfill({status:409,json:{error:"Existing GitOps connection needs Commit statuses write; update that permission in GitOps settings"}});
        saved={...saved,argoAPI:body.argoAPI,version:"1",configured:true};
      }
      return route.fulfill({json:saved});
    }
    return route.fulfill({json:{username:"alice",role:"admin"}});
  });
  await page.goto("http://127.0.0.1:5188/tests/interaction.html?org-reviews");
  await expect(page.getByText("org/platform-apps",{exact:true})).toBeVisible();
  await expect(page.locator("input,textarea")).toHaveCount(0);
  await page.getByRole("button",{name:"Check existing connections"}).click();
  await expect(page.getByRole("status")).toContainText("Existing connections verified");
  expect(writes[0]).toEqual({version:""});
  reject=true;
  await page.getByRole("button",{name:"Check existing connections"}).click();
  await expect(page.getByRole("alert")).toContainText("Commit statuses write");
  expect(writes[1]).toEqual({version:"1"});
  await expect(page.getByText(/Enable reviews in/)).toHaveCount(0);
  reject=false;
  await page.getByLabel("Authentication").selectOption("secret");
  await page.getByLabel("ArgoCD hostname").fill("argo.example.org");
  await page.getByLabel("Secret name").fill("argo-review");
  await page.getByRole("button",{name:"Check and save connection"}).click();
  await expect(page.getByRole("status")).toContainText("verified");
  expect(writes[2]).toEqual({version:"1",argoAPI:{server:"argo.example.org",existingSecret:"argo-review",tokenKey:"token"}});
  await page.reload();
  await expect(page.getByLabel("Secret name")).toHaveValue("argo-review");
  expect(errors).toEqual([]);
});

test("app enables each environment independently and keeps failed disable visible", async ({page})=>{
  const errors=[];page.on("pageerror",e=>errors.push(e.message));
  const states={};const writes=[];let reject=false;
  await page.route("**/api/v1/**",async route=>{
    const match=route.request().url().match(/environments\/(.*?)\/change-review-settings/);
    if(!match)return route.fulfill({json:{username:"alice"}});
    const env=match[1];states[env]??={version:"1",organizationConfigured:true,canEdit:true,enabled:false,scope:{project:"demo",app:"api",environment:env,valuesPath:"",argoApplication:""}};
    if(route.request().method()==="PUT"){
      writes.push(route.request().postDataJSON());
      if(reject)return route.fulfill({status:409,json:{error:"Close or reconcile the pending request first"}});
      states[env]={...writes.at(-1),version:"2"};
    }
    return route.fulfill({json:states[env]});
  });
  await page.goto("http://127.0.0.1:5188/tests/interaction.html?app-reviews");
  await page.getByLabel("Enable peer reviews for staging").check();
  await page.getByLabel("Review component").selectOption("backend");
  await page.getByLabel("GitOps values path").fill("gitops-output/envs/staging/demo/api/components/backend/values.yaml");
  await page.getByLabel("ArgoCD application name").fill("api-staging-backend");
  await page.getByRole("button",{name:"Save review enablement"}).click();
  await expect(page.getByRole("status")).toContainText("Reviews enabled");
  expect(writes[0].scope.component).toBe("backend");
  await page.getByLabel("Review environment").selectOption("prod");
  await expect(page.getByLabel("Enable peer reviews for prod")).not.toBeChecked();
  await page.getByLabel("Review environment").selectOption("staging");
  await expect(page.getByLabel("Enable peer reviews for staging")).toBeChecked();
  reject=true;await page.getByLabel("Enable peer reviews for staging").uncheck();
  await page.getByRole("button",{name:"Save review enablement"}).click();
  await expect(page.getByRole("alert")).toContainText("pending request");
  await page.getByRole("button",{name:"Reload review enablement"}).click();
  await expect(page.getByLabel("Enable peer reviews for staging")).toBeChecked();
  expect(errors).toEqual([]);
});

test("unconfigured organization links to setup without enabling app reviews",async({page})=>{
  await page.route("**/api/v1/**",route=>route.fulfill({json:{version:"",organizationConfigured:false,canEdit:true,enabled:false,scope:{}}}));
  await page.goto("http://127.0.0.1:5188/tests/interaction.html?app-reviews");
  await expect(page.getByRole("link",{name:"verify the existing connections"})).toHaveAttribute("href","/settings/org?tab=change-reviews");
  await expect(page.getByRole("button",{name:"Save review enablement"})).toBeDisabled();
});
