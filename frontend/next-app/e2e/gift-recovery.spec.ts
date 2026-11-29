import {
  expect,
  test,
  type APIRequestContext,
  type BrowserContext,
  type Page,
} from "@playwright/test"
import type { PendingGift } from "../lib/gift-request"

const origin = "http://127.0.0.1:18180"
const upstream = "http://127.0.0.1:18181"
const key = "lumiflow_pending_gift_v1:7:9"
const retry = (page: Page) =>
  page.getByRole("button", { name: /^(重试确认上一笔礼物|正在确认…)$/ })
const rose = (page: Page) => page.getByTitle("Rose · 100 币")
type State = {
  balances: Record<number, number>
  orders: { request_id: string; user_id: number }[]
  ledger: { userID: number; amount: number }[]
  attempts: { requestID: string; actor: number; expected_user_id: number }[]
}
async function state(request: APIRequestContext): Promise<State> {
  return (await request.get(`${upstream}/__test/state`)).json()
}
async function configure(
  request: APIRequestContext,
  config: Record<string, unknown>
) {
  expect(
    (await request.post(`${upstream}/__test/config`, { data: config })).ok()
  ).toBeTruthy()
}
async function login(context: BrowserContext, userID = 7) {
  const response = await context.request.post(
    `${origin}/api/platform/v1/auth/login`,
    {
      data: { account: `user-${userID}`, password: "test-only" },
    }
  )
  expect(response.ok()).toBeTruthy()
  expect((await response.json()).access_token).toBeUndefined()
  expect(
    (await context.cookies(origin)).find(
      (c) => c.name === "lumiflow_access_token"
    )?.httpOnly
  ).toBe(true)
}
async function enter(page: Page) {
  await page.goto("/rooms/9")
  await expect(page.getByRole("link", { name: /user-7$/ })).toBeVisible()
  await page.getByRole("button", { name: "进入直播间", exact: true }).click()
  await expect(rose(page)).toBeEnabled()
}
async function pending(page: Page): Promise<PendingGift | null> {
  return page.evaluate(
    (storageKey) => JSON.parse(localStorage.getItem(storageKey) ?? "null"),
    key
  )
}
async function loseFirstResponse(
  page: Page,
  context: BrowserContext,
  request: APIRequestContext
) {
  await configure(request, { losses: 1 })
  await login(context)
  await enter(page)
  await rose(page).click()
  await expect(retry(page)).toBeEnabled()
  return (await pending(page))!
}

test.beforeEach(async ({ request }) => {
  expect((await request.post(`${upstream}/__test/reset`)).ok()).toBeTruthy()
})

test("G01-B01 丢响应、刷新、连续确认保持一单一扣，确认后主动再送生成新键", async ({
  page,
  context,
  request,
}) => {
  await configure(request, { losses: 2 })
  await login(context)
  await enter(page)
  await rose(page).click()
  await expect(retry(page)).toBeEnabled()
  const original = (await pending(page))!
  expect(Object.keys(original).sort()).toEqual([
    "count",
    "giftID",
    "requestID",
    "roomID",
    "userID",
  ])
  await page.reload()
  await retry(page).click()
  await expect(retry(page)).toBeEnabled()
  expect((await pending(page))?.requestID).toBe(original.requestID)
  await page.reload()
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  await expect(page.getByText(/余额\s*900\s*币/)).toBeVisible()
  const confirmed = await state(request)
  expect(confirmed.orders).toHaveLength(1)
  expect(confirmed.ledger).toHaveLength(1)
  expect(confirmed.balances[7]).toBe(900)
  expect(confirmed.attempts.map((a) => a.requestID)).toEqual(
    Array(3).fill(original.requestID)
  )
  expect(await pending(page)).toBeNull()
  await page.getByRole("button", { name: "进入直播间", exact: true }).click()
  await rose(page).click()
  await expect(page.getByText(/余额\s*800\s*币/)).toBeVisible()
  const next = await state(request)
  expect(next.orders).toHaveLength(2)
  expect(next.orders[1].request_id).not.toBe(original.requestID)
})

