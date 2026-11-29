import assert from "node:assert/strict"
import { createServer } from "node:http"
import { once } from "node:events"
import { readFileSync } from "node:fs"
import test from "node:test"
import ts from "typescript"

// Use the installed compiler so Node builds without native TypeScript also run these tests.
const source = readFileSync(
  new URL("../lib/gift-request.ts", import.meta.url),
  "utf8"
)
const { outputText } = ts.transpileModule(source, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
})
const { giftStorageKey, readPendingGift, submitGift } = await import(
  `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`
)

function fixture() {
  const values = new Map()
  const storage = {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => values.set(key, value),
    removeItem: (key) => values.delete(key),
  }
  let tail = Promise.resolve()
  const locks = {
    request(_name, callback) {
      const result = tail.then(callback)
      tail = result.catch(() => {})
      return result
    },
  }
  let sequence = 0
  return {
    storage,
    locks,
    userID: 7,
    roomID: 9,
    giftID: 1,
    idFactory: () => `request-${++sequence}`,
  }
}

function success(init) {
  const body = JSON.parse(init.body)
  return Response.json({
    order: {
      order_no: `G-${init.headers["Idempotency-Key"]}`,
      request_id: init.headers["Idempotency-Key"],
      user_id: body.expected_user_id,
      room_id: 9,
      gift_id: body.gift_id,
      gift_name: "Rose",
      gift_count: body.count,
      status: "SUCCESS",
    },
  })
}

const lostResponse = async () => {
  throw new TypeError("response lost")
}

