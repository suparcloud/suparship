import {test, expect} from "@playwright/test";

const projectID = "project-" + "a".repeat(32);
const otherID = "project-" + "b".repeat(32);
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
    if (path.endsWith("/runner")) return route.fulfill({json:{enrolled:false}});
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
  await page.route("**/api/v2/projects/*/previews",route=>route.fulfill({json:{previews:[]}}));
  await page.route("**/api/v2/projects",route=>{
    if (mode === "legacy") return route.fulfill({status:404,json:{error:"not available"}});
    if (mode === "forbidden") return route.fulfill({status:403,json:{error:"access denied"}});
    return route.fulfill({json:catalog});
  });
  return {reads,writes};
}

test("old bookmarks resolve by source pair and ignore stored UI preferences",async({page})=>{
  const {writes}=await mock(page);
  await page.addInitScript(()=>sessionStorage.setItem("workspace-preview","off"));
  await page.goto("http://127.0.0.1:5188/legacy-projects");
  await expect(page.locator("main a.pw-card")).toHaveCount(2);
  await expect(page.getByRole("button",{name:/Classic UI|Try new UI/})).toHaveCount(0);
  await page.goto("http://127.0.0.1:5188/projects/demo/apps/shipnotes?component=api&environment=staging");
  await expect(page).toHaveURL("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?environment=staging");
  await expect(page.getByRole("heading",{name:"api",exact:true})).toBeVisible();
  await page.goto("http://127.0.0.1:5188/projects/demo/services/api?tab=logs");
  await expect(page).toHaveURL("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=logs");
  expect(writes).toEqual([]);
});

test("missing catalog shows a retry instead of the retired dashboard",async({page})=>{
  const {reads}=await mock(page,{mode:"legacy"});
  await page.goto("http://127.0.0.1:5188/");
  await expect(page.getByRole("alert")).toContainText("requires the v2 API");
  expect(reads).not.toContain("/api/v1/projects/demo/apps");
});

test("catalog authorization errors do not fall back to legacy access",async({page})=>{
  const {reads}=await mock(page,{mode:"forbidden"});
  await page.goto(`http://127.0.0.1:5188/projects/${projectID}/services/${apiID}`);
  await expect(page.getByRole("alert")).toContainText("access denied");
  expect(reads.some(path=>path.includes("/projects/"))).toBe(false);
});

async function templateFixture(page, mode) {
  const result = await mock(page, {mode});
  const template = {
    name: "studio.worker", title: "Queue worker", category: "worker", version: "1",
    engine: "helm", secretInputs: [], inputs: [], advancedInputs: [], presets: [],
    developerValues: [{path:"replicaCount", title:"Replicas", type:"number", mirrors:["secondary.count"]}],
  };
  await page.route("**/api/v1/templates**", route => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("effective-values")) return route.fulfill({json:{
      values:{replicaCount:2},layers:["chart"],chartDefaultsAvailable:true,
    }});
    if (route.request().method() !== "GET") result.writes.push(path);
    return route.fulfill({json:path.endsWith("/templates") ? {templates:[template]} : template});
  });
  return result;
}

test("template preview and native handoff open an unpublished Service draft", async ({page}) => {
  const {writes} = await templateFixture(page, "native");
  await page.goto("http://127.0.0.1:5188/templates?target="+projectID);
  const main = page.locator("main");
  await main.getByText("Queue worker",{exact:true}).first().click();
  await main.getByRole("button",{name:"Preview",exact:true}).click();
  await expect(main.getByText("Developer preview",{exact:true})).toBeVisible();
  await main.getByRole("button",{name:"Override",exact:true}).click();
  const replicas = main.getByPlaceholder("inherited: 2");
  await replicas.fill("4");
  await replicas.blur();
  await expect(main.locator("pre").first()).toContainText("count: 4");
  await expect(main.locator("pre").first()).toContainText("replicaCount: 4");
  await expect(main.getByLabel("Target project")).toHaveValue(projectID);
  await main.getByLabel("Service name").fill("queue");
  await main.getByRole("link",{name:"Configure Service"}).click();
  await expect(page.getByRole("dialog",{name:"Add service"})).toBeVisible();
  await expect(page.locator('input[value="queue"]').first()).toBeVisible();
  expect(writes).toEqual([]);
});

