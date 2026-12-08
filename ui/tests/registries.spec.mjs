import {test, expect} from '@playwright/test';
test('registry list edits in a drawer, cancels drafts and preserves other registries', async ({page}) => {
  let registries = [{id:'one',name:'Production',url:'ghcr.io',enabled:true,provider:'generic',authMode:'basic',credentialRef:'saved-reference',insecure:true}, {id:'two',url:'example.azurecr.io',enabled:false,provider:'acr',authMode:'managedIdentity'}];
  const writes=[];
  await page.route('**/api/v1/**', async route => {
    if(route.request().url().endsWith('/registries')) {
      if(route.request().method()==='PUT') {registries=route.request().postDataJSON().registries; writes.push(registries);}
      return route.fulfill({json:{registries}});
    }
    return route.fulfill({json:{user:{email:'admin@local',role:'admin'}}});
  });
  await page.goto('http://127.0.0.1:5188/tests/interaction.html?registries');
  await expect(page.getByRole('table')).toContainText('Production');
  await expect(page.getByLabel('Registry host', {exact:true})).not.toBeVisible();
  await page.getByRole('button',{name:'Edit Production'}).click();
  await page.getByLabel('Name',{exact:true}).fill('Discard this');
  await page.getByRole('button',{name:'Cancel',exact:true}).click();
  await expect(page.getByRole('table')).not.toContainText('Discard this');
  await page.getByRole('button',{name:'Edit Production'}).click();
  await page.getByLabel('Name',{exact:true}).fill('Updated production');
  await page.getByRole('button',{name:'Save registry',exact:true}).click();
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.getByRole('table')).toContainText('Updated production');
  expect(writes[0][0].credentialRef).toBe('saved-reference');
  expect(writes[0][0].insecure).toBe(true);
  expect(writes[0][1]).toEqual({id:'two',url:'example.azurecr.io',enabled:false,provider:'acr',authMode:'managedIdentity'});
  await page.getByRole('button',{name:'Add registry',exact:true}).click();
  await page.getByLabel('Registry host',{exact:true}).fill('new.example.com');
  await page.getByRole('button',{name:'Save registry',exact:true}).click();
  await expect(page.getByRole('table')).toContainText('new.example.com');
});
