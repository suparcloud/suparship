import { test, expect } from "@playwright/test";

test("organization setup verifies, preserves credentials, and displays failure", async ({ page }) => {
  const errors=[];page.on("pageerror",e=>errors.push(e.message));
  let saved={version:"",configured:false,repository:"",branch:"",eligibilityRepository:"",appID:0,installationID:0,argoServer:"",publicURL:"",privateKeyConfigured:false,webhookSecretConfigured:false,argoTokenConfigured:false};
  const writes=[];let reject=false;
  await page.route("**/api/v1/**",async route=>{
    if(route.request().url().endsWith("/org/change-reviews")){
      if(route.request().method()==="PUT"){
        const body=route.request().postDataJSON();writes.push(body);
        if(reject)return route.fulfill({status:409,json:{error:"cannot authenticate with ArgoCD"}});
        saved={...saved,...Object.fromEntries(Object.entries(body).filter(([key])=>!["privateKey","webhookSecret","argoToken"].includes(key))),version:"1",configured:true,privateKeyConfigured:true,webhookSecretConfigured:true,argoTokenConfigured:true};
      }
      return route.fulfill({json:saved});
    }
    return route.fulfill({json:{username:"alice",role:"admin"}});
  });
  await page.goto("http://127.0.0.1:5188/tests/interaction.html?org-reviews");
  for(const [label,value] of [["GitOps repository","org/gitops"],["GitOps branch","main"],["Platform apps repository","org/apps"],["ArgoCD server","argo.example.com"],["Suparship public URL","https://ship.example.com"],["GitHub App ID","1"],["GitHub installation ID","2"],["GitHub App private key (PEM)","fixture-key"],["GitHub webhook secret","fixture-secret"],["ArgoCD token","fixture-token"]])await page.getByLabel(label,{exact:true}).fill(value);
  await page.getByRole("button",{name:"Verify and save review setup"}).click();
  await expect(page.getByRole("status")).toContainText("Connections verified and saved");
  expect(writes[0].privateKey).toBe("fixture-key");
  await expect(page.getByLabel("GitHub App private key (PEM)")).toHaveValue("");
  await page.getByRole("button",{name:"Verify and save review setup"}).click();
  await expect.poll(()=>writes.length).toBe(2);expect(writes[1].argoToken).toBe("");expect(writes[1].version).toBe("1");
  reject=true;await page.getByLabel("ArgoCD token",{exact:true}).fill("replacement");
  await page.getByRole("button",{name:"Verify and save review setup"}).click();
  await expect(page.getByRole("alert")).toHaveText("cannot authenticate with ArgoCD");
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
  await expect(page.getByRole("link",{name:"configure GitHub and ArgoCD"})).toHaveAttribute("href","/settings/org?tab=change-reviews");
  await expect(page.getByRole("button",{name:"Save review enablement"})).toBeDisabled();
});