test("changed template version requires a fresh choice", async ({page}) => {
  const {writes} = await templateFixture(page,"native");
  await page.goto("http://127.0.0.1:5188/projects/demo/services/new?template=studio.worker&version=0");
  await expect(page.getByText(/template is unavailable or has changed/)).toBeVisible();
  expect(writes).toEqual([]);
});

test("workspace renders native projects and scoped services for a viewer", async ({page})=>{
  const {writes}=await mock(page);
  await page.goto("http://127.0.0.1:5188/");
  const main=page.locator("main");
  await main.locator('a.pw-card[href="/projects/'+projectID+'"]').click();
  await main.locator('a[href="/projects/'+projectID+'/services/'+apiID+'"]').first().click();
  await expect(main.getByRole("heading",{name:"api",exact:true})).toBeVisible();
  await expect(main.getByText("registry.test/api:one",{exact:false}).first()).toBeVisible();
  await expect(main.getByText("registry.test/worker:two",{exact:false})).toHaveCount(0);
  expect(writes).toEqual([]);
});

test("workspace activity uses environment history and change requests",async({page})=>{
  const {writes}=await mock(page);
  await page.route("**/staging/history",route=>route.fulfill({json:{history:[{id:42,revision:"abcdef123"}]}}));
  await page.route("**/staging/change-requests",route=>route.fulfill({json:{requests:[{state:"open"}]}}));
  await page.goto("http://127.0.0.1:5188/deployments");
  await expect(page.getByText("#42 · abcdef12")).toBeVisible();
  await page.locator('a[href="/approvals"]').first().click();
  await expect(page.getByText("1 pending change")).toBeVisible();
  expect(writes).toEqual([]);
});

test("service workspace isolates cluster runtime and opens management in place", async ({page}) => {
  const {writes} = await mock(page);
  const clusters = [
    {clusterRef:"east",...environment.status,components:[
      {...environment.status.components[0],available:1,phase:"degraded",image:"registry.test/api:east"},
      environment.status.components[1],
    ]},
    {clusterRef:"west",phase:"unknown",replicas:0,available:0},
  ];
  await page.route("**/projects/demo/apps/shipnotes",route=>route.fulfill({json:{app:{
    ...app,environments:[{...environment,status:{...environment.status,clusters}}],
  }}}));
  await page.route("**/staging/history",route=>route.fulfill({json:{history:[]}}));
  const path = "/projects/"+projectID+"/services/"+apiID;
  await page.goto("http://127.0.0.1:5188"+path);
  const main = page.locator("main");
  const east = main.locator("article").filter({hasText:"east"});
  await expect(east).toContainText("1/2 ready");
  await expect(east).toContainText("registry.test/api:east");
  await expect(east).not.toContainText("worker:two");
  await expect(main.locator("article").filter({hasText:"west"})).toContainText("No replica data");
  await main.getByRole("link",{name:"Configure Service"}).click();
  const configuration=page.getByRole("dialog");
  await expect(configuration.getByText("Service configuration",{exact:true})).toBeVisible();
  await expect(configuration.getByText("Component settings",{exact:true})).toHaveCount(0);
  await configuration.getByRole("combobox",{name:"Cluster",exact:true}).selectOption("east");
  await expect(page.getByLabel("Cluster values.yaml")).toBeVisible();
  await page.keyboard.press("Escape");
  await configuration.getByRole("button",{name:"Compare environments"}).click();
  await expect(page.getByRole("dialog",{name:"Compare environments"})).toBeVisible();
  await page.keyboard.press("Escape");
  await main.getByRole("button",{name:"Manage deployment"}).click();
  await expect(main.getByRole("button",{name:"Deployments",exact:true})).toHaveAttribute("aria-pressed","true");
  await expect(main.getByText(/2 of 2 clusters need review/)).toContainText("west (unknown)");
  expect(new URL(page.url()).pathname).toBe(path);
  expect(writes).toEqual([]);
});

