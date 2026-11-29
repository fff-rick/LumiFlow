import {
  expect,
  test,
  type BrowserContext,
  type Page,
  type Route,
} from "@playwright/test"
import {
  assertOrders,
  config,
  giftStatus,
  preflight,
  wallet,
} from "./support.mjs"
import type { PendingGift } from "../lib/gift-request"

const cfg = config()
const balanceFormat = new Intl.NumberFormat("zh-CN", {
  notation: "compact",
  maximumFractionDigits: 1,
})
const giftURL = `/api/platform/v1/rooms/${cfg.roomID}/gifts`
const giftPattern = `**${giftURL}`
const retry = (page: Page) =>
  page.getByRole("button", { name: /^(重试确认上一笔礼物|正在确认…)$/ })
type Identity = { id: number; nickname: string }
type Committed = { requestID: string; orderNo: string }

async function login(context: BrowserContext, index = 0): Promise<Identity> {
  const u = cfg.users[index]
  const result = await context.request.post("/api/platform/v1/auth/login", {
    data: { account: u.account, password: u.password },
  })
  expect(result.status(), "BFF login failed").toBe(200)
  expect(
    Object.hasOwn(await result.json(), "access_token"),
    "BFF must redact the access token"
  ).toBe(false)
  expect(result.headers()["x-middleware-set-cookie"]).toBeUndefined()
  const cookie = (await context.cookies(cfg.baseURL)).find(
    (c) => c.name === "lumiflow_access_token"
  )
  expect(Boolean(cookie)).toBe(true)
  expect(cookie?.httpOnly).toBe(true)
  expect(cookie?.sameSite).toBe("Lax")
  if (cfg.baseURL.startsWith("https:")) expect(cookie?.secure).toBe(true)
  const me = await context.request.get("/api/platform/v1/me")
  expect(me.status(), "real identity bridge must be available").toBe(200)
  return me.json()
}

function storageKey(user: Identity) {
  return `lumiflow_pending_gift_v1:${user.id}:${cfg.roomID}`
}
async function pending(
  page: Page,
  user: Identity
): Promise<PendingGift | null> {
  return page.evaluate(
    (key) => JSON.parse(localStorage.getItem(key) || "null"),
    storageKey(user)
  )
}
async function enter(page: Page, gift: { name: string; price: number }) {
  await page.goto(`/rooms/${cfg.roomID}`)
  await page.getByRole("button", { name: "进入直播间", exact: true }).click()
  const button = page.getByTitle(`${gift.name} · ${gift.price} 币`, {
    exact: true,
  })
  await expect(button).toBeEnabled()
  return button
}

// Forward to the actual BFF/gateway/Commerce, require a committed success, then hide its response from the browser.
async function loseResponses(page: Page, losses = 1) {
  const committed: Committed[] = []
  await page.route(giftPattern, async (route) => {
    if (route.request().method() !== "POST") return route.continue()
    if (committed.length >= losses) return route.continue()
    const response = await route.fetch({ maxRetries: 0 })
    expect(
      response.status(),
      "fault injection requires a real committed success"
    ).toBe(200)
    const result = await response.json()
    expect(result.order.status).toBe("SUCCESS")
    committed.push({
      requestID: result.order.request_id,
      orderNo: result.order.order_no,
    })
    await test.info().attach("committed-before-response-loss", {
      body: JSON.stringify(committed.at(-1)),
      contentType: "application/json",
    })
    await route.abort("failed")
  })
  return committed
}

async function audit(
  keys: string[],
  user: Identity,
  before: { balance: number; orders: number; transactions: number },
  price: number
) {
  const rows = assertOrders(cfg, keys, { userID: user.id, price })
  const after = wallet(cfg, user.id)
  await test.info().attach("mysql-order-audit", {
    body: JSON.stringify({
      rows,
      balanceBefore: before.balance,
      balanceAfter: after.balance,
    }),
    contentType: "application/json",
  })
  expect(after.balance).toBe(before.balance - keys.length * price)
  expect(after.orders).toBe(before.orders + keys.length)
  expect(after.transactions).toBe(before.transactions + keys.length)
  return rows
}

