// Run from the repository root after installing UI dependencies and Playwright Chromium.
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { pathToFileURL } = require('node:url')
const { resolve } = require('node:path')
const { chromium } = require(require.resolve('playwright', { paths: [resolve('ui')] }))

async function run() {
  const browser = await chromium.launch()
  try {
    const page = await browser.newPage()
    const errors = []
    page.on('pageerror', error => errors.push(error.message))
    page.setDefaultTimeout(4000)
    const click = name => page.getByRole('button', { name, exact: true }).first().click()
    const url = pathToFileURL(resolve(__dirname, 'projects-services.html')).href
    for (const chart of ['worker', 'postgres', 'gateway']) {
      await page.goto(url + '#-1/-1/Builder/0')
      if (chart === 'gateway') {
        await click('Import chart')
        await page.setInputFiles('input[type=file]', {
          name: 'sample.tgz', mimeType: 'application/gzip',
          buffer: require('node:zlib').gzipSync(execFileSync('tar', ['-cf', '-', '-C', 'examples/charts', chart])),
        })
        await page.waitForFunction(() => document.querySelector('#warn').textContent.length > 0)
        assert.equal(await page.innerText('#warn'), 'Loaded sample.tgz')
      } else {
        await click('Configure ' + chart)
      }
      await click('Continue')
      if (chart === 'postgres') {
        const original = await page.inputValue('#ov0')
        await page.fill('#ov0', original + '\nauth:\n  password: dummy')
        await click('Continue')
        assert.match(await page.innerText('#warn'), /auth.password/)
        await page.fill('#ov0', original)
      }
      await click('Continue')
      if (chart === 'gateway') await click('Add field')
      await click('Continue')
      await click('Continue')
      await click('Review publication')
      await click('Publish template')
      await click('Use template')
      await page.locator('dialog button').filter({ hasText: 'Shipnotes' }).click()
      await page.fill('#entry', 'test-' + chart)
      if (chart === 'worker') await page.fill('#input1', '["run", "tasks"]')
      if (chart === 'postgres') await page.fill('#input0', 'notes')
      await click('Review GitOps changes')
      await click('Deploy to staging')
      await page.getByRole('heading', { name: 'test-' + chart }).waitFor()
      assert.equal(await page.evaluate(() => s.chart[0].name), 'studio.' + chart)
      if (chart === 'worker') {
        await click('Promote')
        await click('Request approval')
        await click('Approve and promote')
        await page.waitForFunction(() => projects[0].services.at(-1).resolved[1].replicaCount === 3)
        assert.deepEqual(await page.evaluate(() => projects[0].services.at(-1).resolved[1].command), ['run', 'tasks'])
      }
      if (chart === 'postgres') {
        assert.equal(await page.evaluate(() => s.resolved[0].auth.database), 'notes')
        await page.selectOption('[aria-label=Environment]', '1')
        await page.getByText(/No deployment here yet/).waitFor()
        await click('Deploy values')
        await click('Review GitOps changes')
        await click('Deploy to production')
        await click('Storage')
        await click('Create backup')
        assert.equal(await page.evaluate(() => s.resolved[1].persistence.size), '10Gi')
        assert.equal(await page.evaluate(() => s.backups[1].length), 1)
        await click('Connect')
        assert.match(await page.innerText('dialog'), /5432/)
        await page.keyboard.press('Escape')
      }
      console.log(chart, 'passed')
    }
    await page.goto(url + '#-1/-1/Operator/0')
    await page.getByRole('heading', { name: 'Platform operations' }).waitFor()
    await click('Template builder')
    await click('Configure worker')
    await click('Continue')
    await page.locator('select[onchange^="selectLayer"]').selectOption({label:'Cluster · us-east'})
    await page.getByLabel('cluster/us-east', {exact:true}).fill('replicaCount: 8')
    await click('Continue')
    await page.locator('#fieldList button').first().click()
    await page.fill('#fieldLabel', 'Desired replicas')
    await click('Apply')
    await click('Continue')
    await click('Continue')
    await page.getByText('Desired replicas').waitFor()
    await page.selectOption('#scope','prod')
    assert.match(await page.innerText('#effective'), /replicaCount: 3/)
    await page.selectOption('#cluster','us-east')
    assert.match(await page.innerText('#effective'), /replicaCount: 8/)
    assert.match(await page.innerText('#effective'), /REGION: us-east/)
    console.log('operator scopes and form passed')
    await click('Save draft')
    await click('Back to templates')
    await click('External sources')
    await click('Sync all')
    await click('Manage templates')
    await page.locator('tr').filter({hasText:'studio.worker'}).getByRole('button',{name:'Resume',exact:true}).click()
    await page.getByText('Desired replicas').waitFor()
    await click('Chart')
    assert.equal(await page.inputValue('#cv'), '0.1.1')
    assert.equal(await page.locator('#up').isEditable(), false)
    await click('Review changes')
    await page.locator('dialog').getByText('test-worker').waitFor()
    await click('Publish template')
    await click('Manage templates')
    await page.locator('#published tr').filter({hasText:'studio.worker'}).getByText('History').click()
    const workerState = () => page.evaluate(() => [
      versionsOf('studio.worker')[0].rev,
      ...projects[0].services.find(y=>y.name==='test-worker').chart.map(t=>t.rev)
    ])
    assert.deepEqual(await workerState(), [3,2,2])
    await click('Restore as draft')
    await click('Restore')
    await click('Review changes')
    await click('Publish template')
    await page.getByRole('heading',{name:'Template catalog'}).waitFor()
    assert.deepEqual(await workerState(), [4,2,2])
    console.log('sync, draft recovery, revision restore and pinned Services passed')
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