test("workspace cluster edits preserve neighboring targets and structured settings",async ({page})=>{
  await mock(page);
  const west={values:{cache:{enabled:true}},replicas:3};
  const east={componentValues:{api:{replicaCount:1},worker:{replicaCount:3}},values:{custom:true}};
  const payloads=[];
  await page.route("**/org/environments",r=>r.fulfill({json:{environments:[
    {name:"staging",deployMode:"all",clusterRefs:["east","west"]},
  ]}}));
  await page.route("**/projects/demo/apps/shipnotes",r=>r.fulfill({json:{app:{...app,clusterOverrides:{staging:{east,west}}}}}));
  await page.route("**/projects/demo/apps/shipnotes?async=1",r=>{
    payloads.push(r.request().postDataJSON());
    return r.fulfill({json:{app}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID);
  await page.getByRole("button",{name:"Edit east"}).click();
  const field=page.getByLabel("Cluster values.yaml");
  const publish=page.getByRole("button",{name:"Publish cluster overrides"});
  await field.fill("invalid: [");
  await expect(publish).toBeDisabled();
  await field.fill("replicaCount: 4");
  await publish.click();
  await expect(field).toHaveCount(0);
  expect(payloads).toEqual([{clusterOverrides:{staging:{east:{...east,componentValues:{...east.componentValues,api:{replicaCount:4}}},west}}}]);
});

test("workspace promotion only submits verified freight and the target",async ({page})=>{
  await mock(page);
  const payloads=[];
  await page.route("**/projects/demo/apps/shipnotes",r=>r.fulfill({json:{app:{...app,environments:[
    {...environment,release:{tag:"abc"}},{...environment,envType:"prod",envName:"production",order:2}
  ]}}}));
  await page.route("**/staging/history",r=>r.fulfill({json:{history:[]}}));
  await page.route("**/promotion-candidates?*",r=>r.fulfill({json:{available:true,releases:["tested-build"]}}));
  await page.route("**/shipnotes/promote",r=>{
    payloads.push(r.request().postDataJSON());
    return r.fulfill({json:{success:true}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=deployments");
  const promote=page.getByRole("button",{name:"Promote to production",exact:true});
  await promote.first().click();
  await expect(promote).toHaveCount(2);
  await expect(promote.last()).toBeDisabled();
  await page.getByRole("combobox",{name:/Verified release/}).selectOption("tested-build");
  await promote.last().click();
  await expect.poll(()=>payloads).toEqual([{targetEnvironment:"production",freight:"tested-build"}]);
});

test("project Add service opens a scoped creation page and an unpublished draft",async ({page})=>{
  const {writes}=await templateFixture(page,"native");
  const path="/projects/"+projectID;
  await page.goto("http://127.0.0.1:5188"+path);
  const main=page.locator("main");
  await main.getByRole("link",{name:/Add service/i}).click();
  await expect(page).toHaveURL("http://127.0.0.1:5188"+path+"/services/new");
  await page.reload();
  await expect(main.getByRole("heading",{name:"Add service"})).toBeVisible();
  const search = main.getByRole("searchbox",{name:"Search templates"});
  await search.fill("nonexistent");
  await expect(main.getByRole("status")).toContainText("No matching templates");
  await search.fill("worker");
  await main.getByText("Queue worker",{exact:true}).first().click();
  await expect(main.getByLabel("Target project")).toHaveCount(0);
  const name = main.getByLabel("Service name");
  await name.fill("api");
  await expect(main.getByText(/already has a service/)).toBeVisible();
  await expect(main.getByRole("link",{name:"Configure Service"})).toHaveCount(0);
  await name.fill("queue");
  await main.getByRole("button",{name:"Change template"}).click();
  await main.getByText("Queue worker",{exact:true}).first().click();
  await expect(name).toHaveValue("queue");
  await name.press("Enter");
  await expect(page.getByRole("dialog",{name:"Add service"})).toBeVisible();
  await expect(page.locator('input[value="queue"]').first()).toBeVisible();
  expect(new URL(page.url()).pathname).toBe(path);
  expect(writes).toEqual([]);
});

test("workspace rollback confirms cluster scope and submits only the selected freight", async ({page}) => {
  await mock(page);
  const clusters = ["east", "west"].map(clusterRef => ({clusterRef, ...environment.status}));
  await page.route("**/projects/demo/apps/shipnotes", route => route.fulfill({json:{app:{
    ...app, environments:[{...environment, status:{...environment.status, clusters}}],
  }}}));
  await page.route("**/staging/history", route => route.fulfill({json:{history:[]}}));
  await page.route("**/staging/rollback-candidates", route => route.fulfill({json:{
    available:true, candidates:[{freight:"previous-build", images:[{tag:"v1"}]}],
  }}));
  const requests = [];
  await page.route("**/staging/rollback", route => {
    requests.push(route.request().postDataJSON());
    return route.fulfill({json:{message:"queued", promotion:"rollback-1"}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=deployments");
  const button = page.getByRole("button",{name:"Roll back",exact:true});
  let message;
  page.once("dialog", dialog => {
    message = dialog.message();
    return dialog.dismiss();
  });
  await button.click();
  expect(message).toContain("demo/shipnotes · east, west");
  expect(message).toContain("Freight previous-build");
  expect(requests).toEqual([]);
  page.once("dialog", dialog => dialog.accept());
  await button.click();
  await expect.poll(() => requests).toEqual([{freight:"previous-build"}]);
});

test("runner deployment approves the reviewed service and hides Classic release actions", async ({page}) => {
  await mock(page);
  const payloads=[];
  const digest="sha256:"+"1".repeat(64);
  const service={id:apiID,name:"api",image:"registry/api",tag:"one",digest};
  const stages=["staging","prod"].map(environment=>({environment,stage:"release-"+environment,ready:true,clusters:["east","west"],services:[service]}));
  let pending;
  await page.route("**/shipnotes/runner", route=>{
    if(route.request().method()==="GET") return route.fulfill({json:{enrolled:true,stages,pending}});
    const payload=route.request().postDataJSON();
    payloads.push(payload);
    pending={...payload,id:"reviewed-operation",releaseId:"reviewed-release"};
    return route.fulfill({json:pending});
  });
  await page.route("**/shipnotes/runner/approve",route=>{
    pending=undefined;
    payloads.push(route.request().postDataJSON());
    return route.fulfill({json:{id:"reviewed-operation",phase:"Submitted"}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=deployments");
  await page.getByLabel("Image tag").fill("two");
  await page.getByLabel("Image digest").fill(digest);
  await page.getByRole("button",{name:"Review release"}).click();
  await expect(page.getByText("Release reviewed-release")).toBeVisible();
  await page.reload();
  await page.getByRole("button",{name:"Resume review"}).click();
  await expect(page.getByLabel("Image tag")).toHaveValue("two");
  await expect(page.getByText("Release reviewed-release")).toBeVisible();
  await page.getByRole("button",{name:"Approve release"}).click();
  await expect(page.getByText(/Submitted · reviewed-operation/)).toBeVisible();
  expect(payloads).toEqual([{environment:"staging",serviceId:apiID,tag:"two",digest,rollback:false},{id:"reviewed-operation"}]);
  await page.getByLabel("Release environment").selectOption("prod");
  await expect(page.getByLabel("Image tag")).toHaveCount(0);
  await expect(page.getByText(/Verified in staging/)).toBeVisible();
});

test("preview links resolve the source pair",async({page})=>{
  const {writes}=await mock(page);
  await page.route("**/preview-groups",route=>route.fulfill({json:{previews:[
    {project:"demo",name:"pr-42",health:"healthy",apps:[
      {appName:"shipnotes",status:{phase:"healthy"}},
      {appName:"unmapped",status:{phase:"healthy"}}
    ]}
  ]}}));
  await page.goto("http://127.0.0.1:5188/previews");
  const main=page.locator("main");
  await expect(main.getByRole("link",{name:"shipnotes"})).toHaveAttribute("href","/projects/"+projectID+"?tab=previews");
  await expect(main.locator('a[href*="/apps/"]')).toHaveCount(0);
  await expect(main.getByText("unmapped")).toBeVisible();
  expect(writes).toEqual([]);
});

test("workspace manages services without rendering Classic component inventory",async({page})=>{
  const {writes}=await mock(page);
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"?tab=add");
  const drawer=page.getByRole("dialog",{name:"Manage services"});
  await expect(drawer).toBeVisible();
  await expect(drawer.getByRole("button",{name:"Publish services"})).toBeVisible();
  await expect(page.locator(".component-table-row")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await page.getByRole("button",{name:"Resume service draft"}).click();
  await expect(drawer).toBeVisible();
  expect(writes).toEqual([]);
});

test("project previews isolate creation from release actions", async ({page}) => {
  const {writes} = await mock(page);
  await page.goto("http://127.0.0.1:5188/projects/" + projectID + "?tab=previews");
  const main = page.locator("main");
  await expect(main.getByRole("heading", {name:"Preview environments"})).toBeVisible();
  await expect(main.getByRole("button", {name:/Sync to Git|Promote|Suspend/})).toHaveCount(0);
  await main.getByRole("button", {name:"Create preview", exact:true}).click();
  await expect(main.getByRole("heading", {name:"Create preview environment"})).toBeVisible();
  expect(writes).toEqual([]);
});

test("service metrics distinguish missing usage from measured zero", async ({page}) => {
  const {writes} = await mock(page);
  await page.route("**/apps/shipnotes/resources?*", route => {
    const params = new URL(route.request().url()).searchParams;
    expect(params.get("component")).toBe("api");
    expect(params.get("environment")).toBe("staging");
    const requests = {cpuMilli:100,memoryBytes:134217728};
    return route.fulfill({json:[
      {cluster:"east",pods:2,requests,usage:{cpuMilli:0,memoryBytes:1048576}},
      {cluster:"west",pods:2,requests},
    ]});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=metrics");
  const charts=page.getByRole("region",{name:"Resource charts"});
  await expect(charts.getByText("0 mCPU",{exact:true})).toBeVisible();
  await expect(charts.getByText("128 MiB",{exact:true})).toHaveCount(2);
  await expect(charts.getByText("Unavailable",{exact:true})).toHaveCount(2);
  expect(writes).toEqual([]);
});

test("project settings disclose source access and isolate release controls", async ({page}) => {
  const {writes} = await mock(page);
  await page.route("**/projects/demo/rbac", route => route.fulfill({json:{
    project:"demo",roleBindings:[{group:"operations",role:"viewer",project:"demo"}],
  }}));
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"?tab=settings");
  const main=page.locator("main");
  await main.locator("summary").filter({hasText:"Access"}).first().click();
  await expect(main.getByText("operations",{exact:true})).toBeVisible();
  await main.getByText("Deployments",{exact:true}).first().click();
  await expect(main.getByRole("table",{name:"Service releases"})).toBeVisible();
  expect(writes).toEqual([]);
});

test("service trends aggregate cluster samples and preserve missing intervals", async ({page}) => {
  const {writes}=await mock(page);
  const ranges=[];
  await page.route("**/apps/shipnotes/resources?*",route=>{
    ranges.push(new URL(route.request().url()).searchParams.get("range"));
    return route.fulfill({json:["east","west"].map((cluster,i)=>{
      const usage={cpuMilli:i+2,memoryBytes:1048576};
      return {cluster,usage,restarts:i,history:[100,115,200,215].map(at=>({at,usage,restarts:i}))};
    })});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=metrics");
  const chart=page.getByRole("region",{name:"Resource charts"});
  await expect(chart.getByText("5 mCPU",{exact:true})).toBeVisible();
  await expect(chart.getByRole("img",{name:"CPU usage trend"}).locator("polyline")).toHaveCount(2);
  const slider=chart.getByRole("slider",{name:"CPU usage sample"});
  await expect(slider).toHaveAttribute("aria-valuetext",/east 2 mCPU, west 3 mCPU/);
  for(const range of ["15m","6h","24h"]){
    await chart.getByRole("button",{name:range,exact:true}).click();
    await expect(slider).toBeVisible();
    expect(ranges[ranges.length-1]).toBe(range);
  }
  await page.locator("main").getByText("Overview",{exact:true}).first().click();
  await expect(chart.getByRole("img")).toHaveCount(3);
  await expect(chart.getByRole("slider")).toHaveCount(0);
  expect(writes).toEqual([]);
});

test("project settings require a reviewed migration before changing ownership", async ({page}) => {
  await mock(page);
  await page.route("**/api/v1/auth/me", route => route.fulfill({json:{username:"admin", role:"org_admin"}}));
  const actions = [];
  await page.route("**/api/v1/org/migrations/demo/shipnotes", route => {
    const body = route.request().postDataJSON();
    actions.push(body);
    return route.fulfill({json:body.action === "plan" ? {
      state:{owner:"classic"}, review:"reviewed", blockers:[],
      inventory:{services:catalog.projects[0].services, environments:[{name:"staging"}]},
      layout:{target:body.target||"shipnotes",branches:["main","shipnotes-staging"],values:2,native:false}
    } : {owner:"services"}});
  });
  await page.goto(`http://127.0.0.1:5188/projects/${projectID}?tab=settings`);
  await page.getByRole("button", {name:"Migrate to project"}).click();
  const dialog = page.getByRole("dialog", {name:"Project migration"});
  await expect(dialog).toContainText("shipnotes-staging");
  expect(actions).toEqual([{action:"plan"}]);
  await dialog.getByLabel("Target project name").fill("notes-platform");
  await expect(dialog.getByText("Confirm migration")).toHaveCount(0);
  await dialog.getByText("Review migration").click();
  await expect(dialog).toContainText("notes-platform/services/");
  expect(actions[1]).toEqual({action:"plan",target:"notes-platform"});
  await dialog.getByRole("button", {name:"Confirm migration"}).click();
  await expect(dialog).toContainText("Project migrated");
  expect(actions[2]).toEqual({action:"migrate",review:"reviewed",target:"notes-platform"});
});

for (const isolated of [false,true]) test(`native project can ${isolated?"combine":"split"} service Applications`, async ({page}) => {
  await mock(page);
  await page.route("**/api/v1/auth/me", route => route.fulfill({json:{username:"admin", role:"org_admin"}}));
  const actions = [];
  await page.route("**/api/v1/org/migrations/demo/shipnotes", route => {
    const body = route.request().postDataJSON();
    actions.push(body);
    return route.fulfill({json:body.action === "plan" ? {
      state:{owner:"services"}, review:"reviewed", blockers:[],
      inventory:{services:catalog.projects[0].services, environments:[{name:"staging"}]},
      layout:{target:body.target||"shipnotes",branches:["main","shipnotes-staging"],values:2,native:true,isolated,canUpgrade:!isolated}
    } : {owner:"services"}});
  });
  await page.goto(`http://127.0.0.1:5188/projects/${projectID}?tab=settings`);
  await page.getByRole("button", {name:"Migrate to project"}).click();
  const dialog = page.getByRole("dialog", {name:"Project migration"});
  await expect(dialog).toContainText("shipnotes-staging");
  expect(actions).toEqual([{action:"plan"}]);
  await dialog.getByRole("button",{name:isolated?"Restore shared Applications":"Separate service Applications"}).click();
  await expect(dialog).toContainText(isolated?"Shared Applications restored":"Project migrated");
  expect(actions[1]).toEqual({action:isolated?"combine":"migrate",review:"reviewed",target:"shipnotes"});
});

for (const dedicated of [false,true]) test(`native project can ${dedicated?"restore":"adopt"} Argo identity`, async ({page}) => {
  await mock(page);
  await page.route("**/api/v1/auth/me", route => route.fulfill({json:{username:"admin", role:"org_admin"}}));
  const actions = [];
  await page.route("**/api/v1/org/migrations/demo/shipnotes", route => {
    const body = route.request().postDataJSON();
    actions.push(body);
    return route.fulfill({json:body.action === "plan" ? {
      state:{owner:"services"}, review:"reviewed", blockers:[],
      inventory:{services:catalog.projects[0].services, environments:[{name:"staging"}]},
      layout:{target:body.target||"shipnotes",branches:["main","shipnotes-staging"],values:2,native:true,isolated:true,dedicated}
    } : {owner:"services"}});
  });
  await page.goto(`http://127.0.0.1:5188/projects/${projectID}?tab=settings`);
  await page.getByRole("button", {name:"Migrate to project"}).click();
  const dialog = page.getByRole("dialog", {name:"Project migration"});
  await expect(dialog).toContainText("shipnotes-staging");
  expect(actions).toEqual([{action:"plan"}]);
  await dialog.getByRole("button",{name:dedicated?"Restore original Argo CD identity":"Use dedicated AppProject"}).click();
  await expect(dialog).toContainText(dedicated?"Original Argo CD identity restored":"Dedicated AppProject activated");
  expect(actions[1]).toEqual({action:dedicated?"restoreIdentity":"dedicate",review:"reviewed",target:"shipnotes"});
});

test("ArgoCD links cover project targets and isolate service clusters",async({page})=>{
  await mock(page);
  const targets = ["east-api","west-api","east-worker"].map(name=>{
    const [cluster,service]=name.split("-");
    return {cluster,name,url:"https://argo.example/applications/argocd/"+name,components:[service],dedicated:true};
  });
  await page.route("**/projects/demo/apps/shipnotes/environments/staging/argocd-links",route=>route.fulfill({json:targets}));
  const project="http://127.0.0.1:5188/projects/"+projectID;
  await page.goto(project+"?tab=deployments");
  await page.getByRole("button",{name:"ArgoCD for project"}).click({timeout:6000});
  for(const target of targets) await expect(page.locator('a[href="'+target.url+'"]')).toBeVisible();
  await page.goto(project+"/services/"+apiID+"?tab=deployments");
  await page.getByRole("button",{name:"ArgoCD for api"}).click({timeout:6000});
  await expect(page.locator('a[href^="https://argo.example/"]')).toHaveCount(2);
  await expect(page.locator('a[href$="/east-worker"]')).toHaveCount(0);
});

test("project preview can be created and deleted from the workspace", async ({page}) => {
  await mock(page);
  const path = "/api/v2/projects/"+projectID;
  let preview;
  const calls = [];
  await page.route("**" + path + "/previews**", route => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === "GET") return route.fulfill({json:{previews:preview ? [preview] : []}});
    if (!url.pathname.startsWith(path+"/previews")) return route.fallback();
    calls.push([req.method(),url.pathname,req.headers()["x-suparship-workspace"]]);
    if (req.method() === "POST") {
      preview = {...environment,name:req.postDataJSON().name,envType:"preview",namespace:"demo-pr-42"};
      return route.fulfill({status:201,json:preview});
    }
    preview = undefined;
    return route.fulfill({status:204});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"?tab=previews");
  const main = page.locator("main");
  await main.getByText("Trigger a project preview from CI").click();
  await expect(main.locator("pre").filter({hasText:path+"/previews"})).not.toContainText("X-Suparship-Workspace");
  await main.getByRole("button",{name:"Create preview",exact:true}).click();
  await main.locator("#preview-name").fill("pr-42");
  await main.getByRole("button",{name:"Create",exact:true}).click();
  await expect(main.getByText("pr-42",{exact:true})).toBeVisible({timeout:4000});
  await main.getByTitle("Delete preview").click();
  await main.getByRole("button",{name:"Yes",exact:true}).click();
  await expect(main.getByText("No preview environments")).toBeVisible();
  expect(calls).toEqual([["POST",path+"/previews",undefined],["DELETE",path+"/previews/pr-42",undefined]]);
});

test("empty project links to first service and settings using its stored name", async ({page}) => {
  await mock(page);
  await page.route("**/api/v2/projects", route => route.fulfill({json: {projects: [
    {id: projectID, name: "demo", displayName: "Demo project", sourceProject: "demo", services: []},
  ]}}));
  await page.goto("http://127.0.0.1:5188/");
  const main = page.locator("main");
  await main.locator(`a[href="/projects/${projectID}"]`).first().click();
  await expect(main.getByRole("link", {name: "Project settings"})).toHaveAttribute("href", "/projects/demo/settings");
  await main.getByRole("link", {name: "Add first service"}).click();
  await expect(page).toHaveURL(/\/projects\/demo\/services\/new\?workspace=1$/);
});

test("leaving first service setup keeps the new project visible without reloading", async ({page}) => {
  await mock(page);
  let created = false;
  const project = {id: projectID, name: "fresh", sourceProject: "fresh", services: []};
  await page.route("**/api/v2/projects", route => route.fulfill({json: {projects: created ? [project] : []}}));
  await page.route("**/api/v1/projects", route => {
    if (route.request().method() === "POST") {
      created = true;
      return route.fulfill({status: 201, json: {name: "fresh"}});
    }
    return route.fulfill({json: {projects: created ? [{name: "fresh"}] : []}});
  });
  await page.goto("http://127.0.0.1:5188/");
  const main = page.locator("main");
  await main.getByRole("button", {name: "New project"}).click();
  await page.getByPlaceholder("my-project").fill("fresh");
  await page.getByRole("button", {name: "Create project"}).click();
  await expect(page).toHaveURL(/\/projects\/fresh\/services\/new\?workspace=1$/);
  await page.goBack();
  await main.locator(`a[href="/projects/${projectID}"]`).first().click({timeout: 6000});
  await expect(main.getByRole("link", {name: "Add first service"})).toHaveAttribute("href", "/projects/fresh/services/new?workspace=1");
});

test("first service uses its project as the backing app and its own service name", async ({page}) => {
  await templateFixture(page, "native");
  await page.route("**/api/v1/org/environments", route => route.fulfill({json:{environments:[{name:"production",order:1}]}}));
  let created = false;
  const fresh = {id:projectID,name:"demo",sourceProject:"demo",services:[]};
  await page.route("**/api/v2/projects",route=>route.fulfill({json:{projects:[created ?
    {...fresh,sourceApp:"demo",services:[{id:workerID,name:"queue",sourceComponent:"queue",kind:"worker"}]} : fresh]}}));
  await page.route("**/api/v1/projects/demo/apps",route=>{
    created = route.request().method() === "POST";
    return route.fulfill({json:{app:{...app,name:"demo"}}});
  });
  await page.goto("http://127.0.0.1:5188/templates?target="+projectID);
  await page.locator("main").getByText("Queue worker",{exact:true}).first().click();
  await page.getByRole("link",{name:"Configure Service"}).click();
  await page.getByLabel("Service name").fill("queue");
  await page.getByRole("button",{name:"Values", exact:true}).click();
  const editor = page.locator(".cm-content").first();
  await expect(editor).toContainText("replicaCount");
  await editor.fill("replicaCount: 5");
  await expect(editor).toContainText("replicaCount: 5");
  const request = page.waitForRequest(r => r.method() === "POST" && r.url().endsWith("/projects/demo/apps"));
  await page.getByRole("button",{name:"Create Service",exact:true}).click();
  expect((await request).postDataJSON()).toMatchObject({name:"demo",components:[{name:"queue"}],envComponentValues:{production:{queue:{replicaCount:5}}}});
  expect((await request).headers()["x-suparship-workspace"]).toBe("services");
  await expect(page).toHaveURL("http://127.0.0.1:5188/projects/"+projectID+"/services/"+workerID);
});

test("Settings deletes the only service without deleting the project", async ({page}) => {
  const {writes} = await mock(page);
  const project = {...catalog.projects[0], services:[{id:apiID,name:"api",kind:"web",enabled:true}]};
  await page.route("**/api/v2/projects",route=>route.fulfill({json:{projects:[project]}}));
  await page.route("**/projects/demo/apps/shipnotes",route=>route.fulfill({json:{app:{...app,components:[app.components[0]]}}}));
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=settings");
  const remove = page.getByRole("button",{name:"Delete service",exact:true});
  await expect(remove).toBeVisible();
  page.once("dialog", dialog => dialog.dismiss());
  await remove.click();
  expect(writes).toEqual([]);
  page.once("dialog", dialog => dialog.accept("api"));
  await remove.click();
  await expect(page).toHaveURL("http://127.0.0.1:5188/");
  expect(writes).toEqual(["/api/v1/projects/demo/apps/shipnotes/services/"+apiID]);
});

test("workspace creation pins only the chosen EKS clusters in staging and production", async ({page}) => {
  await templateFixture(page, "native");
  const environments = ["staging","production"].map((name,order)=>({
    name,order,clusterRefs:[name+"-aks",name+"-eks"],activeClusterRef:name+"-aks",deployMode:"active"
  }));
  await page.route("**/api/v1/org/environments", route => route.fulfill({json:{environments}}));
  await page.goto("http://127.0.0.1:5188/projects/demo/services/new?workspace=1&template=studio.worker&version=1");
  await page.getByLabel("Service name").fill("queue");
  const staging = page.getByRole("button",{name:"staging-eks"});
  await staging.click();
  await staging.click();
  await page.getByRole("button",{name:"Create Service",exact:true}).click();
  await expect(page.getByText(/Select at least one cluster or choose/)).toBeVisible();
  await staging.click();
  await page.getByRole("button",{name:"production-eks"}).click();
  const request = page.waitForRequest(r => r.method() === "POST" && r.url().endsWith("/projects/demo/apps"));
  await page.getByRole("button",{name:"Create Service",exact:true}).click();
  const body = (await request).postDataJSON();
  expect(body.serviceApplications).toBe(true);
  expect(body.targetClusters).toEqual({staging:["staging-eks"],production:["production-eks"]});
});
