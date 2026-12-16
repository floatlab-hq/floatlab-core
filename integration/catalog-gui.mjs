import { writeFile } from 'node:fs/promises'
import { chromium } from 'playwright'

const [action, url, node, name, pool, evidence] = process.argv.slice(2)
const browser = await chromium.launch({ executablePath: process.env.FLOATLAB_CHROMIUM })
try {
  const page = await browser.newPage({ viewport: { width: 1600, height: 1050 } })
  const button = name => page.getByRole('button', { name, exact: true })
  const tab = name => page.getByRole('tab', { name, exact: true })
  const requests = []
  page.on('response', response => {
    const path = new URL(response.url()).pathname
    if (path.startsWith('/api/v1/app-catalog') || path.startsWith('/api/v1/stacks')) requests.push({ method: response.request().method(), path, status: response.status() })
    if (path.startsWith('/api/v1/') && !response.ok()) console.error(response.status(), path)
  })
  await page.goto(url)
  await page.getByLabel('Username').fill('demo')
  await page.getByLabel('Password').fill('floatlab')
  await button('Sign in').click()

  async function install(appName, publish) {
    await button('Add app').click()
    await button('Install app').click()
    await page.getByLabel('Search apps').fill('mariadb')
    await page.getByRole('list', { name: 'Catalog apps' }).getByRole('button', { name: /^MariaDB/i }).click()
    await page.getByLabel('App name').fill(appName)
    await page.getByLabel('Install on').selectOption(node)
    const privateNetwork = page.getByRole('checkbox', { name: 'Private IPv6', exact: true })
    await privateNetwork.waitFor()
    if (!(await privateNetwork.isChecked()) || !(await privateNetwork.isDisabled())) throw new Error('Missing mandatory private network')
    const external = page.getByRole('checkbox', { name: 'External IP', exact: true })
    await external.waitFor()
    if (await external.isChecked()) throw new Error('New installations must opt in to an external IP')
    const picker = page.getByLabel('External IP pool')
    if (await picker.isVisible()) throw new Error('Pool selector shown before opting in')
    await external.check()
    await picker.selectOption(pool)
    if (!publish) {
      await external.uncheck()
      await picker.waitFor({ state: 'hidden' })
    }
    await button('Install and start').click()
    await button('Open ' + appName).waitFor({ timeout: 120_000 })
  }

  if (action === 'install') {
    await install(name, true)
    await install(name + '-internal', false)
  } else if (action === 'edit') {
    await button('Open ' + name).click()
    await tab('Compose').click()
    const source = await page.getByRole('tabpanel').locator('pre').textContent()
    if (!source.includes('x-fl-network-pool:') || !source.includes(pool)) throw new Error('Saved Compose lost the selected pool')
    await tab('Edit Compose').click()
    await page.locator('#app-compose-editor').getByText('Ports', { exact: true }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('Port mapping').selectOption({ label: '#1 3306 → 3306/tcp' })
    await dialog.getByLabel('Published port').fill('3307')
    await dialog.getByRole('button', { name: 'Apply', exact: true }).click()
    await button('Save & Apply').click()
    await page.getByText('Compose applied.', { exact: true }).waitFor({ timeout: 180_000 })
    await tab('Compose').click()
    const saved = await page.getByRole('tabpanel').locator('pre').textContent()
    if (!saved.includes('3307') || !saved.includes(pool)) throw new Error('Compose edit or pool missing after apply')
  } else throw new Error('Unknown browser action')
  await writeFile(evidence, JSON.stringify(requests))
} finally {
  await browser.close()
}
