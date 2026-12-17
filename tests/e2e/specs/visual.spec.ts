import { test, expect, devices } from '@playwright/test'
import { BASE, openNewNote, waitSaved } from './helpers'

const SAMPLE = `周三的产品评审记录

1. 打开即写：一个链接对应一张便签，电脑粘贴，手机继续。
2. 自动保存：停顿 700ms 提交，持续输入约 5 秒也会落盘。
3. 权限：仅编辑加锁 / 查看和编辑加锁，随时可以改密或取消。

  function fold(text) {
    return text.trim()
  }

提醒：密码是访问控制，不是端到端加密。`

test.describe('YuNote 视觉与响应式', () => {
  test('桌面 1440px：浅色与深色', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await openNewNote(page)
    await page.getByTestId('editor').fill(SAMPLE)
    await waitSaved(page)
    await page.mouse.move(0, 0)
    await page.screenshot({ path: 'screenshots/desktop-1440-light.png' })

    await page.getByTestId('theme-toggle').click() // system -> light
    await page.getByTestId('theme-toggle').click() // light -> dark
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
    await page.screenshot({ path: 'screenshots/desktop-1440-dark.png' })

    await page.getByTestId('lock-button').click()
    await page.locator('.radio-card', { hasText: '查看和编辑加锁' }).click()
    await page.screenshot({ path: 'screenshots/desktop-protection-dialog-dark.png' })
  })

  test('手机 390px：编辑器、底部面板与锁定页', async ({ browser }) => {
    const mobileCtx = await browser.newContext({
      ...devices['iPhone 13'],
      viewport: { width: 390, height: 844 },
      colorScheme: 'light',
      locale: 'zh-CN',
    })
    const mobile = await mobileCtx.newPage()
    const slug = await openNewNote(mobile)
    await mobile.getByTestId('editor').fill(SAMPLE)
    await waitSaved(mobile)
    await mobile.screenshot({ path: 'screenshots/mobile-390-light.png' })

    // 触控区域不小于 44px
    for (const id of ['copy-link', 'lock-button', 'theme-toggle', 'more-button']) {
      const box = await mobile.getByTestId(id).boundingBox()
      expect(box!.width).toBeGreaterThanOrEqual(44)
      expect(box!.height).toBeGreaterThanOrEqual(44)
    }

    // 窄屏隐藏副标题，保存状态与复制链接仍可见
    await expect(mobile.locator('.brand-sub')).toBeHidden()
    await expect(mobile.getByTestId('save-status')).toBeVisible()
    await expect(mobile.getByTestId('copy-link')).toBeVisible()

    // 密码弹窗在手机上变为底部面板
    await mobile.getByTestId('lock-button').click()
    await mobile.locator('.radio-card', { hasText: '查看和编辑加锁' }).click()
    await mobile.locator('#protect-new').fill('手机密码1234')
    await mobile.locator('#protect-confirm').fill('手机密码1234')
    const sheet = mobile.locator('.modal')
    const box = await sheet.boundingBox()
    expect(box).not.toBeNull()
    expect(Math.abs(box!.y + box!.height - 844)).toBeLessThanOrEqual(2)
    expect(box!.width).toBeGreaterThanOrEqual(389)
    const submit = await mobile.getByTestId('protect-submit').boundingBox()
    expect(submit!.y + submit!.height).toBeLessThanOrEqual(844)
    await mobile.screenshot({ path: 'screenshots/mobile-390-sheet-light.png' })
    await mobile.getByTestId('protect-submit').click()
    const recovery = await mobile.getByTestId('recovery-code').innerText()
    expect(recovery.length).toBeGreaterThan(10)
    await mobile.screenshot({ path: 'screenshots/mobile-390-recovery-light.png' })
    await mobile.getByTestId('recovery-confirm').click()
    await waitSaved(mobile)

    // 另一台手机打开只看到锁定页
    const guestCtx = await browser.newContext({
      ...devices['iPhone 13'],
      viewport: { width: 390, height: 844 },
      colorScheme: 'dark',
      locale: 'zh-CN',
    })
    const guest = await guestCtx.newPage()
    await guest.goto(`${BASE}/${slug}`)
    await expect(guest.getByRole('heading', { name: '此便签已加锁' })).toBeVisible()
    await guest.screenshot({ path: 'screenshots/mobile-390-lock-dark.png' })
    await guestCtx.close()
    await mobileCtx.close()
  })

  test('窄屏 320px：不溢出、无横向滚动', async ({ browser }) => {
    const ctx = await browser.newContext({ viewport: { width: 320, height: 568 }, isMobile: true, hasTouch: true })
    const page = await ctx.newPage()
    await openNewNote(page)
    await page.getByTestId('editor').fill('窄屏测试\n第二行内容')
    await waitSaved(page)
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
    expect(overflow).toBeLessThanOrEqual(0)
    await expect(page.locator('.brand-sub')).toBeHidden()
    await expect(page.locator('.brand-slug')).toBeHidden()
    await expect(page.getByTestId('save-status')).toBeVisible()
    await expect(page.getByTestId('copy-link')).toBeVisible()
    await page.screenshot({ path: 'screenshots/mobile-320-light.png' })
    await ctx.close()
  })
})