test.beforeEach(() => {
  // No skip on missing DB or wrong stack: acceptance must fail instead of silently weakening evidence.
  preflight(cfg)
})

test("A01 真实登录、Cookie、身份桥接与钱包读取", async ({ context }) => {
  const a = await login(context)
  const balance = await context.request.get("/api/platform/v1/wallet")
  expect(balance.status()).toBe(200)
  expect((await balance.json()).balance).toBe(wallet(cfg, a.id).balance)
  const b = await login(context, 1)
  expect(b.id).not.toBe(a.id)
  expect((await context.request.delete("/api/session")).status()).toBe(204)
  expect((await context.request.get("/api/platform/v1/me")).status()).toBe(401)
})

test("A02 真实提交后连续丢响应、刷新恢复，主动再送才新增订单", async ({
  page,
  context,
}) => {
  const { gift } = preflight(cfg)
  const user = await login(context)
  const before = wallet(cfg, user.id)
  expect(before.balance).toBeGreaterThanOrEqual(gift.price * 2)
  const committed = await loseResponses(page, 2)
  await (await enter(page, gift)).click()
  await expect(retry(page)).toBeEnabled()
  const original = (await pending(page, user))!
  expect(original.requestID).toBe(committed[0].requestID)
  await page.reload()
  await retry(page).click()
  await expect(retry(page)).toBeEnabled()
  expect((await pending(page, user))?.requestID).toBe(original.requestID)
  await page.reload()
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  expect(await pending(page, user)).toBeNull()
  expect(committed[1].orderNo).toBe(committed[0].orderNo)
  await expect(
    page.getByText(
      `余额 ${balanceFormat.format(before.balance - gift.price)} 币`,
      {
        exact: true,
      }
    )
  ).toBeVisible()
  await audit([original.requestID], user, before, gift.price)
  const nextResponse = page.waitForResponse(
    (r) => r.url().endsWith(giftURL) && r.request().method() === "POST"
  )
  await (await enter(page, gift)).click()
  const next = await (await nextResponse).json()
  expect(next.order.request_id).not.toBe(original.requestID)
  await expect.poll(() => pending(page, user)).toBeNull()
  await expect(
    page.getByText(
      `余额 ${balanceFormat.format(before.balance - 2 * gift.price)} 币`,
      { exact: true }
    )
  ).toBeVisible()
  await audit(
    [original.requestID, next.order.request_id],
    user,
    before,
    gift.price
  )
})

test("A03 两个真实标签页并行确认，同一原键仅一单一扣", async ({
  page,
  context,
}) => {
  const { gift } = preflight(cfg)
  const user = await login(context)
  const before = wallet(cfg, user.id)
  await loseResponses(page)
  await (await enter(page, gift)).click()
  await expect(retry(page)).toBeEnabled()
  const original = (await pending(page, user))!
  await page.unroute(giftPattern)
  const second = await context.newPage()
  await second.goto(`/rooms/${cfg.roomID}`)
  await expect(retry(second)).toBeEnabled()
  const sentKeys: string[] = []
  // Delay only the real replay's return, allowing the second tab to wait on the Web Lock.
  await context.route(giftPattern, async (route) => {
    sentKeys.push(route.request().headers()["idempotency-key"])
    const response = await route.fetch({ maxRetries: 0 })
    await new Promise((resolve) => setTimeout(resolve, 800))
    await route.fulfill({ response })
  })
  await Promise.all([retry(page).click(), retry(second).click()])
  await expect(retry(page)).toHaveCount(0)
  await expect(retry(second)).toHaveCount(0)
  expect(await pending(page, user)).toBeNull()
  expect(await pending(second, user)).toBeNull()
  expect(sentKeys).toEqual([original.requestID])
  await audit([original.requestID], user, before, gift.price)
})

