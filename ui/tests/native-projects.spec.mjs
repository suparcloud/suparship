import {test, expect} from "@playwright/test";

const projectID = "project-" + "a".repeat(32);
const otherID = "project-" + "b".repeat(32);
const apiID = "svc-" + "a".repeat(40);
const workerID = "svc-" + "b".repeat(40);
const catalog = {projects:[
  {id:projectID,name:"shipnotes",canManage: true, canDevelop:true, sourceProject:"demo",sourceApp:"shipnotes",services:[
    {id:apiID,name:"api",kind:"web",stateful:false,enabled:true,sourceComponent:"api"},
    {id:workerID,name:"worker",kind:"worker",stateful:true,enabled:false,sourceComponent:"worker"},
  ]},
  {id:otherID,name:"shipnotes",canManage: true, canDevelop:true, sourceProject:"another",sourceApp:"shipnotes",services:[]},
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

async function templateFixture(page, mode, form = {}) {
  const result = await mock(page, {mode});
  const template = {
    name: "studio.worker", title: "Queue worker", category: "worker", version: "1",
    engine: "helm", secretInputs: [], inputs: [], advancedInputs: [], presets: [],
    developerValues: [{path:"replicaCount", title:"Replicas", type:"number", mirrors:["secondary.count"]}],
    ...form,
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

test("developer sections preserve edits and reveal missing required fields", async ({page}) => {
  await templateFixture(page, "native", {
    developerValueSections: [
      {id:"limits",title:"Limits"},
      {id:"network",title:"Networking",expanded:true},
      {id:"missing",title:"Required settings"},
    ],
    developerValues: [
      {path:"replicaCount",type:"number",default:5},
      {path:"limit",section:"limits",type:"number",default:0},
      {path:"public",section:"network",type:"boolean",default:false},
      {path:"host",section:"missing",required:true,type:"string"},
    ],
  });
  await page.goto("http://127.0.0.1:5188/templates?target="+projectID);
  const main = page.locator("main");
  await main.getByText("Queue worker",{exact:true}).first().click();
  await main.getByRole("button",{name:"Preview",exact:true}).click();
  await expect(main.getByText("2",{exact:true}).first()).toBeVisible();
  await expect(main.getByRole("button",{name:"Required settings"})).toHaveAttribute("aria-expanded","true");
  await expect(main.getByRole("button",{name:"Networking"})).toHaveAttribute("aria-expanded","true");
  await expect(main.locator("p").filter({hasText:/^false$/})).toBeVisible();
  const limits = main.getByRole("button",{name:"Limits",exact:true});
  await expect(limits).toHaveAttribute("aria-expanded","false");
  await limits.click();
  const group = limits.locator("..");
  await expect(group.getByText("0",{exact:true})).toBeVisible();
  await group.getByRole("button",{name:"Override"}).click();
  const input = group.locator("input");
  await input.fill("7");
  await limits.click();
  await expect(input).toBeHidden();
  await expect(main.locator("pre").first()).toContainText("limit: 7");
  await limits.click();
  await expect(input).toHaveValue("7");
  await group.getByTitle("Reset to default").click();
  await expect(group.getByText("0",{exact:true})).toBeVisible();
});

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
  const review=page.getByRole("button",{name:"Review promotion"});
  await expect(review).toBeDisabled();
  await page.getByRole("combobox",{name:/Verified release/}).selectOption("tested-build");
  await review.click();
  await expect(promote).toHaveCount(2);
  await promote.last().click();
  await expect.poll(()=>payloads).toEqual([{targetEnvironment:"production",freight:"tested-build"}]);
});

test("late template values preserve the service name and duplicate warning", async ({page}) => {
  await templateFixture(page, "native");
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  await page.route("**/templates/*/effective-values**", async route => {
    if (route.request().method() === "POST") await pending;
    await route.fallback();
  });
  await page.goto("http://127.0.0.1:5188/projects/" + projectID + "/services/new");
  const main = page.locator("main");
  await main.getByText("Queue worker", {exact:true}).first().click();
  await main.getByRole("button", {name:"Configure service"}).click();
  const name = main.getByLabel("Service name");
  await name.fill("api");
  release();
  await expect(main.getByRole("spinbutton", {name:"Replicas per cluster"})).toHaveValue("2");
  await expect(name).toHaveValue("api");
  await expect(main.getByText(/already has a service/)).toBeVisible();
  await name.fill("queue");
  await expect(main.getByText(/already has a service/)).toHaveCount(0);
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
  await main.getByRole("button",{name:"Configure service"}).click();
  await expect(main.getByLabel("Target project")).toHaveCount(0);
  const name = main.getByLabel("Service name");
  await name.fill("api");
  await expect(main.getByText(/already has a service/)).toBeVisible();
  await expect(main.getByRole("link",{name:"Configure Service"})).toHaveCount(0);
  await name.fill("queue");
  await main.getByRole("button",{name:"Change template"}).click();
  await main.getByText("Queue worker",{exact:true}).first().click();
  await main.getByRole("button",{name:"Configure service"}).click();
  await expect(name).toHaveValue("queue");

  await expect(page.getByRole("dialog",{name:"Add service"})).toBeVisible();
  await expect(page.locator('input[value="queue"]').first()).toBeVisible();
  expect(new URL(page.url()).pathname).toBe(path+"/services/new");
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
  let finishCreate, finishDelete;
  const creating = new Promise(resolve => { finishCreate = resolve; });
  const deleting = new Promise(resolve => { finishDelete = resolve; });
  const calls = [];
  await page.route("**" + path + "/previews**", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === "GET") return route.fulfill({json:{previews:preview ? [preview] : []}});
    if (!url.pathname.startsWith(path+"/previews")) return route.fallback();
    calls.push([req.method(),url.pathname,req.headers()["x-suparship-workspace"]]);
    if (req.method() === "POST") {
      await creating;
      preview = {...environment,name:req.postDataJSON().name,envType:"preview",namespace:"demo-pr-42"};
      return route.fulfill({status:201,json:preview});
    }
    await deleting;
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
  await expect(main.getByText("Creating preview pr-42…")).toBeVisible();
  await expect(main.locator("#preview-name")).toBeDisabled();
  finishCreate();
  await expect(main.getByText("pr-42",{exact:true})).toBeVisible({timeout:4000});
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"?tab=previews&environment=pr-42");
  await expect(page).toHaveURL(/environment=pr-42/);
  await main.getByTitle("Delete preview").click();
  await main.getByRole("button",{name:"Yes",exact:true}).click();
  await expect(main.getByText("Deleting preview pr-42…")).toBeVisible();
  await expect(main.getByTitle("Delete preview")).toBeHidden();
  finishDelete();
  await expect(main.getByText("No preview environments")).toBeVisible();
  await expect(page).toHaveURL(/\?tab=previews$/);
  await expect(main.getByText(/is unavailable/)).toHaveCount(0);
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"?tab=previews&service=api&env=pr-42");
  await expect(page).toHaveURL(/\?tab=previews&service=api$/);
  await expect(main.getByText("No preview environments")).toBeVisible();
  expect(calls).toEqual([["POST",path+"/previews",undefined],["DELETE",path+"/previews/pr-42",undefined]]);
});

test("failed preview creation keeps the form available for retry", async ({page}) => {
  await mock(page);
  await page.route("**/api/v2/projects/"+projectID+"/previews**", route =>
    route.request().method() === "POST"
      ? route.fulfill({status:409,json:{error:"Preview is locked"}})
      : route.fulfill({json:{previews:[]}}));
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"?tab=previews");
  const main = page.locator("main");
  await main.getByRole("button",{name:"Create preview",exact:true}).click();
  await main.locator("#preview-name").fill("pr-42");
  const create = main.getByRole("button",{name:"Create",exact:true});
  await create.click();
  await expect(main.getByText(/Preview is locked/)).toBeVisible();
  await expect(main.locator("#preview-name")).toHaveValue("pr-42");
  await expect(create).toBeEnabled();
  await expect(main.getByText("Creating preview pr-42…")).toHaveCount(0);
});