test("G01-B02 两个真实标签页并行确认同一请求不会再次扣款", async ({
  page,
  context,
  request,
}) => {
  const original = await loseFirstResponse(page, context, request)
  const second = await context.newPage()
  await second.goto("/rooms/9")
  await expect(retry(second)).toBeEnabled()
  await configure(request, { holdMs: 800 })
  await Promise.all([retry(page).click(), retry(second).click()])
  await expect(retry(page)).toHaveCount(0)
  await expect(retry(second)).toHaveCount(0)
  expect(await pending(page)).toBeNull()
  expect(await pending(second)).toBeNull()
  const result = await state(request)
  expect(result.orders).toHaveLength(1)
  expect(result.ledger).toHaveLength(1)
  expect(result.attempts.map((a) => a.requestID)).toEqual([
    original.requestID,
    original.requestID,
  ])
})

test("G01-B03 Cookie 切换账号拒绝旧页扣款，两个账号的待确认记录隔离", async ({
  page,
  context,
  request,
}) => {
  const original = await loseFirstResponse(page, context, request)
  await login(context, 8)
  await retry(page).click()
  await expect(page.getByText(/登录账号已变化/)).toBeVisible()
  expect((await pending(page))?.requestID).toBe(original.requestID)
  const switched = await state(request)
  expect(switched.balances[8]).toBe(1000)
  expect(switched.attempts.at(-1)).toMatchObject({
    actor: 8,
    expected_user_id: 7,
  })
  await page.reload()
  await expect(page.getByRole("link", { name: /user-8$/ })).toBeVisible()
  await expect(retry(page)).toHaveCount(0)
  expect((await pending(page))?.requestID).toBe(original.requestID)
  await login(context, 7)
  await page.reload()
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  expect((await state(request)).ledger).toHaveLength(1)
})

test("G01-B04 余额为零、直播结束且礼物下架后仍可确认原请求", async ({
  page,
  context,
  request,
}) => {
  await configure(request, { losses: 1, initialBalance: 100 })
  await login(context)
  await enter(page)
  await rose(page).click()
  await expect(retry(page)).toBeEnabled()
  await configure(request, { catalog: false, roomStatus: "CLOSED" })
  await page.reload()
  await expect(
    page.getByRole("button", { name: "直播已结束", exact: true })
  ).toBeDisabled()
  await expect(rose(page)).toHaveCount(0)
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  await expect(page.getByText(/余额\s*0\s*币/)).toBeVisible()
  expect((await state(request)).ledger).toHaveLength(1)
})

test("G01-B05 房间读取失败时保留恢复入口", async ({
  page,
  context,
  request,
}) => {
  await loseFirstResponse(page, context, request)
  await configure(request, { roomMissing: true })
  await page.reload()
  await expect(page.getByText(/找不到该直播间/)).toBeVisible()
  await retry(page).click()
  await expect(page.getByText(/已确认送出 Rose/)).toBeVisible()
  await expect(retry(page)).toHaveCount(0)
  expect((await state(request)).ledger).toHaveLength(1)
})

test("G01-B06 成功后钱包读取失败仍明确报告订单成功", async ({
  page,
  context,
  request,
}) => {
  await configure(request, { walletFailure: true })
  await login(context)
  await enter(page)
  await rose(page).click()
  await expect(page.getByText(/余额暂不可用，送礼已成功/)).toBeVisible()
  await expect(retry(page)).toHaveCount(0)
  await expect(rose(page)).toBeDisabled()
  expect(await pending(page)).toBeNull()
  expect((await state(request)).ledger).toHaveLength(1)
})

test("G01-B07 浏览器存储写入失败时不发送请求", async ({
  page,
  context,
  request,
}) => {
  await page.addInitScript(() => {
    const original = Storage.prototype.setItem
    Storage.prototype.setItem = function (key, value) {
      if (key.startsWith("lumiflow_pending_gift_v1:"))
        throw new DOMException("quota", "QuotaExceededError")
      return original.call(this, key, value)
    }
  })
  await login(context)
  await enter(page)
  await rose(page).click()
  await expect(page.getByText(/无法读取或保存送礼记录/)).toBeVisible()
  expect((await state(request)).attempts).toHaveLength(0)
})

