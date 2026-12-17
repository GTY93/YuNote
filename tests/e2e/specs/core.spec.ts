import { test, expect } from '@playwright/test'
import fs from 'node:fs'
import { BASE, expectStatus, grantClipboard, openNewNote, readClipboard, waitSaved } from './helpers'

test.describe('YuNote 核心流程', () => {
  test('新建、自动保存、刷新、跨浏览器读取、复制、下载与删除', async ({ page, browser }) => {
    const slug = await openNewNote(page)
    expect(slug).toMatch(/^[a-z0-9]{12}$/)

    // 空白页不应创建记录
    const blank = await page.request.get(`${BASE}/api/notes/${slug}`)
    expect(blank.status()).toBe(404)

    const text = '第一行\n  缩进的代码\n\ttab 与 emoji 😀 中文，还有超长链接 https://example.com/' + 'a'.repeat(160)
    await page.getByTestId('editor').fill(text)
    await waitSaved(page)

    // 刷新后保持原地址和内容
    await page.reload()
    expect(new URL(page.url()).pathname).toBe(`/${slug}`)
    await expect(page.getByTestId('editor')).toHaveValue(text)
    await expect(page.getByTestId('char-count')).toContainText('字')

    // 复制链接只包含短码
    await grantClipboard(page)
    await page.getByTestId('copy-link').click()
    expect(await readClipboard(page)).toBe(`${BASE}/${slug}`)

    // 另一浏览器（无 Cookie）只读打开
    const guestCtx = await browser.newContext()
    const guest = await guestCtx.newPage()
    await guest.goto(`${BASE}/${slug}`)
    await expect(guest.getByTestId('editor')).toHaveValue(text)
    await expect(guest.getByTestId('lock-button')).toHaveAttribute('data-lock-mode', 'none')
    await grantClipboard(guest)

    // 复制全文
    await guest.getByTestId('more-button').click()
    await guest.getByTestId('menu-copy-all').click()
    expect(await readClipboard(guest)).toBe(text)

    // 下载 UTF-8 TXT
    await guest.getByTestId('more-button').click()
    const [download] = await Promise.all([guest.waitForEvent('download'), guest.getByTestId('menu-download').click()])
    expect(download.suggestedFilename()).toBe(`YuNote-${slug}.txt`)
    const saved = fs.readFileSync(await download.path(), 'utf8')
    expect(saved).toBe(text)

    // 清空正文可保存为空，不等于删除
    await guest.getByTestId('editor').fill('')
    await waitSaved(guest)
    await guest.reload()
    await expect(guest.getByTestId('editor')).toHaveValue('')
    await expect(guest.getByTestId('editor')).toHaveAttribute('placeholder', '在这里写点什么…')

    // 非创建者没有删除入口
    await guest.getByTestId('more-button').click()
    await expect(guest.getByTestId('menu-delete')).toHaveCount(0)
    await guest.keyboard.press('Escape')

    // 创建者删除需要二次确认
    await page.getByTestId('more-button').click()
    await page.getByTestId('menu-delete').click()
    await expect(page.getByRole('dialog')).toBeVisible()
    await page.getByTestId('delete-confirm').click()
    await expect(page.getByRole('heading', { name: '便签已删除' })).toBeVisible()

    // 旧链接不再返回正文
    await guest.goto(`${BASE}/${slug}`)
    await expect(guest.getByRole('heading', { name: '便签不存在' })).toBeVisible()
    const after = await guest.request.get(`${BASE}/api/notes/${slug}`)
    expect(after.status()).toBe(404)
    await guestCtx.close()
  })

  test('连续访问空白页不会堆积空记录', async ({ page, browser }) => {
    const slugs: string[] = []
    for (let i = 0; i < 3; i++) {
      const ctx = await browser.newContext()
      const p = await ctx.newPage()
      slugs.push(await openNewNote(p))
      await ctx.close()
    }
    expect(new Set(slugs).size).toBe(3)
    for (const slug of slugs) {
      const res = await page.request.get(`${BASE}/api/notes/${slug}`)
      expect(res.status()).toBe(404)
    }
  })

  test('仅编辑加锁：他人可读不可写，解锁后可编辑，恢复码可恢复管理身份', async ({ page, browser }) => {
    const slug = await openNewNote(page)
    await page.getByTestId('editor').fill('团队共享的只读正文')
    await waitSaved(page)

    await page.getByTestId('lock-button').click()
    await page.locator('.radio-card', { hasText: '仅编辑加锁' }).click()
    await page.locator('#protect-new').fill('共享密码1234')
    await page.locator('#protect-confirm').fill('共享密码1234')
    await page.getByTestId('protect-submit').click()

    // 一次性恢复码
    const recovery = await page.getByTestId('recovery-code').innerText()
    expect(recovery).toMatch(/^[0-9A-Z]{4}(-[0-9A-Z]{4}){4}$/)
    await page.getByTestId('recovery-confirm').click()
    await expect(page.getByTestId('lock-button')).toHaveAttribute('data-lock-mode', 'edit')
    await expect(page.getByTestId('editor')).not.toHaveAttribute('readonly', '')

    // 新浏览器：可读、可复制、不可写
    const guestCtx = await browser.newContext()
    const guest = await guestCtx.newPage()
    await guest.goto(`${BASE}/${slug}`)
    await expect(guest.getByTestId('editor')).toHaveValue('团队共享的只读正文')
    await expect(guest.getByTestId('editor')).toHaveAttribute('readonly', '')
    await expect(guest.getByTestId('unlock-inline')).toBeVisible()
    const denied = await guest.evaluate(async (s) => {
      const res = await fetch(`/api/notes/${s}`, {
        method: 'PUT',
        headers: {
          'Content-Type': 'application/json',
          'X-YN-CSRF': document.cookie.match(/yn_csrf=([0-9a-f]{32})/)?.[1] ?? '',
        },
        body: JSON.stringify({ body: 'hack', revision: 1 }),
      })
      return res.status
    }, slug)
    expect(denied).toBe(403)

    // 他人不能修改保护设置
    await guest.getByTestId('lock-button').click()
    await expect(guest.locator('.toast')).toContainText('仅创建者可修改保护设置')

    // 错误密码
    await guest.getByTestId('unlock-inline').click()
    await guest.getByRole('dialog').locator('input[type="password"]').fill('wrong-password')
    await guest.getByTestId('unlock-dialog-submit').click()
    await expect(guest.getByRole('dialog').locator('.form-error')).toContainText('密码不正确')

    // 正确密码后可编辑
    await guest.getByRole('dialog').locator('input[type="password"]').fill('共享密码1234')
    await guest.getByTestId('unlock-dialog-submit').click()
    await expect(guest.getByRole('dialog')).toHaveCount(0)
    await expect(guest.getByTestId('editor')).not.toHaveAttribute('readonly', '')
    await guest.getByTestId('editor').fill('他人编辑后的正文')
    await waitSaved(guest)
    await expect(page.getByTestId('save-status')).toHaveAttribute('data-status', 'saved')

    // 恢复码在另一设备恢复管理身份，并轮换旧码
    const thirdCtx = await browser.newContext()
    const third = await thirdCtx.newPage()
    await third.goto(`${BASE}/${slug}`)
    await third.getByTestId('more-button').click()
    await third.getByTestId('menu-recover').click()
    await third.getByRole('dialog').locator('input.mono-input').fill(recovery.toLowerCase().replace(/-/g, ''))
    await third.getByTestId('recover-submit').click()
    const rotated = await third.getByTestId('recovery-code').innerText()
    expect(rotated).not.toBe(recovery)
    await third.getByTestId('recovery-confirm').click()

    // 恢复后仍是编辑锁定状态，需要密码解锁
    await expect(third.getByTestId('editor')).toHaveAttribute('readonly', '')
    await third.getByTestId('unlock-inline').click()
    await third.getByRole('dialog').locator('input[type="password"]').fill('共享密码1234')
    await third.getByTestId('unlock-dialog-submit').click()
    await expect(third.getByTestId('editor')).not.toHaveAttribute('readonly', '')
    // 新创建者可以删除（原创建者已失去管理权）
    await third.getByTestId('more-button').click()
    await expect(third.getByTestId('menu-delete')).toBeVisible()
    await page.reload()
    await page.getByTestId('more-button').click()
    await expect(page.getByTestId('menu-delete')).toHaveCount(0)
    await guestCtx.close()
    await thirdCtx.close()
  })

  test('查看加锁：先设密再写正文，未授权页面与接口都不泄露内容', async ({ page, browser }) => {
    const slug = await openNewNote(page)

    // 新建页面先设置查看密码
    await page.getByTestId('lock-button').click()
    await page.locator('.radio-card', { hasText: '查看和编辑加锁' }).click()
    await page.locator('#protect-new').fill('查看密码abcd')
    await page.locator('#protect-confirm').fill('查看密码abcd')
    await page.getByTestId('protect-submit').click()
    await expect(page.locator('.toast')).toContainText('首次保存时生效')

    // 还没写正文，服务端仍然没有记录
    expect((await page.request.get(`${BASE}/api/notes/${slug}`)).status()).toBe(404)

    const secret = '机密正文-do-not-leak-9527'
    await page.getByTestId('editor').fill(secret)
    await page.getByTestId('recovery-code').waitFor()
    const recovery = await page.getByTestId('recovery-code').innerText()
    await page.getByTestId('recovery-confirm').click()
    await waitSaved(page)

    // 未解锁的浏览器
    const guestCtx = await browser.newContext()
    const guest = await guestCtx.newPage()
    const response = await guest.goto(`${BASE}/${slug}`)
    const html = await response!.text()
    expect(html).not.toContain(secret)
    await expect(guest.getByText('此便签已加锁')).toBeVisible()
    await expect(guest.getByTestId('editor')).toHaveCount(0)

    const locked = await guest.request.get(`${BASE}/api/notes/${slug}`)
    expect(locked.status()).toBe(200)
    const payload = await locked.json()
    expect(payload.locked).toBe(true)
    expect(payload.body).toBeUndefined()
    expect(payload.revision).toBeUndefined()
    expect(JSON.stringify(payload)).not.toContain('9527')

    const putStatus = await guest.evaluate(async (s) => {
      const res = await fetch(`/api/notes/${s}`, {
        method: 'PUT',
        headers: {
          'Content-Type': 'application/json',
          'X-YN-CSRF': document.cookie.match(/yn_csrf=([0-9a-f]{32})/)?.[1] ?? '',
        },
        body: JSON.stringify({ body: 'x', revision: 1 }),
      })
      return res.status
    }, slug)
    expect(putStatus).toBe(403)

    // 错误密码 + 正确密码
    await guest.locator('input[type="password"]').fill('wrong-password')
    await guest.getByTestId('unlock-submit').click()
    await expect(guest.locator('.form-error')).toContainText('密码不正确')
    await guest.locator('input[type="password"]').fill('查看密码abcd')
    await guest.getByTestId('unlock-submit').click()
    await expect(guest.getByTestId('editor')).toHaveValue(secret)

    // 恢复码不能绕过查看密码
    const thirdCtx = await browser.newContext()
    const third = await thirdCtx.newPage()
    await third.goto(`${BASE}/${slug}`)
    await third.getByTestId('recover-link').click()
    await third.getByRole('dialog').locator('input.mono-input').fill(recovery)
    await third.getByTestId('recover-submit').click()
    await third.getByTestId('recovery-code').waitFor()
    await third.getByTestId('recovery-confirm').click()
    await expect(third.getByText('此便签已加锁')).toBeVisible()
    await expect(third.getByTestId('editor')).toHaveCount(0)

    // 修改密码需要当前密码，并撤销其他设备解锁（third 现在是创建者）
    await third.getByTestId('lock-button').click()
    await third.locator('#protect-current').fill('wrong-password')
    await third.getByTestId('protect-submit').click()
    await expect(third.getByRole('dialog').locator('.form-error')).toContainText('当前密码不正确')
    await third.locator('#protect-current').fill('查看密码abcd')
    await third.locator('#protect-new').fill('新密码xyz789')
    await third.locator('#protect-confirm').fill('新密码xyz789')
    await third.getByTestId('protect-submit').click()
    await expect(third.getByRole('dialog')).toHaveCount(0)

    // 旧解锁会话被撤销
    await guest.reload()
    await expect(guest.getByText('此便签已加锁')).toBeVisible()

    // 创建者在改密后仍保持解锁，手动重新锁定
    await third.reload()
    await expect(third.getByTestId('editor')).toHaveValue(secret)
    await third.getByTestId('more-button').click()
    await third.getByTestId('menu-relock').click()
    await expect(third.getByText('此便签已加锁')).toBeVisible()

    // 解锁后取消保护，恢复公开可读
    await third.locator('input[type="password"]').fill('新密码xyz789')
    await third.getByTestId('unlock-submit').click()
    await expect(third.getByTestId('editor')).toHaveValue(secret)
    await third.getByTestId('lock-button').click()
    await third.locator('.radio-card', { hasText: '不保护' }).click()
    await third.locator('#protect-current').fill('新密码xyz789')
    await third.getByTestId('protect-submit').click()
    await expect(third.getByTestId('lock-button')).toHaveAttribute('data-lock-mode', 'none')
    await guest.reload()
    await expect(guest.getByTestId('editor')).toHaveValue(secret)
    await guestCtx.close()
    await thirdCtx.close()
  })

  test('两台设备并发编辑触发版本冲突，可下载本地副本、加载云端或本地覆盖', async ({ page, browser }) => {
    const slug = await openNewNote(page)
    await page.getByTestId('editor').fill('base')
    await waitSaved(page)

    const otherCtx = await browser.newContext()
    const other = await otherCtx.newPage()
    await other.goto(`${BASE}/${slug}`)
    await expect(other.getByTestId('editor')).toHaveValue('base')

    // 设备 A 保存，设备 B 的版本已过期
    await page.getByTestId('editor').fill('A1')
    await waitSaved(page)

    await other.getByTestId('editor').fill('B1')
    await expect(other.getByTestId('conflict-load')).toBeVisible()
    await expect(other.getByTestId('save-status')).toHaveAttribute('data-status', 'conflict')

    // 下载本地副本
    const [download] = await Promise.all([
      other.waitForEvent('download'),
      other.getByTestId('conflict-download').click(),
    ])
    expect(fs.readFileSync(await download.path(), 'utf8')).toBe('B1')

    // 加载云端版本
    await other.getByTestId('conflict-load').click()
    await expect(other.getByTestId('editor')).toHaveValue('A1')
    await expect(other.getByTestId('save-status')).toHaveAttribute('data-status', 'saved')

    // 设备 B 继续编辑并保存
    await other.getByTestId('editor').fill('B2')
    await waitSaved(other)

    // 设备 A 基于旧版本保存 → 冲突 → 以本地覆盖
    await page.getByTestId('editor').fill('A2')
    await expect(page.getByTestId('conflict-overwrite')).toBeVisible()
    await page.getByTestId('conflict-overwrite').click()
    await expect(page.getByTestId('save-status')).toHaveAttribute('data-status', 'saved')

    await other.reload()
    await expect(other.getByTestId('editor')).toHaveValue('A2')
    await otherCtx.close()
  })

  test('中文输入法合成期间不保存半成品，结束后才提交', async ({ page }) => {
    const slug = await openNewNote(page)
    const editor = page.getByTestId('editor')
    await editor.focus()
    await page.evaluate(() => {
      const el = document.querySelector('textarea.editor') as HTMLTextAreaElement
      el.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true }))
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!
      setter.call(el, 'ni hao')
      el.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await expectStatus(page, 'dirty')
    await page.waitForTimeout(1200)
    // 合成期间未写入
    expect((await page.request.get(`${BASE}/api/notes/${slug}`)).status()).toBe(404)

    await page.evaluate(() => {
      const el = document.querySelector('textarea.editor') as HTMLTextAreaElement
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!
      setter.call(el, '你好')
      el.dispatchEvent(new Event('input', { bubbles: true }))
      el.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true, data: '你好' }))
    })
    await waitSaved(page)
    const res = await page.request.get(`${BASE}/api/notes/${slug}`)
    expect((await res.json()).body).toBe('你好')
  })

  test('离线时保留内容并提示，恢复网络后自动补存', async ({ page, context }) => {
    const slug = await openNewNote(page)
    await page.getByTestId('editor').fill('在线内容')
    await waitSaved(page)

    await context.setOffline(true)
    await page.getByTestId('editor').fill('离线期间的修改')
    await expect(page.getByTestId('save-status')).toHaveAttribute('data-status', 'offline')

    await context.setOffline(false)
    await waitSaved(page, 12_000)
    const res = await page.request.get(`${BASE}/api/notes/${slug}`)
    expect((await res.json()).body).toBe('离线期间的修改')
  })

  test('主题切换写入本地存储，刷新后保持且首屏无闪烁', async ({ page }) => {
    await openNewNote(page)
    const html = page.locator('html')
    // 默认跟随系统（测试环境为浅色）
    await expect(html).toHaveAttribute('data-theme', 'light')
    await page.getByTestId('theme-toggle').click() // system -> light
    await page.getByTestId('theme-toggle').click() // light -> dark
    await expect(html).toHaveAttribute('data-theme', 'dark')
    await page.reload()
    await expect(html).toHaveAttribute('data-theme', 'dark')
    expect(await page.evaluate(() => localStorage.getItem('yn_theme'))).toBe('dark')
    await page.getByTestId('theme-toggle').click() // dark -> system
    await expect(html).toHaveAttribute('data-theme', 'light')
  })

  test('保存失败后新建不会丢失现场，可重试', async ({ page, context }) => {
    const slug = await openNewNote(page)
    await page.getByTestId('editor').fill('未保存的内容')
    await context.setOffline(true)
    await expectStatus(page, 'offline')
    await page.locator('.brand').click()
    await expect(page.getByText('尚未保存成功')).toBeVisible()
    await page.getByTestId('retry-save').click()
    await expect(page.getByText('尚未保存成功')).toBeVisible()
    await context.setOffline(false)
    await page.getByTestId('retry-save').click()
    await page.waitForURL(/\/[a-z0-9]{12}$/)
    expect(new URL(page.url()).pathname).not.toBe(`/${slug}`)
    // 原便签仍保留
    const res = await page.request.get(`${BASE}/api/notes/${slug}`)
    expect((await res.json()).body).toBe('未保存的内容')
  })
})

test('自定义短地址首次保存和刷新', async ({ page }) => {
  await page.goto(BASE + '/kk')
  await expect(page.getByTestId('editor')).toBeVisible()
  expect((await page.request.get(BASE + '/api/notes/kk')).status()).toBe(404)
  await page.getByTestId('editor').fill('自定义便签')
  await waitSaved(page)
  await page.reload()
  await expect(page.getByTestId('editor')).toHaveValue('自定义便签')
})