test("commit then lose HTTP responses: reload and retry uses one order, charge and ledger entry", async (t) => {
  const f = fixture()
  const orders = new Map()
  const ledger = []
  let balance = 1000
  let losses = 2
  const server = createServer(async (req, res) => {
    let raw = ""
    for await (const chunk of req) raw += chunk
    const body = JSON.parse(raw)
    const key = req.headers["idempotency-key"]
    // This server models a committed business result before destroying the response socket.
    if (!orders.has(key)) {
      balance -= 100
      ledger.push({ key, amount: -100 })
      orders.set(key, {
        order_no: `G${orders.size + 1}`,
        request_id: key,
        user_id: body.expected_user_id,
        room_id: 9,
        gift_id: body.gift_id,
        gift_name: "Rose",
        gift_count: body.count,
        status: "SUCCESS",
      })
    }
    if (losses-- > 0) return req.socket.destroy()
    res.setHeader("content-type", "application/json")
    res.end(JSON.stringify({ order: orders.get(key) }))
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  t.after(() => {
    server.closeAllConnections()
    server.close()
  })
  const fetcher = (path, init) =>
    fetch(`http://127.0.0.1:${server.address().port}${path}`, init)
  assert.equal((await submitGift({ ...f, fetcher })).state, "pending")
  const pending = readPendingGift(f.storage, 7, 9)
  assert.deepEqual(Object.keys(pending).sort(), [
    "count",
    "giftID",
    "requestID",
    "roomID",
    "userID",
  ])
  const retry = {
    ...f,
    giftID: undefined,
    requestID: pending.requestID,
    fetcher,
  }
  assert.equal((await submitGift(retry)).state, "pending")
  assert.equal((await submitGift({ ...retry })).state, "confirmed")
  assert.equal(readPendingGift(f.storage, 7, 9), null)
  assert.equal(orders.size, 1)
  assert.equal(ledger.length, 1)
  assert.equal(balance, 900)
  assert.equal((await submitGift({ ...f, fetcher })).state, "confirmed")
  assert.equal(orders.size, 2)
  assert.equal(balance, 800)
})

test("two tabs confirming the same saved intent cannot create another intent", async () => {
  const f = fixture()
  await submitGift({ ...f, fetcher: lostResponse })
  const requestID = readPendingGift(f.storage, 7, 9).requestID
  let calls = 0
  const fetcher = async (_path, init) => {
    calls++
    return success(init)
  }
  const results = await Promise.all([
    submitGift({ ...f, requestID, fetcher }),
    submitGift({ ...f, requestID, fetcher }),
  ])
  assert.deepEqual(
    results.map((r) => r.state),
    ["confirmed", "changed"]
  )
  assert.equal(calls, 1)
})

test("a pending intent blocks new gifts and remains available outside the gift catalog", async () => {
  const f = fixture()
  await submitGift({ ...f, fetcher: lostResponse })
  let calls = 0
  assert.equal(
    (
      await submitGift({
        ...f,
        giftID: 2,
        fetcher: async () => {
          calls++
        },
      })
    ).state,
    "pending"
  )
  const requestID = readPendingGift(f.storage, 7, 9).requestID
  assert.equal(
    (
      await submitGift({
        ...f,
        giftID: undefined,
        requestID,
        fetcher: async (_path, init) => success(init),
      })
    ).state,
    "confirmed"
  )
  assert.equal(calls, 0)
})

test("account and room isolation: another account cannot reuse or remove the original intent", async () => {
  const f = fixture()
  await submitGift({ ...f, fetcher: lostResponse })
  const original = readPendingGift(f.storage, 7, 9)
  const result = await submitGift({
    ...f,
    userID: 8,
    requestID: original.requestID,
    fetcher: lostResponse,
  })
  assert.equal(result.state, "changed")
  assert.equal(readPendingGift(f.storage, 8, 9), null)
  assert.equal(readPendingGift(f.storage, 7, 10), null)
  assert.deepEqual(readPendingGift(f.storage, 7, 9), original)
})

test("first-attempt business rejection clears the intent, uncertain failures and conflicts retain it", async () => {
  for (const [status, code, state] of [
    [409, "INSUFFICIENT_BALANCE", "rejected"],
    [409, "GIFT_OFFLINE", "rejected"],
    [409, "IDEMPOTENCY_CONFLICT", "pending"],
    [409, "GIFT_USER_CHANGED", "pending"],
    [401, "UNAUTHORIZED", "pending"],
    [403, "FORBIDDEN", "pending"],
    [408, "TIMEOUT", "pending"],
    [429, "GIFT_RATE_LIMITED", "pending"],
    [500, "GIFT_FAILED", "pending"],
    [400, "UNKNOWN_ERROR", "pending"],
  ]) {
    const f = fixture()
    const result = await submitGift({
      ...f,
      fetcher: async () => Response.json({ code }, { status }),
    })
    assert.equal(result.state, state, code)
    assert.equal(
      readPendingGift(f.storage, 7, 9) !== null,
      state === "pending",
      code
    )
  }
})

test("a rejection after an uncertain attempt never clears an earlier possibly committed intent", async () => {
  const f = fixture()
  await submitGift({ ...f, fetcher: lostResponse })
  const original = readPendingGift(f.storage, 7, 9)
  const result = await submitGift({
    ...f,
    requestID: original.requestID,
    fetcher: async () =>
      Response.json({ code: "GIFT_OFFLINE" }, { status: 409 }),
  })
  assert.equal(result.state, "pending")
  assert.deepEqual(readPendingGift(f.storage, 7, 9), original)
})

test("storage read/write failure, corrupt records and missing cross-tab locks prevent network writes", async () => {
  for (const mode of ["read", "write", "corrupt", "locks"]) {
    const f = fixture()
    let calls = 0
    if (mode === "read")
      f.storage.getItem = () => {
        throw new Error("denied")
      }
    if (mode === "write")
      f.storage.setItem = () => {
        throw new Error("quota")
      }
    if (mode === "corrupt") f.storage.setItem(giftStorageKey(7, 9), "broken")
    await assert.rejects(
      submitGift({
        ...f,
        locks: mode === "locks" ? undefined : f.locks,
        fetcher: async () => {
          calls++
        },
      })
    )
    assert.equal(calls, 0, mode)
    if (mode === "corrupt")
      assert.equal(f.storage.getItem(giftStorageKey(7, 9)), "broken")
  }
})

test("cleanup failure reports confirmed success and keeps a safely replayable intent", async () => {
  const f = fixture()
  f.storage.removeItem = () => {
    throw new Error("denied")
  }
  const first = await submitGift({
    ...f,
    fetcher: async (_path, init) => success(init),
  })
  assert.equal(first.state, "confirmed")
  assert.match(first.message, /送礼已成功/)
  const original = readPendingGift(f.storage, 7, 9)
  const replay = await submitGift({
    ...f,
    requestID: original.requestID,
    fetcher: async (_path, init) => success(init),
  })
  assert.equal(replay.order.order_no, first.order.order_no)
})

test("an old response cannot delete a newer intent or another account's intent", async () => {
  const f = fixture()
  const result = await submitGift({
    ...f,
    fetcher: async (_path, init) => {
      const pending = readPendingGift(f.storage, 7, 9)
      f.storage.setItem(
        giftStorageKey(7, 9),
        JSON.stringify({ ...pending, requestID: "newer-request" })
      )
      f.storage.setItem(
        giftStorageKey(8, 9),
        JSON.stringify({ ...pending, userID: 8, requestID: "other-account" })
      )
      return success(init)
    },
  })
  assert.equal(result.state, "confirmed")
  assert.equal(readPendingGift(f.storage, 7, 9).requestID, "newer-request")
  assert.equal(readPendingGift(f.storage, 8, 9).requestID, "other-account")
})

test("unreadable success and mismatched orders retain the pending key", async () => {
  for (const fetcher of [
    async () => new Response("invalid json"),
    async () => Response.json({ order: { order_no: "unexpected" } }),
    async (_path, init) => {
      const data = await success(init).json()
      data.order.user_id = 8
      return Response.json(data)
    },
  ]) {
    const f = fixture()
    assert.equal((await submitGift({ ...f, fetcher })).state, "pending")
    assert.equal(readPendingGift(f.storage, 7, 9).requestID, "request-1")
  }
})