test("G01-B08 浏览器存储读取失败时禁用新送礼", async ({
  page,
  context,
  request,
}) => {
  await page.addInitScript(() => {
    const original = Storage.prototype.getItem
    Storage.prototype.getItem = function (key) {
      if (key.startsWith("lumiflow_pending_gift_v1:"))
        throw new DOMException("denied", "SecurityError")
      return original.call(this, key)
    }
  })
  await login(context)
  await page.goto("/rooms/9")
  await expect(page.getByText(/送礼记录无法读取/)).toBeVisible()
  await expect(rose(page)).toBeDisabled()
  expect((await state(request)).attempts).toHaveLength(0)
})

test("G01-B09 损坏记录不会被新请求覆盖", async ({ page, context, request }) => {
  await page.addInitScript(
    (storageKey) => localStorage.setItem(storageKey, "broken"),
    key
  )
  await login(context)
  await page.goto("/rooms/9")
  await expect(page.getByText(/送礼记录无法读取/)).toBeVisible()
  await expect(rose(page)).toBeDisabled()
  expect(
    await page.evaluate((storageKey) => localStorage.getItem(storageKey), key)
  ).toBe("broken")
  expect((await state(request)).attempts).toHaveLength(0)
})

test("G01-B10 成功后的记录清理失败仍可安全重复确认", async ({
  page,
  context,
  request,
}) => {
  await page.addInitScript(() => {
    const original = Storage.prototype.removeItem
    Storage.prototype.removeItem = function (key) {
      if (key.startsWith("lumiflow_pending_gift_v1:"))
        throw new DOMException("denied", "SecurityError")
      return original.call(this, key)
    }
  })
  await login(context)
  await enter(page)
  await rose(page).click()
  await expect(page.getByText(/送礼已成功，但本地记录未清除/)).toBeVisible()
  const original = (await pending(page))!
  await retry(page).click()
  await expect(retry(page)).toBeEnabled()
  expect((await pending(page))?.requestID).toBe(original.requestID)
  await expect(page.getByText(/余额\s*900\s*币/)).toBeVisible()
  expect((await state(request)).ledger).toHaveLength(1)
  await expect(
    page.locator("p").filter({ hasText: "赠送 Rose × 1" })
  ).toHaveCount(1)
})

test("G01-B11 同键不同参数显示冲突并保留原键", async ({
  page,
  context,
  request,
}) => {
  const original = await loseFirstResponse(page, context, request)
  await page.evaluate(
    ({ storageKey, value }) =>
      localStorage.setItem(storageKey, JSON.stringify({ ...value, giftID: 2 })),
    { storageKey: key, value: original }
  )
  await page.reload()
  await retry(page).click()
  await expect(page.getByText(/与原订单参数冲突/)).toBeVisible()
  expect((await pending(page))?.requestID).toBe(original.requestID)
  expect((await state(request)).ledger).toHaveLength(1)
})

test("G01-B12 缺少跨标签页锁时明确提示并禁用新送礼", async ({
  page,
  context,
  request,
}) => {
  await page.addInitScript(() =>
    Object.defineProperty(navigator, "locks", { value: undefined })
  )
  await login(context)
  await page.goto("/rooms/9")
  await expect(page.getByText(/当前浏览器暂不支持安全送礼/)).toBeVisible()
  await expect(rose(page)).toBeDisabled()
  expect((await state(request)).attempts).toHaveLength(0)
})

test("G01-B13 提交后等待响应超时仍使用原键恢复", async ({
  page,
  context,
  request,
}) => {
  const sentKeys: (string | undefined)[] = []
  page.on("request", (outgoing) => {
    if (
      outgoing.method() === "POST" &&
      outgoing.url().endsWith("/rooms/9/gifts")
    ) {
      sentKeys.push(outgoing.headers()["idempotency-key"])
    }
  })
  await configure(request, { holdMs: 20000 })
  await login(context)
  await enter(page)
  await rose(page).click()
  await expect.poll(async () => (await state(request)).orders.length).toBe(1)
  await expect(retry(page)).toBeEnabled({ timeout: 25000 })
  const original = (await pending(page))!
  await configure(request, { holdMs: 0 })
  await retry(page).click()
  await expect(retry(page)).toHaveCount(0)
  const result = await state(request)
  expect(result.orders).toHaveLength(1)
  expect(result.ledger).toHaveLength(1)
  expect(sentKeys).toEqual([original.requestID, original.requestID])
  expect(result.attempts.map((a) => a.requestID)).toEqual([
    original.requestID,
    original.requestID,
  ])
})
