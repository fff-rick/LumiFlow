import { createServer } from "node:http"
import { once } from "node:events"
import { spawn } from "node:child_process"
import { cpSync } from "node:fs"
import { gzipSync } from "node:zlib"
import next from "next"

// Loopback-only upstream fixture. Orders and ledger here are simulated, never production data.
let options, balances, orders, ledger, attempts
let streamResponse
function reset() {
  options = {
    losses: 0,
    holdMs: 0,
    catalog: true,
    roomStatus: "LIVING",
    roomMissing: false,
    walletFailure: false,
  }
  balances = { 7: 1000, 8: 1000 }
  orders = new Map()
  ledger = []
  attempts = []
}
reset()
const json = (res, status, body) => {
  res.writeHead(status, { "content-type": "application/json" })
  res.end(JSON.stringify(body))
}
const upstream = createServer(async (req, res) => {
  let raw = ""
  for await (const chunk of req) raw += chunk
  let body
  try {
    body = raw ? JSON.parse(raw) : {}
  } catch {
    return json(res, 400, { code: "BAD_REQUEST" })
  }
  const path = new URL(req.url, "http://127.0.0.1").pathname
  if (req.method === "POST" && path === "/__test/reset") {
    reset()
    return json(res, 200, { ok: true })
  }
  if (req.method === "POST" && path === "/__test/config") {
    Object.assign(options, body)
    if (body.initialBalance !== undefined)
      balances = { 7: body.initialBalance, 8: body.initialBalance }
    return json(res, 200, { ok: true })
  }
  if (path === "/__test/state")
    return json(res, 200, {
      balances,
      orders: [...orders.values()],
      ledger,
      attempts,
    })
  if (path === "/__test/finish-stream") {
    streamResponse?.end("end\n")
    streamResponse = undefined
    return json(res, 200, { ok: true })
  }
  if (
    [
      "/api/v1/auth/login",
      "/api/v1/auth/register",
      "/api/v1/auth/oauth/sessions",
    ].includes(path)
  ) {
    if (body.password === "invalid")
      return json(res, 401, { code: "UNAUTHORIZED" })
    if (body.account === "missing-token") return json(res, 200, {})
    const userID = body.account === "user-8" ? 8 : 7
    return json(res, 200, {
      access_token: `e2e-user-${userID}`,
      expires_in_seconds: 900,
    })
  }
  if (path === "/api/v1/oauth/test/start") {
    res.writeHead(302, {
      location: "https://provider.invalid/authorize?state=g14-state",
      "set-cookie": [
        "oauth_state=g14-state; HttpOnly; SameSite=Lax; Path=/",
        "oauth_verifier=g14-verifier; HttpOnly; SameSite=Lax; Path=/",
      ],
    })
    return res.end()
  }
  if (path === "/api/v1/oauth/test/callback") {
    if (
      !req.headers.cookie?.includes("oauth_state=g14-state") ||
      !req.headers.cookie?.includes("oauth_verifier=g14-verifier")
    )
      return json(res, 400, { code: "INVALID_OAUTH_STATE" })
    res.writeHead(303, {
      location: "/login?oauth_code=test-once-code",
      "set-cookie": "oauth_state=; Max-Age=0; Path=/; HttpOnly",
    })
    return res.end()
  }
  if (path === "/api/v1/__test/video") {
    const video = Buffer.from("0123456789")
    if (req.headers.range === "bytes=2-5") {
      res.writeHead(206, {
        "content-type": "video/mp4",
        "content-length": 4,
        "content-range": "bytes 2-5/10",
        "accept-ranges": "bytes",
      })
      return res.end(video.subarray(2, 6))
    }
    res.writeHead(416, { "content-range": "bytes */10" })
    return res.end()
  }
  if (path === "/api/v1/__test/stream") {
    res.writeHead(200, { "content-type": "text/plain" })
    res.write("start\n")
    streamResponse = res
    return
  }
  if (path === "/api/v1/__test/compressed") {
    const data = gzipSync("LumiFlow 压缩响应\n".repeat(200))
    res.writeHead(200, {
      "content-type": "text/plain; charset=utf-8",
      "content-encoding": "gzip",
      "content-length": data.length,
    })
    return res.end(data)
  }
  const userID = Number(
    req.headers.authorization?.match(/^Bearer e2e-user-(7|8)$/)?.[1]
  )
  if (path === "/api/v1/me")
    return json(
      res,
      userID ? 200 : 401,
      userID
        ? { id: userID, nickname: `user-${userID}` }
        : { code: "UNAUTHORIZED" }
    )
  if (path === "/api/v1/gifts")
    return json(res, 200, {
      items: options.catalog ? [{ gift_id: 1, name: "Rose", price: 100 }] : [],
    })
  if (path === "/api/v1/wallet") {
    if (options.walletFailure && orders.size)
      return json(res, 503, { code: "WALLET_UNAVAILABLE" })
    return json(res, userID ? 200 : 401, { balance: balances[userID] })
  }
  if (path === "/api/v1/rooms/9") {
    return json(
      res,
      options.roomMissing ? 404 : 200,
      options.roomMissing
        ? { code: "ROOM_NOT_FOUND" }
        : {
            room_id: 9,
            anchor_id: 11,
            anchor_nickname: "测试主播",
            title: "G01 验收直播间",
            status: options.roomStatus,
          }
    )
  }
  if (path === "/api/v1/rooms/9/stats")
    return json(res, 200, { viewer_count: 1, like_count: 0 })
  if (path === "/api/v1/rooms/9/playback")
    return json(res, 200, { status: "IDLE" })
  if (path.endsWith("/messages") || path.endsWith("/recordings"))
    return json(res, 200, { items: [] })
  if (path.endsWith("/join"))
    return json(res, 200, {
      subscriptions: [],
      personal_channel: "test",
      heartbeat_interval_seconds: 60,
    })
  if (path === "/api/v1/realtime/token")
    return json(res, 503, { message: "验收环境未启用实时广播" })
  if (path.endsWith("/leave") || path.endsWith("/heartbeat"))
    return json(res, 200, {})
  if (req.method === "POST" && path === "/api/v1/rooms/9/gifts") {
    const requestID = req.headers["idempotency-key"]
    attempts.push({ requestID, actor: userID, ...body })
    if (!userID) return json(res, 401, { code: "UNAUTHORIZED" })
    if (body.expected_user_id !== userID)
      return json(res, 409, { code: "GIFT_USER_CHANGED" })
    let order = orders.get(requestID)
    if (
      order &&
      (order.user_id !== userID ||
        order.gift_id !== body.gift_id ||
        order.gift_count !== body.count)
    ) {
      return json(res, 409, { code: "IDEMPOTENCY_CONFLICT" })
    }
    if (!order) {
      if (balances[userID] < 100)
        return json(res, 409, { code: "INSUFFICIENT_BALANCE" })
      balances[userID] -= 100
      order = {
        order_no: `G${orders.size + 1}`,
        request_id: requestID,
        user_id: userID,
        room_id: 9,
        gift_id: body.gift_id,
        gift_name: "Rose",
        gift_count: body.count,
        status: "SUCCESS",
        total_amount: 100,
      }
      orders.set(requestID, order)
      ledger.push({ userID, requestID, amount: -100 })
    }
    if (options.losses > 0) {
      options.losses--
      req.socket.destroy()
      return
    }
    if (options.holdMs)
      await new Promise((resolve) => setTimeout(resolve, options.holdMs))
    return json(res, 200, { order })
  }
  return json(res, 404, { code: "NOT_FOUND" })
})
upstream.listen(18181, "127.0.0.1")
await once(upstream, "listening")
process.env.LUMIFLOW_API_ORIGIN = "http://127.0.0.1:18181"
let app, web, child
if (process.env.E2E_PRODUCTION === "1") {
  cpSync("public", ".next/standalone/public", { recursive: true })
  cpSync(".next/static", ".next/standalone/.next/static", { recursive: true })
  child = spawn(process.execPath, [".next/standalone/server.js"], {
    stdio: "inherit",
    env: {
      ...process.env,
      NODE_ENV: "production",
      HOSTNAME: "127.0.0.1",
      PORT: "18180",
    },
  })
  child.once("exit", (code) => process.exit(code ?? 1))
} else {
  app = next({ dev: true, hostname: "127.0.0.1", port: 18180 })
  await app.prepare()
  web = createServer(app.getRequestHandler())
  web.listen(18180, "127.0.0.1")
  await once(web, "listening")
}
for (const signal of ["SIGINT", "SIGTERM"]) {
  process.once(signal, async () => {
    if (child) {
      child.removeAllListeners("exit")
      child.kill("SIGTERM")
      await once(child, "exit")
    }
    web?.closeAllConnections()
    upstream.closeAllConnections()
    web?.close()
    upstream.close()
    await app?.close()
    process.exit(0)
  })
}
