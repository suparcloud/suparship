import { test, expect } from "@playwright/test";

for (const stale of [true, false]) {
  test("review navigation without writes, outdated = " + stale, async ({page}) => {
    const writes = [];
    const request = {
      id:"1", title:"Update rollout", state:"open", author:{user:"admin"},
      createdAt:"2026-12-01T00:00:00Z", head:"abc", ready:!stale,
      before:{replicas:1}, patch:{replicas:2},
      desiredDiff:"Modified apps/v1/Deployment/<nil>/api\nBefore:\n{}\nProposed:\n{\"replicas\":2}",
      diff:"No live differences.",
      error:stale ? "active settings changed; close and recreate the request" : "",
    };
    await page.route("**/api/v1/**", route=>{
      if(route.request().method()!=="GET") writes.push(route.request().method());
      return route.fulfill({json:route.request().url().endsWith("/change-requests")
        ? {scope:{component:"backend"},canEdit:true,identity:{user:"alice"},
           requests:[request,{...request,id:"2",title:"Old request",state:"closed",error:""}]}
        : {username:"alice",role:"admin"}});
    });
    await page.goto("http://127.0.0.1:5188/tests/interaction.html?review-inbox");
    await expect(page.getByText(stale?"Outdated":"Ready to apply",{exact:true})).toBeVisible();
    await expect(page.getByLabel("GitHub user token")).toBeHidden();
    await expect(page.getByRole("button",{name:"Apply reviewed changes"})).toHaveCount(stale?0:1);
    if(stale) await expect(page.getByRole("alert")).toContainText("historical");
    if (!stale) await expect(page.getByRole("button",{name:"Approve"})).toBeEnabled();
    await page.getByRole("button",{name:"ArgoCD diff"}).click();
    await expect(page.getByText("Modified apps/v1/Deployment/api")).toBeVisible();
    await page.getByRole("button",{name:"Live → proposed"}).click();
    await expect(page.getByText("No live differences.")).toBeVisible();
    await page.getByRole("button",{name:"Activity"}).click();
    await expect(page.getByText(/Created by admin/)).toBeVisible();
    await page.getByRole("combobox").selectOption("2");
    await expect(page.getByRole("button",{name:"Values",exact:true})).toHaveAttribute("aria-pressed","true");
    await expect(page.getByLabel("GitHub user token")).toHaveCount(0);
    expect(writes).toEqual([]);
  });
}