test("A04 Cookie 切换账号后真实 Commerce 拒绝旧页扣款", async ({
  page,
  context,
}) => {
  const { gift } = preflight(cfg)
  const b = await login(context, 1)
  const beforeB = wallet(cfg, b.id)
  const a = await login(context)
  const beforeA = wallet(cfg, a.id)
  await loseResponses(page)
  await (await enter(page, gift)).click()
  await expect(retry(page)).toBeEnabled()
  const original = (await pending(page, a))!
  await page.unroute(giftPattern)
  await login(context, 1)
  const rejection = page.waitForResponse(
    (r) => r.url().endsWith(giftURL) && r.status() === 409
  )
  await retry(page).click()
  expect((await (await rejection).json()).code).toBe("GIFT_USER_CHANGED")
  await expect(retry(page)).toBeEnabled()
  expect(await pending(page, a)).toEqual(original)
  expect(wallet(cfg, b.id)).toEqual(beforeB)
  await page.reload()
  await expect(
    page.getByRole("link").filter({ hasText: b.nickname }).first()
  ).toBeVisible()
  await expect(retry(page)).toHaveCount(0)
  expect(await pending(page, a)).toEqual(original)
  await login(context)
  await page.reload()
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  await audit([original.requestID], a, beforeA, gift.price)
})

test("A05 同键不同参数真实返回冲突，原请求仍可恢复", async ({
  page,
  context,
}) => {
  const { gift } = preflight(cfg)
  const user = await login(context)
  const before = wallet(cfg, user.id)
  await loseResponses(page)
  await (await enter(page, gift)).click()
  await expect(retry(page)).toBeEnabled()
  const original = (await pending(page, user))!
  const conflict = await context.request.post(giftURL, {
    headers: { "Idempotency-Key": original.requestID },
    data: { gift_id: cfg.giftID, count: 2, expected_user_id: user.id },
  })
  expect(conflict.status()).toBe(409)
  expect((await conflict.json()).code).toBe("IDEMPOTENCY_CONFLICT")
  expect(await pending(page, user)).toEqual(original)
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  await audit([original.requestID], user, before, gift.price)
})

for (const fault of ["write", "read", "corrupt", "locks"] as const) {
  test(`A06-${fault} 浏览器存储或锁故障时不向真实服务下单`, async ({
    page,
    context,
  }) => {
    const { gift } = preflight(cfg)
    const user = await login(context)
    const before = wallet(cfg, user.id)
    const sent: string[] = []
    page.on("request", (r) => {
      if (r.method() === "POST" && r.url().endsWith(giftURL)) sent.push(r.url())
    })
    await page.addInitScript(
      ({ mode, key }) => {
        if (mode === "locks")
          Object.defineProperty(navigator, "locks", { value: undefined })
        if (mode === "corrupt") localStorage.setItem(key, "broken")
        if (mode === "write") {
          const original = Storage.prototype.setItem
          Storage.prototype.setItem = function (
            this: Storage,
            name: string,
            value: string
          ) {
            if (name === key)
              throw new DOMException("acceptance fault", "SecurityError")
            return original.call(this, name, value)
          }
        }
        if (mode === "read") {
          const original = Storage.prototype.getItem
          Storage.prototype.getItem = function (this: Storage, name: string) {
            if (name === key)
              throw new DOMException("acceptance fault", "SecurityError")
            return original.call(this, name)
          }
        }
      },
      { mode: fault, key: storageKey(user) }
    )
    if (fault === "write") {
      await (await enter(page, gift)).click()
      await expect(page.getByText(/无法读取或保存送礼记录/)).toBeVisible()
    } else {
      await page.goto(`/rooms/${cfg.roomID}`)
      await expect(
        page.getByText(
          fault === "locks" ? /当前浏览器暂不支持安全送礼/ : /送礼记录无法读取/
        )
      ).toBeVisible()
      await expect(
        page.getByTitle(`${gift.name} · ${gift.price} 币`, { exact: true })
      ).toBeDisabled()
    }
    expect(sent).toHaveLength(0)
    expect(wallet(cfg, user.id)).toEqual(before)
  })
}