test("empty project links to first service and settings using its stored name", async ({page}) => {
  await mock(page);
  await page.route("**/api/v2/projects", route => route.fulfill({json: {projects: [
    {id: projectID, name: "demo", displayName: "Demo project", canManage: true, canDevelop:true, sourceProject: "demo", services: []},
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
  const project = {id: projectID, name: "fresh", canManage: true, canDevelop:true, sourceProject: "fresh", services: []};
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
  const vault=[];
  await page.route("**/services/queue/secrets/env/production",route=>{
    expect(created).toBe(true);
    vault.push(route.request().postDataJSON());
    return route.fulfill({json:{publishPending:false}});
  });
  const fresh = {id:projectID,name:"demo",canManage: true, canDevelop:true, sourceProject:"demo",services:[]};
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
  await page.getByRole("button",{name:/Variables & secrets/}).first().click();
  await page.getByRole("button",{name:"+ Add variables or secrets",exact:true}).click();
  await page.getByLabel("Key 1",{exact:true}).fill("SERVICE_TOKEN");
  await page.getByLabel("Secret 1",{exact:true}).check();
  await page.getByLabel("Value 1",{exact:true}).fill("sample-private");
  await page.getByRole("button",{name:"+ Add",exact:true}).click();
  await page.getByLabel("Key 2").fill("LOG_LEVEL");
  await page.getByLabel("Value 2").fill("info");
  await page.getByText("Review entries",{exact:true}).click();
  await page.getByText("Stage entries",{exact:true}).click();
  if(process.env.SERVICE_SHOTS)await page.screenshot({path:process.env.SERVICE_SHOTS+"/creation.png"});
  const request = page.waitForRequest(r => r.method() === "POST" && r.url().endsWith("/projects/demo/apps"));
  await page.getByRole("button",{name:"Review service",exact:true}).click();
  await page.getByRole("button",{name:"Create Service",exact:true}).click();
  expect((await request).postDataJSON()).toMatchObject({name:"demo",components:[{name:"queue"}],envComponentValues:{production:{queue:{replicaCount:5}}}});
  expect((await request).postData()).not.toContain("sample-private");
  expect((await request).postDataJSON().envComponentEnvVars.production.queue.envVars).toEqual([{name:"LOG_LEVEL",value:"info"}]);
  await expect.poll(()=>vault).toEqual([{entries:{SERVICE_TOKEN:"sample-private"}}]);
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

test("workspace creation selects multiple staging clusters and defers production", async ({page}) => {
  await templateFixture(page, "native");
  const environments = ["staging","production"].map((name,order)=>({
    name,order,clusterRefs:[name+"-aks",name+"-eks"],activeClusterRef:name+"-aks",deployMode:"active"
  }));
  await page.route("**/api/v1/org/environments", route => route.fulfill({json:{environments}}));
  await page.goto("http://127.0.0.1:5188/projects/demo/services/new?workspace=1&template=studio.worker&version=1");
  await page.getByLabel("Service name").fill("queue");
  await page.getByText("Advanced · Target clusters").click();
  await page.getByLabel("Choose clusters").check();
  await page.getByLabel(/staging-aks/).uncheck();
  await expect(page.getByText(/Select at least one cluster or choose/)).toBeVisible();
  await page.getByLabel(/staging-eks/).check();
  await page.getByLabel(/staging-aks/).check();
  await expect(page.getByText("production-eks")).toHaveCount(0);
  await page.getByRole("button",{name:"Review service"}).click();
  const request = page.waitForRequest(r => r.method() === "POST" && r.url().endsWith("/projects/demo/apps"));
  await page.getByRole("button",{name:"Create Service",exact:true}).click();
  const body = (await request).postDataJSON();
  expect(body.serviceApplications).toBe(true);
  expect(body.targetClusters).toEqual({staging:["staging-eks","staging-aks"]});
});

test("one-off promotion reviews project removals before submitting",async ({page})=>{
  const {writes}=await mock(page);
  const payloads=[];
  await page.route("**/projects/demo/apps/shipnotes",r=>r.fulfill({json:{app:{...app,environments:[
    {...environment,release:{tag:"abc"}},{...environment,isBase:false,envType:"prod",envName:"production",order:2}
  ]}}}));
  await page.route("**/api/v1/org/environments",r=>r.fulfill({json:{environments:[{name:"production",clusterRefs:["east","west"],activeClusterRef:"east"}]}}));
  await page.route("**/promotion-candidates?*",r=>r.fulfill({json:{available:true,releases:["tested-build"]}}));
  await page.route("**/shipnotes/promote",r=>{
    payloads.push(r.request().postDataJSON());
    return r.fulfill({json:{success:true}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=deployments");
  const promote=page.getByRole("button",{name:"Promote to production",exact:true});
  await promote.first().click();
  await page.getByRole("combobox",{name:/Verified release/}).selectOption("tested-build");
  await page.getByText("Advanced · Target clusters").click();
  await page.getByLabel("Choose clusters").check();
  await page.getByLabel(/east/).uncheck();
  const review=page.getByRole("button",{name:"Review promotion"});
  await expect(review).toBeDisabled();
  await page.getByLabel(/west/).check();
  await review.click();
  await expect(promote.last()).toBeDisabled();
  expect(writes).toEqual([]);
  await page.getByLabel(/Confirm removal/).check();
  await promote.last().click();
  await expect.poll(()=>payloads).toEqual([{targetEnvironment:"production",freight:"tested-build",targets:{clusters:["west"],previous:[],remember:false,confirmRemoval:true}}]);
});

test("service settings can preselect production before the first rollout",async ({page})=>{
  await mock(page);
  const changes=[];
  await page.route("**/org/environments",r=>r.fulfill({json:{environments:[{name:"production",clusterRefs:["east","west"]}]}}));
  await page.route("**/projects/demo/apps/shipnotes",r=>r.fulfill({json:{app:{...app,environments:[environment,{...environment,isBase:false,envName:"production",envType:"prod",order:2,status:{phase:"not_deployed"}}]}}}));
  await page.route("**/shipnotes?async=1",r=>{
    changes.push(r.request().postDataJSON());
    return r.fulfill({json:{app}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=settings&env=production");
  await page.getByText("Advanced · Target clusters").click();
  await page.getByLabel("Choose clusters").check();
  await page.getByLabel(/west/).check();
  await page.getByRole("button",{name:"Save deployment targets"}).click();
  await expect.poll(()=>changes).toEqual([{targetClusters:{production:["east","west"]}}]);
});

test("quick add reviews the new service and sends only base target changes",async ({page})=>{
  await templateFixture(page,"native");
  const changes=[];
  await page.route("**/org/environments",r=>r.fulfill({json:{environments:[{name:"staging",clusterRefs:["east","west"]}]}}));
  await page.route("**/shipnotes?async=1",r=>{
    changes.push(r.request().postDataJSON());
    return r.fulfill({json:{app}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/new");
  await page.getByRole("button",{name:"Quick add"}).click();
  await page.getByLabel("Service name").fill("queue");
  await page.getByLabel("Service template").selectOption("studio.worker");
  await page.getByRole("button",{name:"Configure service"}).click();
  await page.getByText("Advanced · Target clusters").click();
  await page.getByLabel("Choose clusters").check();
  await page.getByLabel(/west/).check();
  await page.getByRole("button",{name:"Review service"}).click();
  await expect(page.getByRole("heading",{name:/Review changes/})).toBeVisible();
  expect(changes).toHaveLength(0);
  await page.getByRole("button",{name:"Create service",exact:true}).click();
  await expect.poll(()=>changes.length).toBe(1);
  expect(changes[0].components.map(c=>c.name)).toEqual(["api","worker","queue"]);
  expect(changes[0].targetClusters).toEqual({staging:["east","west"]});
});

test("guided worker draft keeps form, YAML and review in sync",async({page})=>{
  const {writes}=await templateFixture(page,"native");
  await page.route("**/org/environments",r=>r.fulfill({json:{environments:[{name:"staging",clusterRefs:["east","west"]}]}}));
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/new");
  const configure=page.getByRole("button",{name:"Configure service"});
  await expect(configure).toBeDisabled();
  await page.getByRole("button",{name:/Queue worker/}).click();
  await configure.click();
  await page.getByLabel("Service name").fill("scheduler");
  const replicas=page.getByLabel("Replicas per cluster",{exact:true});
  await replicas.fill("3");
  await replicas.blur();
  await page.getByRole("button",{name:"Values",exact:true}).click();
  const yaml=page.locator(".cm-content").first();
  await expect(yaml).toContainText("replicaCount: 3");
  await expect(page.locator(".yaml-dark").first()).toBeVisible();
  await page.getByRole("button",{name:"Insert variable"}).first().click();
  await expect(page.getByLabel("Search variables")).toBeVisible();
  await page.keyboard.press("Escape");
  await yaml.fill("replicaCount: [");
  const form=page.getByRole("button",{name:"Form",exact:true});
  await expect(form).toBeDisabled();
  await yaml.fill("replicaCount: 4\ncustom: preserve");
  await form.click();
  await expect(replicas).toHaveValue("4");
  await page.getByRole("button",{name:"Review service"}).click();
  await expect(page.getByRole("heading",{name:/Review changes/})).toBeVisible();
  await expect(page.locator("pre").filter({hasText:"custom: preserve"}).first()).toBeVisible();
  await page.getByRole("button",{name:"Back",exact:true}).click();
  await expect(replicas).toHaveValue("4");
  expect(writes).toEqual([]);
});

test("migration retry reviews the workspace move without applying it", async ({page}) => {
  await mock(page);
  await page.route("**/api/v1/auth/me", route => route.fulfill({json:{username:"admin",role:"org_admin"}}));
  const actions = [];
  await page.route("**/api/v1/org/migrations/demo/shipnotes", route => {
    actions.push(route.request().postDataJSON());
    if (actions.length === 1) return route.fulfill({status:409,json:{error:"The destination is already in use. Check the existing service files or choose another target project name."}});
    return route.fulfill({json:{
      state:{owner:"classic"},review:"reviewed",blockers:[],
      inventory:{services:catalog.projects[0].services,environments:[{name:"staging"}]},
      layout:{target:"shipnotes",branches:["main"],values:2,native:false,workspace:true}
    }});
  });
  await page.goto(`http://127.0.0.1:5188/projects/${projectID}?tab=settings`);
  await page.getByRole("button",{name:"Migrate to project"}).click();
  const dialog = page.getByRole("dialog",{name:"Project migration"});
  await expect(dialog.getByRole("alert")).toContainText("already in use");
  await expect(dialog.getByText("Confirm migration")).toHaveCount(0);
  await dialog.getByText("Edit target name").click();
  await expect(dialog.getByLabel("Target project name")).toBeFocused();
  await dialog.getByText("Retry review").click();
  await expect(dialog).toContainText("demo/shipnotes/components/");
  await expect(dialog).toContainText("shipnotes/services/");
  expect(actions).toEqual([{action:"plan"},{action:"plan",target:"shipnotes"}]);
});

test("service drawer reviews values and variables together from project overview", async ({page})=>{
  await mock(page);
  const path="http://127.0.0.1:5188/projects/"+projectID;
  const payloads=[];
  await page.route(/shipnotes(\?async=1)?$/,route=>{
    if(route.request().method()!=="GET")payloads.push(route.request().postDataJSON());
    return route.fulfill({json:{app}});
  });
  await page.route("**/effective-values*",route=>route.fulfill({json:{values:{replicaCount:2,image:"ghcr.io/shipnotes/api:v1.8.2",command:"gunicorn app:main",resources:{requests:{cpu:"250m",memory:"512Mi"}}},layers:[]}}));
  await page.route("**/config-variables",route=>route.fulfill({json:{platform:["env","cluster","component","app","baseDomain"].map((k,i)=>({label:["Environment","Cluster","Service","Application","Base domain"][i],token:"((platform."+k+"))",group:"Routing"})),vars:[{token:"((vars.LOG_LEVEL))",name:"LOG_LEVEL",scope:"Project"}]}}));
  await page.route("**/envconfig/resolved*",route=>route.fulfill({json:{vars:[{key:"LOG_LEVEL",value:"info"},{key:"TZ",value:"UTC"},{key:"DATABASE_URL",isSecret:true}]}}));
  await page.goto(path);
  await page.getByRole("button",{name:"Configure api",exact:true}).click();
  const drawer=page.locator(".service-inspector:visible").first();
  await expect(drawer.getByText("Form",{exact:true})).toBeVisible();
  await drawer.getByRole("button",{name:"Close service configuration"}).click();
  await page.getByRole("button",{name:"Configure api",exact:true}).click();
  await drawer.getByText("Values",{exact:true}).click();
  const editor=drawer.locator(".cm-content").first();
  await expect(editor).toContainText("replicaCount");
  await editor.fill("replicaCount: 2\nimage: ghcr.io/shipnotes/api:v1.8.2\ncommand: gunicorn app:main\nenvironment: ");
  await drawer.getByText("Insert variable").click();
  await drawer.getByRole("button",{name:"Environment",exact:true}).click();
  await expect(drawer.getByRole("option",{name:/LOG_LEVEL/})).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(drawer).toBeVisible();
  await drawer.getByText("Insert variable").click();
  await drawer.getByLabel("Search variables").fill("platform.env");
  await page.keyboard.press("Enter");
  await expect(editor).toContainText("((platform.env))");
  await drawer.getByText("Variables & secrets",{exact:true}).click();
  await drawer.getByRole("button",{name:/Inherited from the project/}).click();
  await drawer.locator("li").filter({hasText:"LOG_LEVEL"}).getByText("Override").click();
  await drawer.getByLabel("Value for LOG_LEVEL").fill("debug");
  await drawer.getByText(/Review changes/).click();
  const review=page.getByRole("dialog",{name:"Review service changes"});
  await expect(review).toContainText("LOG_LEVEL");
  await expect(review).toContainText("platform.env");
  expect(payloads).toEqual([]);
  await review.getByText("Publish changes").click();
  await expect.poll(()=>payloads.length).toBe(1);
  expect(payloads[0]).toMatchObject({envComponentEnvVars:{staging:{api:{envVars:[{name:"LOG_LEVEL",value:"debug"}]}}},envComponentValues:{staging:{api:{environment:"((platform.env))"}}}});
  await page.goto(path+"/services/"+apiID);
  await page.getByRole("link",{name:"Configure Service"}).click();
  await expect(drawer.getByText("Form",{exact:true})).toBeVisible();
  await drawer.getByText("Variables & secrets",{exact:true}).click();
  await drawer.getByRole("button",{name:/Inherited from the project/}).click();
  await drawer.locator("li").filter({hasText:"TZ"}).getByText("Override").click();
  page.once("dialog",dialog=>dialog.accept());
  await drawer.getByRole("button",{name:"Discard",exact:true}).click();
  await expect(drawer.getByLabel("Value for TZ")).toHaveCount(0);
  await expect(drawer.getByText(/Review changes/)).toBeDisabled();
  expect(payloads).toHaveLength(1);
});

test("service variables stay accessible with hundreds of inherited keys", async ({page})=>{
  await mock(page);
  const vars=Array.from({length:337},(_,i)=>({key:"INTEGRATION_SECRET_"+i,isSecret:true}));
  await page.route("**/envconfig/resolved*",route=>route.fulfill({json:{vars}}));
  await page.goto("http://127.0.0.1:5188/projects/"+projectID);
  await page.getByRole("button",{name:"Configure api"}).click();
  const drawer=page.locator(".service-inspector:visible");
  await drawer.getByText("Variables & secrets",{exact:true}).click();
  const inherited=drawer.getByRole("button",{name:/337 secrets/});
  await expect(inherited).toHaveAttribute("aria-expanded","false");
  await expect(drawer.getByText("INTEGRATION_SECRET_336")).toHaveCount(0);
  await inherited.click();
  await drawer.getByLabel("Search project keys").fill("secret_336");
  await expect(drawer.getByText("INTEGRATION_SECRET_336")).toBeVisible();
  await expect(drawer.getByText(/Review changes/)).toBeDisabled();
  const add=drawer.getByRole("button",{name:"+ Add variables or secrets",exact:true});
  await expect(add).toBeInViewport();
  await add.click();
  await expect(drawer.getByLabel("Key 1",{exact:true})).toBeFocused();
});

test("service vault writes stay separate from variable drafts",async({page})=>{
 await mock(page);
 await page.route("**/envconfig/resolved*",route=>route.fulfill({json:{vars:[{key:"APP_TOKEN",isSecret:true},{key:"APP_PLAIN",isSecret:false}]}}));
 const writes=[];
 await page.route("**/services/api/secrets/**",route=>{
 const req=route.request();
 if(req.method()==="GET")return route.fulfill({json:{keys:[{key:req.url().endsWith("/global")?"DATABASE_URL":"QUEUE_TOKEN"}]}});
 writes.push([req.url(),req.postDataJSON()]);
 return route.fulfill({json:{publishPending:writes.length===1}});
 });
 await page.goto("http://127.0.0.1:5188/projects/"+projectID);
 await page.getByRole("button",{name:"Configure api"}).click();
 const drawer=page.locator(".service-inspector:visible");
 await drawer.getByText("Variables & secrets",{exact:true}).click();
 await drawer.getByText("Reference project secret").click();
 await expect(drawer.getByLabel("Search project keys")).toBeFocused();
 await expect(drawer.getByLabel("Include APP_TOKEN")).toBeVisible();
 await expect(drawer.getByLabel("Include APP_PLAIN")).toHaveCount(0);
 await drawer.getByRole("button",{name:/Inherited from the project/}).click();
 await drawer.getByText("+ Add variables or secrets",{exact:true}).click();
 await drawer.getByLabel("Key 1",{exact:true}).fill("WORKER_TOKEN");
 await drawer.getByLabel("Secret 1").check();
 await drawer.getByLabel("Value 1",{exact:true}).fill("sample-only");
 if(process.env.SERVICE_SHOTS)await drawer.screenshot({path:process.env.SERVICE_SHOTS+"/secret.png"});
 await drawer.getByText("Review entries",{exact:true}).click();
 await expect(drawer).not.toContainText("sample-only");
 await drawer.getByText("Apply entries",{exact:true}).click();
 await drawer.getByText("Retry publication").click();
 await expect(drawer.getByText("References published.")).toBeVisible();
 expect(writes[0][0]).toContain("/services/api/secrets/env/staging");
 expect(writes[0][1]).toEqual({entries:{WORKER_TOKEN:"sample-only"}});
 await expect(drawer.getByText(/Review changes/)).toBeDisabled();
 await drawer.getByText("+ Add variables or secrets").click();
 await drawer.getByText("Paste .env text",{exact:true}).click();
 await drawer.getByLabel("Paste KEY=value entries").fill("TOKEN=masked-sample\nLOG_LEVEL=info");
 await drawer.getByText("Add pasted entries").click();
 await drawer.getByText("Paste .env text",{exact:true}).click();
 await expect(drawer.getByLabel("Secret 1")).toBeChecked();
 await drawer.getByLabel("Secret 2").uncheck();
 await drawer.getByText("Review entries",{exact:true}).click();
 if(process.env.SERVICE_SHOTS)await drawer.screenshot({path:process.env.SERVICE_SHOTS+"/import.png"});
 await drawer.getByText("Apply entries").click();
 await expect(drawer.getByLabel("Value for LOG_LEVEL")).toHaveValue("info");
 expect(writes[2][1]).toEqual({entries:{TOKEN:"masked-sample"}});
});

test("service picker uses the visible project instead of the backing owner",async({page})=>{
  await mock(page);
  await page.route("**/api/v2/projects", route=>route.fulfill({json:{
    projects:[{...catalog.projects[0],name:"telephony"}]
  }}));
  await page.route("**/config-variables",route=>route.fulfill({json:{platform:[
    {label:"Project name",token:"((platform.projectName))",group:"Identity"},
    {label:"Service",token:"((platform.service))",group:"Identity"},
    {label:"Environment",token:"((platform.env))",group:"Identity"},
  ],vars:[]}}));
  await page.goto("http://127.0.0.1:5188/projects/"+projectID);
  await page.getByRole("button",{name:"Configure api",exact:true}).click();
  const drawer=page.locator(".service-inspector:visible").first();
  await drawer.getByText("Values",{exact:true}).click();
  const editor=drawer.locator(".cm-content").first();
  await editor.fill("name: ");
  await drawer.getByText("Insert variable").click();
  await expect(drawer.getByRole("option",{name:/Project name/})).toContainText("telephony");
  const service=drawer.getByRole("option",{name:/Service/});
  await expect(service).toContainText("api");
  await service.hover();
  if(process.env.IDENTITY_SHOTS)await drawer.screenshot({path:process.env.IDENTITY_SHOTS+"/identity.png"});
  await service.click();
  await expect(editor).toContainText("((platform.service))");
});

test("service variables shortcut and old bookmarks open the same configuration drawer", async ({page})=>{
  await mock(page);
  const path="http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID;
  await page.goto(path);
  await expect(page.getByRole("navigation",{name:"Service sections"}).getByText("Variables & secrets")).toHaveCount(0);
  const shortcut=page.getByRole("link",{name:"Variables & secrets",exact:true});
  await expect(shortcut).toBeVisible();
  if(process.env.SERVICE_SHOTS)await page.screenshot({path:process.env.SERVICE_SHOTS+"/details.png"});
  await shortcut.click();
  const drawer=page.locator(".service-inspector:visible").first();
  await expect(drawer.getByText("+ Add variables or secrets",{exact:true})).toBeVisible();
  if(process.env.SERVICE_SHOTS)await drawer.screenshot({path:process.env.SERVICE_SHOTS+"/variables.png"});
  await page.goto(path+"?tab=variables+%26+secrets&env=staging");
  await expect(drawer.getByText("+ Add variables or secrets",{exact:true})).toBeVisible();
});

test("adding a service retries secret publication without recreating it",async({page})=>{
  await templateFixture(page,"native");
  const changes=[], writes=[];
  await page.route("**/shipnotes?async=1",r=>{
    changes.push(r.request().postDataJSON());
    return r.fulfill({json:{app}});
  });
  await page.route("**/services/queue/secrets/**",r=>{
    writes.push([r.request().url().split("/").pop(),r.request().postDataJSON()]);
    return r.fulfill({json:{publishPending:writes.length===1}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/new");
  await page.getByRole("button",{name:/Queue worker/}).click();
  await page.getByRole("button",{name:"Configure service"}).click();
  await page.getByLabel("Service name").fill("queue");
  await page.getByRole("button",{name:/Variables & secrets/}).first().click();
  await page.getByText("+ Add variables or secrets",{exact:true}).click();
  await page.getByLabel("Apply to",{exact:false}).first().selectOption("global");
  await page.getByLabel("Key 1",{exact:true}).fill("SERVICE_TOKEN");
  await page.getByLabel("Value 1",{exact:true}).fill("sample-private");
  await page.getByText("Review entries",{exact:true}).click();
  await page.getByText("Stage entries",{exact:true}).click();
  await page.getByRole("button",{name:"Review service"}).click();
  await expect(page.locator("main")).not.toContainText("sample-private");
  expect(writes).toHaveLength(0);
  await page.getByRole("button",{name:"Create service",exact:true}).click();
  await page.getByRole("button",{name:"Retry secrets"}).click();
  await expect.poll(()=>writes.length).toBe(2);
  expect(writes[0]).toEqual(["global",{entries:{SERVICE_TOKEN:"sample-private"}}]);
  expect(writes[1][0]).toBe("sync");
  expect(writes[1][1]).toBeFalsy();
  expect(changes).toHaveLength(1);
  expect(JSON.stringify(changes)).not.toContain("sample-private");
});

test("service secrets remain editable when only the environment vault is available",async({page})=>{
  await mock(page);
  await page.route("**/services/api/secrets/global",route=>route.fulfill({status:503,json:{error:"Unavailable"}}));
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID);
  await page.getByRole("link",{name:"Variables & secrets",exact:true}).click();
  const drawer=page.locator(".service-inspector:visible").first();
  await expect(drawer.getByText(/Could not load secret names/)).toBeVisible();
  await drawer.getByText("+ Add variables or secrets",{exact:true}).click();
  await expect(drawer.getByLabel("Apply to")).toHaveValue("env/staging");
  await expect(drawer.locator("option[value=global]")).toBeDisabled();
});

test("single service can preview its named ArgoCD scope from the drawer", async ({page})=>{
  const {writes}=await mock(page);
  const single={...app,components:app.components.slice(0,1),envRawValues:{staging:{replicaCount:1}}};
  await page.route(/shipnotes(\?.*)?$/,route=>route.fulfill({json:{app:single}}));
  await page.route("**/effective-values*",route=>route.fulfill({json:{values:{replicaCount:1},layers:[]}}));
  const previews=[];
  await page.route("**/demo/apps/shipnotes/environments/staging/change-requests",route=>{
    if(route.request().method()==="GET")return route.fulfill({json:{scope:{component:"api"},canEdit:true,identity:{},requests:[]}});
    previews.push(route.request().postDataJSON());
    return route.fulfill({json:{argoApplication:"shipnotes-staging-api",head:"abc123de",ready:false,checkedAt:"2026-01-01T00:00:00Z",desiredDiff:'Modified Deployment/api\nBefore:\n{"replicas":1}\nProposed:\n{"replicas":3}\n\n',diff:"No live differences."}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID);
  await page.getByRole("button",{name:"Configure api",exact:true}).click();
  const drawer=page.locator(".service-inspector:visible").first();
  await drawer.getByText("Values",{exact:true}).click();
  const editor=drawer.locator(".cm-content").first();
  await expect(editor).toContainText("replicaCount");
  await editor.fill("replicaCount: 3");
  await drawer.getByText(/Review changes/).click();
  const review=page.getByRole("dialog",{name:"Review service changes"});
  const preview=review.getByRole("button",{name:"Preview ArgoCD diff"});
  await expect(preview).toBeEnabled({timeout:3000});
  if(process.env.DIFF_SHOTS)await review.screenshot({path:process.env.DIFF_SHOTS+"/review.png"});
  await review.getByText("Keep editing").click();
  const shortcut=drawer.getByRole("button",{name:"Preview ArgoCD diff"});
  await expect(shortcut).toBeInViewport();
  if(process.env.DIFF_SHOTS)await drawer.screenshot({path:process.env.DIFF_SHOTS+"/shortcut.png"});
  await shortcut.click();
  await expect(review).toContainText("Modified Deployment/api");
  await expect(review).toContainText("shipnotes-staging-api");
  await expect(review).toContainText("saves these drafts directly");
  expect(previews).toEqual([expect.objectContaining({preview:true,component:"api",valuesBefore:{replicaCount:1},values:{replicaCount:3}})]);
  expect(writes).toEqual([]);
  if(process.env.DIFF_SHOTS)await review.screenshot({path:process.env.DIFF_SHOTS+"/diff.png"});
});

test("service preview works without an environment peer review scope",async ({page})=>{
  const {writes}=await mock(page);
  await page.route("**/effective-values*",route=>route.fulfill({json:{values:{replicaCount:1},layers:[]}}));
  await page.route("**/change-requests",route=>route.fulfill({status:404,json:{error:"optional reviews are not enabled"}}));
  const drafts=[];
  await page.route("**/staging/change-requests/services/api/preview",route=>{
    if(route.request().method()==="GET")return route.fulfill({json:{previewOnly:true,scope:{component:"api"},canEdit:true,requests:[]}});
    drafts.push(route.request().postDataJSON());
    return route.fulfill({json:{argoApplication:"shipnotes-staging-api",head:"abc123de",desiredDiff:'Modified Deployment/api\nBefore:\n{"replicas":1}\nProposed:\n{"replicas":3}\n\n',diff:"No live differences."}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID);
  await page.getByRole("button",{name:"Configure api",exact:true}).click();
  const drawer=page.locator(".service-inspector:visible").first();
  await drawer.getByText("Values",{exact:true}).click();
  const editor=drawer.locator(".cm-content").first();
  await expect(editor).toContainText("replicaCount");
  await editor.fill("replicaCount: 3");
  await drawer.getByText(/Review changes/).click();
  const review=page.getByRole("dialog",{name:"Review service changes"});
  const button=review.getByRole("button",{name:"Preview ArgoCD diff"});
  await expect(button).toBeEnabled();
  await expect(review.getByLabel("Request peer review")).toHaveCount(0);
  if(process.env.DIFF_SHOTS)await review.screenshot({path:process.env.DIFF_SHOTS+"/available.png"});
  await button.click();
  await expect(review).toContainText("Modified Deployment/api");
  expect(drafts).toEqual([{component:"api",valuesBefore:{},values:{replicaCount:3}}]);
  expect(writes).toEqual([]);
  if(process.env.DIFF_SHOTS)await review.screenshot({path:process.env.DIFF_SHOTS+"/preview-only.png"});
});

test("sidebar navigation, project switcher and deployment previews", async ({page})=>{
  await mock(page);
  await page.route("**/api/v1/auth/me",r=>r.fulfill({json:{username:"Alex",role:"org_admin"}}));
  await page.route("**/api/v1/org",r=>r.fulfill({json:{displayName:"BiglySales"}}));
  await page.route("**/preview-groups",r=>r.fulfill({json:{previews:[]}}));
  await page.setViewportSize({width:1300,height:800});
  await page.goto("http://127.0.0.1:5188/projects/"+projectID);
  const sidebar=page.locator("[data-navigation] aside");
  await expect(sidebar.getByText("Projects",{exact:true})).toHaveCount(1);
  await expect(sidebar.getByText(/shipnotes|Previews/)).toHaveCount(0);
  await expect(page.getByRole("heading",{name:"shipnotes",exact:true}).first()).toBeVisible();
  const switcher=page.getByRole("button",{name:"Switch project"});
  await switcher.click();
  const input=page.getByRole("searchbox",{name:"Find a project"});
  await expect(input).toBeFocused();
  const shot=async name=>{if(process.env.DIFF_SHOTS)await page.screenshot({path:process.env.DIFF_SHOTS+"/"+name+".png"})};
  await shot("switcher");
  await input.fill("another");
  await expect(page.locator(".project-switcher a")).toHaveCount(1);
  await input.press("Escape");
  await expect(switcher).toBeFocused();
  await sidebar.getByText("Deployments").click();
  await page.getByRole("navigation",{name:"Deployment views"}).getByText("Previews").click();
  await expect(page.getByText("No preview environments")).toBeVisible();
  await shot("deployment-previews");
  await page.goBack();
  await page.goBack();
  await page.setViewportSize({width:390,height:780});
  await switcher.click();
  await expect(input).toBeInViewport();
  await shot("switch-mobile");
  await input.fill("another");
  await page.locator(".project-switcher a").click();
  await expect(page).toHaveURL(new RegExp(otherID+"$"));
});

const baseURL = "http://127.0.0.1:5188";
const projectURL = baseURL + "/projects/" + projectID;
const serviceURL = projectURL + "/services/" + apiID;

test("production survives legacy links, history and project configuration", async ({page}) => {
  await mock(page);
  const production = {...environment, envName:"production", envType:"prod", isBase:false};
  await page.route("**/projects/demo/apps/shipnotes", route => route.fulfill({json:{app:{...app,environments:[environment, production]}}}));
  await page.goto(baseURL+"/projects/demo/apps/shipnotes?component=api&environment=production");
  await expect(page.getByLabel("Service environment").locator('[aria-pressed=true]')).toContainText("production");
  const tabs = page.getByLabel("Service sections");
  await tabs.getByText("Logs").click();
  await tabs.getByText("Metrics").click();
  await page.goBack();
  await expect(page).toHaveURL(/tab=logs/);
  await expect(page.locator("main select").first()).toHaveValue("production");
  await page.setViewportSize({width:390,height:844});
  const crumb = page.getByLabel("Breadcrumb").getByText("shipnotes",{exact:true});
  await expect(crumb).toBeVisible();
  if(process.env.DIFF_SHOTS) await page.screenshot({path:process.env.DIFF_SHOTS+"/service-phone.png"});
  await crumb.click();
  await page.getByLabel("Project sections").getByText("Settings").click();
  await page.getByLabel("Project sections").getByText("Overview").click();
  await page.getByLabel("Configure api").click();
  await expect(page).toHaveURL(/env=production/);
  await expect(page.locator(".service-inspector:visible").first()).toContainText("production");
  await page.goto(serviceURL+"?env=retired");
  await expect(page.getByRole("alert")).toContainText("retired");
  await expect(page.getByText("Configure Service")).toHaveCount(0);
});

test("closed service drawer retains the draft when navigation is cancelled", async ({page}) => {
  await mock(page);
  await page.goto(projectURL);
  const drawer = page.locator(".service-inspector:visible").first();
  await page.getByLabel("Configure api").click();
  await drawer.getByText("Values",{exact:true}).click();
  await drawer.locator(".cm-content").first().fill("replicaCount: 17");
  await drawer.getByLabel("Close service configuration").click();
  const leave = page.locator("[data-navigation]").getByText("Deployments");
  const prompts = [];
  page.on("dialog", async dialog => {
    prompts.push(dialog.message());
    if(prompts.length === 1) await dialog.dismiss();
    else await dialog.accept();
  });
  await leave.click();
  expect(prompts[0]).toContain("unsaved service changes");
  await page.getByLabel("Configure api").click();
  await drawer.getByText("Values",{exact:true}).click();
  await expect(drawer.locator(".cm-content").first()).toContainText("replicaCount: 17");
  await drawer.getByLabel("Close service configuration").click();
  await leave.click();
  await expect(page).toHaveURL(baseURL+"/deployments");
  expect(prompts).toHaveLength(2);
});

test("failed approval reads never imply an empty inbox and can retry", async ({page}) => {
  await mock(page);
  await page.route("**/api/v2/projects", r => r.fulfill({json:{projects:[catalog.projects[0]]}}));
  let failed = true;
  await page.route("**/change-requests", r => r.fulfill(failed ? {status:503,json:{error:"offline"}} : {json:{requests:[]}}));
  await page.goto(baseURL+"/approvals");
  await expect(page.getByRole("alert")).toContainText("Could not load approvals");
  await expect(page.getByText("No pending changes to display")).toHaveCount(0);
  if(process.env.DIFF_SHOTS) await page.screenshot({path:process.env.DIFF_SHOTS+"/approvals-retry.png"});
  failed = false;
  await page.getByRole("button",{name:"Retry"}).click();
  await expect(page.getByText("No pending changes to display")).toBeVisible();
});

test("read-only catalog hides project and service mutations and missing routes recover", async ({page}) => {
  await mock(page);
  await page.route("**/api/v2/projects", r => r.fulfill({json:{projects:[{...catalog.projects[0],canManage:false,canDevelop:false}]}}));
  await page.goto(projectURL);
  await expect(page.getByText("Services · 2")).toBeVisible();
  await expect(page.getByLabel("Configure api")).toHaveCount(0);
  await page.goto(serviceURL+"?tab=settings&component=api");
  await expect(page.getByText("Service details",{exact:true})).toBeVisible();
  await expect(page.getByText(/Delete service|Configure Service|Edit service settings/)).toHaveCount(0);
  await expect(page.locator(".service-inspector:visible")).toHaveCount(0);
  for (const path of ["/unknown","/projects/gone"]) {
    await page.goto(baseURL+path);
    await page.getByText("Back to projects",{exact:true}).click();
    await expect(page).toHaveURL(baseURL+"/");
  }
});

test("password login restores the exact service link", async ({page}) => {
  await mock(page);
  await page.route("**/auth/me", r => r.fulfill({status:401,json:{error:"expired"}}));
  await page.route("**/auth/login", r => r.fulfill({json:{username:"Alex",role:"viewer"}}));
  const url = serviceURL+"?env=staging&tab=logs#activity";
  await page.goto(url);
  await page.locator('input[type=password]').fill("example");
  await page.getByRole("button",{name:"Sign in",exact:true}).click();
  await expect(page).toHaveURL(url);
});

test("SSO callback restores the service once in the same tab", async ({page}) => {
  await mock(page);
  let signedIn = false;
  await page.route("**/auth/me", r => signedIn ? r.fallback() : r.fulfill({status:401,json:{error:"expired"}}));
  await page.route("**/auth/providers", r => r.fulfill({json:{oidc:{enabled:true,loginURL:"/mock-sso"}}}));
  await page.route("**/mock-sso", r => {
    signedIn = true;
    return r.fulfill({status:302, headers:{location:"/"}});
  });
  const url = serviceURL+"?env=staging&tab=logs";
  await page.goto(url);
  await page.getByText("Sign in with SSO").click();
  await expect(page).toHaveURL(url);
  await expect(page.getByText("api-only log")).toBeVisible();
  await page.goto(baseURL+"/");
  await expect(page.locator("main a.pw-card")).toHaveCount(2);
});

test("service view renews the shared preview and offers project CI workflows", async ({page})=>{
  await mock(page);
  const path="/api/v2/projects/"+projectID+"/previews";
  const lease={owner:"bob",services:["api","worker"],
    timeline:{requestedAt:"2026-01-01T00:00:00Z",publishedAt:"2026-01-01T00:00:12Z",syncedAt:"2026-01-01T00:00:30Z",readyAt:"2026-01-01T00:01:12Z"},
    expiresAt:new Date(Date.now()+1800000).toISOString()};
  let extension;
  await page.route("**"+path+"**",route=>{
    if(route.request().method()==="POST"){
      expect(new URL(route.request().url()).pathname).toBe(path+"/pr-42/extend");
      extension=route.request().postDataJSON();
      lease.expiresAt=new Date(Date.now()+24*3600000).toISOString();
      return route.fulfill({json:{lease}});
    }
    return route.fulfill({json:{policy:{defaultHours:4,maxHours:96},previews:[
      {...environment,name:"pr-42",lease},
      {...environment,name:"pr-43",lease:{...lease,services:["worker"]}},
    ]}});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"?tab=previews&service=api");
  const main=page.locator("main");
  await expect(main.getByText("pr-43",{exact:true})).toHaveCount(0);
  const row=main.locator("article").filter({hasText:"pr-42"});
  await expect(row.getByText("worker",{exact:true})).toBeVisible();
  await expect(row.getByText(/0h 30m left/)).toBeVisible();
  const timeline = row.getByRole("region",{name:"Deployment timeline"});
  for(const label of ["Total · 1m 12s","Complete · 12s","Complete · 18s","Complete · 42s"]) {
    await expect(timeline.getByText(label,{exact:true})).toBeVisible();
  }
  await row.getByText("Extend lease").click();
  await expect(row.getByLabel("Hours to add")).toHaveValue("4");
  await row.getByLabel("Hours to add").fill("24");
  await row.getByText("Extend all services").click();
  await expect(row.getByText(/24h 0m left/)).toBeVisible();
  expect(extension).toEqual({duration:"24h"});
  await main.getByText("Trigger a project preview from CI").click();
  for(const [provider,trigger] of [["GitHub Actions","issue_comment"],["GitLab CI","merge_request_event"],["Gitea Actions","workflow_dispatch"]]){
    await main.getByRole("button",{name:provider}).click();
    const sample = main.locator("pre").last();
    for (const text of [trigger, "Prefer: respond-async", ".statusUrl", ".state", "request POST", "request DELETE", "succeeded)", "failed)"]) {
      await expect(sample).toContainText(text);
    }
  }
});

test("service settings save preview storage separately from stable releases", async ({page})=>{
  const {writes}=await mock(page);
  let saved;
  await page.route("**/projects/demo/apps/shipnotes",r=>r.fulfill({json:{app:{
    ...app,components:[app.components[0],{...app.components[1],template:"persistent-volume-claim"}],
    previewDependencies:{staging:[{resource:"worker",service:"api",claim:"worker",name:"uploads",mountPath:"/uploads"}]},
    previewStorage:{worker:saved?.mounts??[]},
  }}}));
  await page.route("**/api/v2/projects/"+projectID+"/preview-storage",route=>{
    saved=route.request().postDataJSON();
    return route.fulfill({json:saved});
  });
  await page.goto("http://127.0.0.1:5188/projects/"+projectID+"/services/"+apiID+"?tab=settings");
  await expect(page.getByText(/Inherited preview storage/)).toBeVisible();
  await expect(page.getByText("/uploads",{exact:true})).toBeVisible();
  await page.locator("section").filter({hasText:"Inherited preview storage"}).last().getByRole("link",{name:"worker",exact:true}).click();
  await expect(page.getByText(/Used by · staging/)).toBeVisible();
  await expect(page.getByLabel("Enable previews for this service")).toHaveCount(0);
  const form=page.locator("form").filter({hasText:"Preview storage"});
  await form.getByLabel("Storage strategy").selectOption("isolated-directory");
  await expect(form.getByText(/private directory/)).toBeVisible();
  await form.getByLabel("Storage strategy").selectOption("shared-read-write");
  await expect(form.getByText(/Every preview can change/)).toBeVisible();
  let approval;
  await page.route("**/preview-storage/approve",route=>{
    approval=route.request().postDataJSON();
    return route.fulfill({json:{approved:true}});
  });
  await page.route("**/preview-storage?*",route=>route.fulfill({json:{source:"demo/worker",driver:"efs.csi.aws.com",capacity:"5Gi",namespace:"shipnotes-previews",claim:"files",status:"Bound",...(!approval?{approvalID:"reviewed",canApprove:true,volume:"pvc-demo"}:{})}}));
  await form.getByLabel("Binding").selectOption("staging");
  await expect(form.getByText(/efs.csi.aws.com/)).toBeVisible();
  await form.getByRole("button",{name:"Approve and save preview storage"}).click();
  expect(saved).toBeUndefined();
  expect(approval).toBeUndefined();
  await form.getByLabel(/I approve preview writes/).check();
  await form.getByRole("button",{name:"Approve and save preview storage"}).click();
  await expect(form.getByRole("status")).toHaveText("Saved for new previews.");
  expect(saved).toEqual({service:"worker",approveWrites:true,mounts:[{mode:"shared-read-write",sourceEnv:"staging"}]});
  expect(approval).toEqual({service:"worker",sourceEnv:"staging",mode:"shared-read-write",approvalID:"reviewed",approveWrites:true});
  await form.getByLabel("Storage strategy").selectOption("shared-read-only");
  await form.getByLabel("Preview namespace").fill("demo-previews");
  await form.getByLabel("Existing RWX claim").fill("files");
  await form.getByRole("button",{name:"Save preview storage"}).click();
  await expect(form.getByRole("status")).toHaveText("Saved for new previews.");
  expect(saved).toEqual({service:"worker",mounts:[{mode:"shared-read-only",namespace:"demo-previews",claim:"files"}]});
  expect(writes).toEqual([]);
});

test("service settings control preview eligibility", async ({page}) => {
  await mock(page);
  let enabled = false;
  await page.route("**/projects/demo/apps/shipnotes", route => route.fulfill({json:{app:{
    ...app, previewsEnabled:enabled,
    components:app.components.map(c => ({...c, enabledInPreview:c.name==="api" && enabled})),
  }}}));
  await page.route("**/api/v2/projects/"+projectID+"/services/"+apiID+"/preview-settings", route => {
    enabled = route.request().postDataJSON().enabled;
    return route.fulfill({json:{enabled}});
  });
  const base = "http://127.0.0.1:5188/projects/"+projectID;
  const main = page.locator("main");
  await page.goto(base+"?tab=settings");
  await main.locator("summary").filter({hasText:"Environments & delivery"}).click();
  await expect(main.getByText("Previews enabled",{exact:true})).toHaveCount(0);
  await page.goto(base+"?tab=previews");
  await expect(main.getByText(/No services are enabled for previews/)).toBeVisible();
  await page.goto(base+"/services/"+apiID);
  const nav = page.getByLabel("Service sections");
  await expect(nav.getByRole("button").first()).toHaveText("Overview");
  await expect(nav.getByText(/^(Settings|Previews)$/)).toHaveCount(0);
  await main.getByRole("link",{name:"Configure Service",exact:true}).click();
  const drawer = page.locator(".service-inspector:visible");
  await drawer.getByRole("button",{name:"Settings",exact:true}).click();
  const toggle = main.getByRole("checkbox",{name:"Enable previews for this service"});
  await expect(toggle).not.toBeChecked();
  await toggle.click();
  await expect(toggle).toBeChecked();
  await expect(main.getByRole("link",{name:"Previews for api"})).toHaveAttribute("href",/tab=previews&service=api/);
  await page.goto(base+"/services/"+apiID+"?tab=settings");
  await expect(toggle).toBeChecked();
  await toggle.click();
  await expect(toggle).not.toBeChecked();
});

test("service definition stays inline and publishes through the drawer review", async ({page})=>{
  await mock(page);
  const payloads=[];
  await page.route(/shipnotes(\?async=1)?$/,route=>{
    if(route.request().method()!=="GET") payloads.push(route.request().postDataJSON());
    return route.fulfill({json:{app}});
  });
  await page.route("**/templates",route=>route.fulfill({json:{templates:[{name:"web",title:"Web",version:"1"}]}}));
  await page.goto(projectURL);
  await page.getByRole("button",{name:"Configure api",exact:true}).click();
  const drawer=page.locator(".service-inspector:visible");
  await drawer.getByRole("button",{name:"Settings",exact:true}).click();
  await expect(drawer).toHaveCount(1);
  await expect(drawer.getByLabel("Service name")).toHaveValue("api");
  await expect(drawer.getByText(/Include in previews|Edit service definition|Show all services/)).toHaveCount(0);
  await expect(drawer.getByLabel("Enable previews for this service")).toHaveCount(1);
  const validation=drawer.getByLabel("Include in release validation");
  await validation.uncheck();
  page.once("dialog",dialog=>dialog.accept());
  await drawer.getByRole("button",{name:"Discard",exact:true}).click();
  await expect(validation).toBeChecked();
  await validation.uncheck();
  await drawer.getByText("Values",{exact:true}).first().click();
  await drawer.getByRole("button",{name:"Settings",exact:true}).click();
  await expect(validation).not.toBeChecked();
  await drawer.getByRole("button",{name:/Review changes/}).click();
  const review=page.getByRole("dialog",{name:"Review service changes"});
  await expect(review).toContainText("releaseValidation");
  expect(payloads).toEqual([]);
  await review.getByText("Publish changes").click();
  await expect.poll(()=>payloads.length).toBe(1);
  expect(payloads[0].components.map(c=>[c.name,c.releaseValidationEnabled])).toEqual([["api",false],["worker",true]]);
  expect(payloads[0].envComponentValues).toBeUndefined();
  expect(payloads[0].componentImages).toBeUndefined();
});

test("preview form resolves shared PVCs by workload and base, retaining existing lease storage", async ({page})=>{
  await mock(page);
  const dep = service => ({resource:"public-uploads",service,claim:"files",name:"assets",mountPath:"/assets"});
  await page.route("**/projects/demo/apps/shipnotes",route=>route.fulfill({json:{app:{
    ...app,components:[...app.components.map(c=>({...c,enabledInPreview:true})),
      {name:"public-uploads",template:"persistent-volume-claim",enabledInPreview:false}],
    environments:[environment,{...environment,envName:"production",envType:"prod",order:2}],
    previewDependencies:{staging:[dep("api"),dep("worker"),dep("api")],
      production:[{...dep("api"),resource:"private-files"}]},
    previewStorage:{"public-uploads":[{mode:"shared-read-write"}]},
  }}}));
  await page.route("**/api/v2/projects/*/previews",r=>r.fulfill({json:{previews:[
    {...environment,name:"pr-42",baseEnv:"production",lease:{services:["api"],owner:"alice",
      expiresAt:new Date(Date.now()+3600000).toISOString(),
      storage:{api:[{...dep("api"),mode:"shared-read-only"}]}}}
  ]}}));
  await page.goto(projectURL+"?tab=previews");
  const main=page.locator("main");
  await main.getByRole("button",{name:"Create preview",exact:true}).click();
  await expect(main.getByRole("button",{name:/Delete app|Delete service/})).toHaveCount(0);
  const form=main.locator("form").filter({has:page.locator("#preview-name")});
  const storage=form.getByRole("region",{name:"Storage dependencies"});
  await expect(form.getByRole("checkbox",{name:"public-uploads"})).toHaveCount(0);
  await expect(storage.getByRole("row")).toHaveCount(2);
  await expect(storage).toContainText("api, worker");
  await expect(storage).toContainText("Shared read-write");
  await form.getByLabel("worker").uncheck();
  await expect(storage).not.toContainText("worker");
  await form.getByLabel("api").uncheck();
  await expect(storage).toHaveCount(0);
  await form.getByLabel("api").check();
  await form.getByLabel("Preview name").fill("pr-43");
  await form.getByLabel("Base env").selectOption("production");
  await expect(storage).toContainText("private-files");
  await expect(storage.getByRole("alert")).toBeVisible();
  const create=form.getByRole("button",{name:"Create",exact:true});
  await expect(create).toBeDisabled();
  await form.getByLabel("Preview name").fill("PR_42");
  await expect(storage).toContainText("Shared read-only");
  await expect(create).toBeEnabled();
});

test("service preview defaults and named redeploy overrides stay separate",async({page})=>{
  await mock(page);
  let patch,redeploy;
  const configured={...app,previewsEnabled:true,components:app.components.map(c=>({...c,enabledInPreview:true}))};
  await page.route("**/projects/demo/apps/shipnotes*",r=>{
    if(r.request().method()==="PATCH"){
      const repeat=!!patch;
      patch=r.request().postDataJSON();
      if(repeat) configured.components.find(c=>c.name==="api").previewOverrides={staging:patch.previewOverride.override};
    }
    return r.fulfill({json:{app:configured}});
  });
  await page.route("**/api/v2/projects/*/previews",r=>{
    if(r.request().method()==="POST")redeploy=r.request().postDataJSON();
    return r.fulfill({json:{previews:[{...environment,name:"pr-9",baseEnv:"staging",lease:{
      services:["api"],owner:"alice",expiresAt:new Date(Date.now()+3600000).toISOString(),
      overrides:{api:{vars:{LOG_LEVEL:"trace"}}}
    }}]}});
  });
  const base="http://127.0.0.1:5188/projects/"+projectID;
  await page.goto(base+"/services/"+apiID+"?env=staging");
  await page.getByRole("link",{name:"Configure Service",exact:true}).click();
  const drawer=page.locator(".service-inspector:visible");
  await drawer.getByRole("button",{name:"Settings",exact:true}).click();
  await drawer.getByText("Preview overrides · staging").click();
  const yaml='albIngress:\n  enabled: false\nroutes:\n  - name: internal\n    host: "((platform.routingHost))"';
  const values=drawer.getByLabel("Helm values (YAML)");
  await values.fill(yaml);
  await expect(drawer.getByText(/Unsaved changes · staging previews/)).toBeVisible();
  await drawer.getByRole("button",{name:"Save preview overrides"}).click();
  await expect(drawer.getByText(/server did not return/)).toBeVisible();
  await expect(values).toHaveValue(yaml);
  expect(patch).toEqual({previewOverride:{service:"api",baseEnv:"staging",override:{values:{albIngress:{enabled:false},routes:[{name:"internal",host:"((platform.routingHost))"}]},vars:{}}}});
  await drawer.getByRole("button",{name:/Review changes/}).click();
  await page.getByRole("button",{name:"Publish changes",exact:true}).click();
  await expect(page.getByRole("button",{name:"Publish changes",exact:true})).toHaveCount(0);
  await page.goto(base+"/services/"+apiID+"?env=staging");
  await page.getByRole("link",{name:"Configure Service",exact:true}).click();
  await drawer.getByRole("button",{name:"Settings",exact:true}).click();
  await drawer.getByText(/staging · configured/).click();
  await expect(drawer.getByText("No unsaved changes")).toBeVisible();
  await expect(values).toHaveValue(/platform.routingHost/);
  await page.goto(base+"?tab=previews");
  await page.getByRole("button",{name:"Create preview",exact:true}).click();
  const form=page.locator("form").filter({has:page.locator("#preview-name")});
  await form.getByLabel("Preview name").fill("pr-8");
  await form.getByText("Overrides for this preview only").click();
  await form.locator("summary").filter({hasText:/^api$/}).click();
  await form.locator('[name="values:api"]').fill("replicaCount: 2");
  await form.locator('[name="vars:api"]').fill('LOG_LEVEL: info');
  await form.getByRole("button",{name:"Create",exact:true}).click();
  await expect.poll(()=>redeploy?.overrides).toEqual({api:{values:{replicaCount:2},vars:{LOG_LEVEL:"info"}}});
  await page.getByText("Redeploy",{exact:true}).click();
  await page.getByText("Overrides for this preview only").click();
  await page.getByText("api · overridden").click();
  const vars=page.getByLabel("Environment variables (optional YAML)");
  await expect(vars).toHaveValue(/trace/);
  await vars.fill("");
  await page.getByRole("button",{name:"Redeploy preview"}).click();
  await expect.poll(()=>redeploy).toEqual({name:"pr-9",baseEnv:"staging",overrides:{}});
});
