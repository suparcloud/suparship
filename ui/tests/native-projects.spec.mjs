import {test, expect} from "@playwright/test";

const projectID = "project-" + "a".repeat(40);
const otherID = "project-" + "b".repeat(40);
const apiID = "svc-" + "a".repeat(40);
const workerID = "svc-" + "b".repeat(40);
const catalog = {projects:[
  {id:projectID,name:"shipnotes",sourceProject:"demo",sourceApp:"shipnotes",services:[
    {id:apiID,name:"api",kind:"web",stateful:false,enabled:true,sourceComponent:"api"},
    {id:workerID,name:"worker",kind:"worker",stateful:true,enabled:false,sourceComponent:"worker"},
  ]},
  {id:otherID,name:"shipnotes",sourceProject:"another",sourceApp:"shipnotes",services:[]},
]};
const environment = {
  envName:"staging",envType:"staging",order:1,namespace:"demo-staging",urls:[],deploy:true,isBase:true,
  status:{phase:"degraded",replicas:5,available:3,components:[
    {component:"api",phase:"healthy",replicas:2,available:2,image:"registry.test/api:one"},
    {component:"worker",phase:"degraded",replicas:3,available:1,image:"registry.test/worker:two"},
  ]},
};
const app = {
  name:"shipnotes",project:"demo",template:{name:"web",version:"1"},values:{},secretRefs:[],cd:{},previewsEnabled:true,
  status:environment.status,urls:[],
  components:[{name:"api",type:"web",template:"web",templateVersion:"1",enabledInPreview:true},{name:"worker",type:"worker",template:"worker",enabledInPreview:false}],
  environments:[environment],
};

async function mock(page,{mode="native"}={}) {
  const reads = [];
  const writes = [];
  await page.route("**/api/v1/**",route=>{
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (route.request().method() !== "GET" && !path.endsWith("/effective-values") && !path.endsWith("/values/preview")) writes.push(path);
    reads.push(path);
    if (path === "/api/v1/auth/me") return route.fulfill({json:{username:"viewer",role:"viewer"}});
    if (path === "/api/v1/projects") return route.fulfill({json:{projects:[{name:"demo"}]}});
    if (path === "/api/v1/org") return route.fulfill({json:{displayName:"Legacy organization"}});
    if (path === "/api/v1/environments") return route.fulfill({json:{environments:[]}});
    if (path === "/api/v1/projects/demo/apps") return route.fulfill({json:{project:"demo",apps:[app]}});
    if (path === "/api/v1/projects/demo/stacks") return route.fulfill({json:{stacks:[]}});
    if (path === "/api/v1/projects/demo/apps/shipnotes") return route.fulfill({json:{app}});
    if (path === "/api/v1/projects/demo/apps/shipnotes/environments/staging") return route.fulfill({json:{environment}});
    if (path.endsWith("/effective-values") || path.endsWith("/values/preview")) return route.fulfill({json:{values:{},layers:[]}});
    if (path.endsWith("/argocd-links")) return route.fulfill({json:[]});
    if (path.endsWith("/kargo/stages")) return route.fulfill({json:{stages:[]}});
    if (path.endsWith("/config-variables")) return route.fulfill({json:{platform:[],vars:[]}});
    if (path.endsWith("/envconfig/resolved")) return route.fulfill({json:{vars:[],secrets:[]}});
    if (path.endsWith("/secret-backend")) return route.fulfill({json:{available:false}});
    if (path.includes("/secrets/")) return route.fulfill({json:{keys:[],secretName:""}});
    if (path === "/api/v1/projects/demo/apps/shipnotes/logs") {
      expect(url.searchParams.get("component")).toBe("api");
      return route.fulfill({json:{logs:"api-only log"}});
    }
    return route.fulfill({json:{}});
  });
  await page.route("**/api/v2/projects",route=>{
    if (mode === "legacy") return route.fulfill({status:404,json:{error:"not available"}});
    if (mode === "forbidden") return route.fulfill({status:403,json:{error:"access denied"}});
    return route.fulfill({json:catalog});
  });
  return {reads,writes};
}

test("native dashboard uses stable project and service IDs and scoped runtime",async({page})=>{
  const {writes,reads}=await mock(page);
  await page.goto("http://127.0.0.1:5188/");
  const main=page.locator("main");
  await expect(main.getByRole("heading",{name:"Projects",exact:true})).toBeVisible();
  const first=main.locator(`a[href="/projects/${projectID}"]`);
  const second=main.locator(`a[href="/projects/${otherID}"]`);
  await expect(first).toHaveText("shipnotes");
  await expect(second).toHaveText("shipnotes");
  await expect(main.getByText("demo/shipnotes",{exact:true})).toBeVisible();
  await expect(main.getByText("another/shipnotes",{exact:true})).toBeVisible();
  await first.click();
  await expect(main.getByRole("heading",{name:"shipnotes",exact:true})).toBeVisible();
  const api=main.getByRole("link",{name:"api",exact:true});
  await expect(api).toHaveAttribute("href",`/projects/${projectID}/services/${apiID}`);
  await api.click();
  await expect(main.getByRole("heading",{name:"api",exact:true})).toBeVisible();
  await expect(main.getByText("registry.test/api:one")).toBeVisible();
  await expect(main.getByText("registry.test/worker:two")).toHaveCount(0);
  await expect(main.getByText("2/2")).toBeVisible();
  await expect(main.getByRole("link",{name:"Open legacy app"})).toHaveAttribute("href","/projects/demo/apps/shipnotes?component=api");
  await main.getByRole("button",{name:"View logs"}).click();
  await expect(main.getByText("api-only log")).toBeVisible();
  await main.getByRole("link",{name:"Open legacy app"}).click();
  await expect(page).toHaveURL(/\/projects\/demo\/apps\/shipnotes\?component=api$/);
  await expect(page.getByRole("dialog",{name:"api · staging"})).toBeVisible();
  expect(writes).toEqual([]);
  await page.goto(`http://127.0.0.1:5188/projects/${otherID}`);
  await expect(main.getByText("This project has no services.")).toBeVisible();
  await page.goto("http://127.0.0.1:5188/projects/demo");
  await expect(main.getByRole("link",{name:"New app"})).toBeVisible();
  expect(reads).toContain("/api/v1/projects/demo/apps");
});

test("v1 projects remain available when v2 is unavailable",async({page})=>{
  const {reads}=await mock(page,{mode:"legacy"});
  await page.goto("http://127.0.0.1:5188/");
  const main=page.locator("main");
  await expect(main.getByRole("heading",{name:"Legacy organization"})).toBeVisible();
  await main.getByRole("link",{name:"demo",exact:true}).click();
  await expect(main.getByRole("link",{name:"New app"})).toBeVisible();
  expect(reads).toContain("/api/v1/projects/demo/apps");
});

test("catalog authorization errors do not fall back to legacy access",async({page})=>{
  const {reads}=await mock(page,{mode:"forbidden"});
  await page.goto(`http://127.0.0.1:5188/projects/${projectID}/services/${apiID}`);
  await expect(page.getByRole("alert")).toContainText("access denied");
  expect(reads.some(path=>path.includes("/projects/"))).toBe(false);
});