test("A07 真实礼物下架后恢复原订单，并还原测试目录", async ({
  page,
  context,
}) => {
  const { gift } = preflight(cfg)
  const user = await login(context)
  const before = wallet(cfg, user.id)
  await loseResponses(page)
  await (await enter(page, gift)).click()
  await expect(retry(page)).toBeEnabled()
  const original = (await pending(page, user))!
  try {
    giftStatus(cfg, 0)
    await page.reload()
    await expect(
      page.getByTitle(`${gift.name} · ${gift.price} 币`, { exact: true })
    ).toHaveCount(0)
    await retry(page).click()
    await expect(retry(page)).toHaveCount(0)
    await audit([original.requestID], user, before, gift.price)
  } finally {
    giftStatus(cfg, 1)
  }
})

test("A09 真实订单成功、浏览器钱包读取失败时不重复下单", async ({
  page,
  context,
}) => {
  const { gift } = preflight(cfg)
  const user = await login(context)
  const before = wallet(cfg, user.id)
  let result: Committed | undefined
  const button = await enter(page, gift)
  await page.route("**/api/platform/v1/wallet", (route) =>
    route.fulfill({
      status: 503,
      contentType: "application/json",
      body: '{"code":"ACCEPTANCE_WALLET_READ_FAILURE"}',
    })
  )
  await page.route(giftPattern, async (route) => {
    const response = await route.fetch({ maxRetries: 0 })
    expect(response.status()).toBe(200)
    const body = await response.json()
    result = { requestID: body.order.request_id, orderNo: body.order.order_no }
    await route.fulfill({ response })
  })
  await button.click()
  await expect(page.getByText(/余额暂不可用，送礼已成功/)).toBeVisible()
  await expect(button).toBeDisabled()
  expect(await pending(page, user)).toBeNull()
  expect(result).toBeDefined()
  await audit([result!.requestID], user, before, gift.price)
})

test("A10 真实提交后浏览器等待超时，仍以原键恢复", async ({
  page,
  context,
}) => {
  const { gift } = preflight(cfg)
  const user = await login(context)
  const before = wallet(cfg, user.id)
  let committed: Committed | undefined
  let delayed: Promise<void> | undefined
  await page.route(giftPattern, async (route: Route) => {
    if (committed) return route.continue()
    const response = await route.fetch({ maxRetries: 0 })
    expect(response.status()).toBe(200)
    const body = await response.json()
    committed = {
      requestID: body.order.request_id,
      orderNo: body.order.order_no,
    }
    delayed = new Promise<void>((resolve) => setTimeout(resolve, 17000))
    await delayed
    // The browser's AbortSignal has cancelled this request; never manufacture a success response.
    await route.abort("timedout").catch(() => {})
  })
  await (await enter(page, gift)).click()
  await expect.poll(() => Boolean(committed)).toBe(true)
  await expect(retry(page)).toBeEnabled({ timeout: 25000 })
  const original = (await pending(page, user))!
  expect(original.requestID).toBe(committed!.requestID)
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  await delayed
  await audit([original.requestID], user, before, gift.price)
})

test("A08 最后停播：真实房间关闭后仍能确认已提交订单", async ({
  page,
  context,
}) => {
  const { gift, room } = preflight(cfg)
  const user = await login(context)
  expect(user.id, "account A must own the dedicated test room").toBe(
    room.anchorID
  )
  const before = wallet(cfg, user.id)
  await loseResponses(page)
  await (await enter(page, gift)).click()
  await expect(retry(page)).toBeEnabled()
  const original = (await pending(page, user))!
  expect(
    (
      await context.request.post(`/api/platform/v1/rooms/${cfg.roomID}/stop`)
    ).status()
  ).toBe(200)
  await expect
    .poll(
      async () => {
        const response = await context.request.get(
          `/api/platform/v1/rooms/${cfg.roomID}`
        )
        return response.status() === 200
          ? (await response.json()).status
          : `HTTP ${response.status()}`
      },
      { timeout: 45000 }
    )
    .toBe("CLOSED")
  await page.reload()
  await expect(
    page.getByRole("button", { name: "直播已结束", exact: true })
  ).toBeDisabled()
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  await audit([original.requestID], user, before, gift.price)
})
