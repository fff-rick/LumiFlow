import { expect, test } from "@playwright/test"

const upstream = "http://127.0.0.1:18181"
const origin = "http://127.0.0.1:18180"

test.beforeEach(async ({ request }) => {
  expect((await request.post(`${upstream}/__test/reset`)).ok()).toBeTruthy()
})

for (const route of ["login", "register", "oauth/sessions"]) {
  test(`G14 auth/${route} 将令牌转换成 HttpOnly Cookie 并支持读取用户`, async ({
    context,
  }) => {
    const response = await context.request.post(
      `/api/platform/v1/auth/${route}`,
      {
        data: {
          account: "user-7",
          password: "test-only",
          code: "test-once-code",
        },
        headers: { "x-forwarded-proto": "https" },
      }
    )
    expect(response.status()).toBe(200)
    expect(await response.json()).toEqual({ expires_in_seconds: 900 })
    expect(response.headers()["x-middleware-set-cookie"]).toBeUndefined()
    expect(response.headers()["set-cookie"]).toMatch(/; Secure/i)
    const cookie = (await context.cookies(origin)).find(
      (c) => c.name === "lumiflow_access_token"
    )
    expect(cookie).toMatchObject({
      httpOnly: true,
      secure: true,
      sameSite: "Lax",
      path: "/",
    })
    const me = await context.request.get("/api/platform/v1/me")
    expect(me.status()).toBe(200)
    expect(await me.json()).toMatchObject({ id: 7 })
    const logout = await context.request.delete("/api/session")
    expect(logout.status()).toBe(204)
    expect((await context.request.get("/api/platform/v1/me")).status()).toBe(
      401
    )
  })
}

test("G14 登录拒绝和缺少令牌的成功响应都不创建会话", async ({ context }) => {
  for (const [data, status] of [
    [{ password: "invalid" }, 401],
    [{ account: "missing-token" }, 502],
  ] as const) {
    const response = await context.request.post("/api/platform/v1/auth/login", {
      data,
    })
    expect(response.status()).toBe(status)
    expect(response.headers()["set-cookie"]).toBeUndefined()
  }
  expect(await context.cookies(origin)).toHaveLength(0)
})

test("G14 OAuth 起始及回调保留重定向和多个状态 Cookie", async ({ context }) => {
  const start = await context.request.get(
    "/api/oauth/test/start?return_to=%2Frooms%2F9",
    { maxRedirects: 0 }
  )
  expect(start.status()).toBe(302)
  expect(start.headers()["location"]).toBe(
    "https://provider.invalid/authorize?state=g14-state"
  )
  expect(
    start.headersArray().filter((h) => h.name.toLowerCase() === "set-cookie")
  ).toHaveLength(2)
  const callback = await context.request.get(
    "/api/oauth/test/callback?code=test&state=g14-state",
    { maxRedirects: 0 }
  )
  expect(callback.status()).toBe(303)
  expect(callback.headers()["location"]).toBe(
    "/login?oauth_code=test-once-code"
  )
  expect(
    (await context.cookies(origin)).find((c) => c.name === "oauth_state")
  ).toBeUndefined()
})

test("G14 视频 Range 保留 206 分段和 416 越界语义", async ({ request }) => {
  const response = await request.get("/api/platform/v1/__test/video", {
    headers: { range: "bytes=2-5" },
  })
  expect(response.status()).toBe(206)
  expect(response.headers()).toMatchObject({
    "content-range": "bytes 2-5/10",
    "accept-ranges": "bytes",
    "content-type": "video/mp4",
  })
  expect(await response.text()).toBe("2345")
  const invalid = await request.get("/api/platform/v1/__test/video", {
    headers: { range: "bytes=99-" },
  })
  expect(invalid.status()).toBe(416)
  expect(invalid.headers()["content-range"]).toBe("bytes */10")
})

test("G14 BFF 在上游结束前交付首段流式内容", async ({ request }) => {
  const response = await fetch(`${origin}/api/platform/v1/__test/stream`, {
    headers: { "accept-encoding": "identity" },
    signal: AbortSignal.timeout(10000),
  })
  expect(response.status).toBe(200)
  const reader = response.body!.getReader()
  const first = await reader.read()
  expect(new TextDecoder().decode(first.value)).toBe("start\n")
  expect(first.done).toBe(false)
  expect(
    (await request.post(`${upstream}/__test/finish-stream`)).ok()
  ).toBeTruthy()
  let tail = ""
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    tail += new TextDecoder().decode(value)
  }
  expect(tail).toBe("end\n")
})

test("G14 压缩上游响应经过 BFF 后正文完整且后续请求正常", async ({
  request,
}) => {
  const response = await request.get("/api/platform/v1/__test/compressed")
  expect(response.status()).toBe(200)
  expect(await response.text()).toBe("LumiFlow 压缩响应\n".repeat(200))
  expect((await request.get("/api/platform/v1/gifts")).status()).toBe(200)
})
