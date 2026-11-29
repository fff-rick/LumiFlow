import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { pathToFileURL } from "node:url"

const configPath = new URL(
  "../../../acceptance/g01-g14/config.local.json",
  import.meta.url
)
export const reportDir = new URL(
  "../../../acceptance/g01-g14/reports/",
  import.meta.url
)

export function positive(value, label) {
  assert(
    Number.isSafeInteger(value) && value > 0,
    `${label} must be a positive safe integer`
  )
  return value
}

export function config() {
  const c = JSON.parse(readFileSync(configPath, "utf8"))
  const url = new URL(c.baseURL)
  assert(
    ["http:", "https:"].includes(url.protocol) &&
      !url.username &&
      !url.password &&
      url.pathname === "/" &&
      !url.search &&
      !url.hash,
    "baseURL must be a site origin"
  )
  c.baseURL = url.origin
  assert(
    typeof c.mysqlContainer === "string" &&
      /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(c.mysqlContainer),
    "invalid mysqlContainer"
  )
  for (const name of [c.commerceDatabase, c.roomDatabase])
    assert(
      typeof name === "string" && /^[a-zA-Z0-9_]+$/.test(name),
      "invalid database name"
    )
  assert(Number.isSafeInteger(c.roomID) && c.roomID >= 0, "invalid roomID")
  positive(c.giftID, "giftID")
  positive(c.creditTarget, "creditTarget")
  assert(c.creditTarget <= 100000000, "creditTarget exceeds dev-credit maximum")
  assert(
    Array.isArray(c.users) && c.users.length >= 4,
    "need A/B and at least two separate load accounts"
  )
  assert(
    new Set(c.users.map((u) => u.account)).size === c.users.length,
    "accounts must be distinct"
  )
  for (const u of c.users)
    assert(
      typeof u.account === "string" &&
        u.account &&
        typeof u.password === "string" &&
        u.password &&
        typeof u.nickname === "string" &&
        u.nickname,
      "incomplete test account"
    )
  return c
}

export function loadPlan(c) {
  const vus = positive(Number(process.env.G01_VUS || c.load.vus), "G01_VUS")
  const iterations = positive(
    Number(process.env.G01_ITERATIONS || c.load.iterations),
    "G01_ITERATIONS"
  )
  assert(
    vus <= c.users.length - 2,
    "one separate load account is required per VU"
  )
  return {
    vus,
    iterations,
    expectedOrders: positive(vus * iterations, "expectedOrders"),
  }
}

export function sql(c, query) {
  // Use the test container's own root secret; never copy it to host arguments or reports.
  return execFileSync(
    "docker",
    [
      "exec",
      "-i",
      c.mysqlContainer,
      "sh",
      "-c",
      'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --raw --skip-column-names --default-character-set=utf8mb4',
    ],
    {
      input: query,
      encoding: "utf8",
      timeout: 20000,
      maxBuffer: 16 * 1024 * 1024,
    }
  ).trim()
}

function jsonSQL(c, query) {
  const raw = sql(c, query)
  assert(raw, "database query returned no row")
  return JSON.parse(raw)
}

function key(value) {
  assert(
    typeof value === "string" && /^[a-zA-Z0-9:._-]{1,128}$/.test(value),
    "unsafe request key"
  )
  return `'${value}'`
}

export function wallet(c, userID) {
  positive(userID, "userID")
  return jsonSQL(
    c,
    `SELECT JSON_OBJECT('balance',COALESCE((SELECT balance FROM \`${c.commerceDatabase}\`.wallets WHERE user_id=${userID}),0),
    'orders',(SELECT COUNT(*) FROM \`${c.commerceDatabase}\`.gift_orders WHERE user_id=${userID}),
    'transactions',(SELECT COUNT(*) FROM \`${c.commerceDatabase}\`.wallet_transactions WHERE user_id=${userID} AND biz_type='GIFT'));`
  )
}

function outboxCount(c) {
  return jsonSQL(
    c,
    `SELECT JSON_OBJECT('count',COUNT(*)) FROM \`${c.commerceDatabase}\`.outbox_events WHERE aggregate_type='GIFT_ORDER';`
  ).count
}

export function preflight(c) {
  positive(c.roomID, "roomID: run prepare and start the room first")
  const gift = jsonSQL(
    c,
    `SELECT JSON_OBJECT('name',name,'price',price,'status',status) FROM \`${c.commerceDatabase}\`.gifts WHERE id=${c.giftID};`
  )
  positive(gift.price, "gift price")
  assert.equal(gift.status, 1, "test gift must be active")
  const room = jsonSQL(
    c,
    `SELECT JSON_OBJECT('anchorID',anchor_id,'status',status) FROM \`${c.roomDatabase}\`.live_rooms WHERE id=${c.roomID};`
  )
  assert.equal(
    room.status,
    "LIVING",
    "start OBS publishing and start the test room through the UI"
  )
  return { gift, room }
}

export function giftStatus(c, status) {
  assert(status === 0 || status === 1, "invalid gift status")
  sql(
    c,
    `UPDATE \`${c.commerceDatabase}\`.gifts SET status=${status},updated_at=NOW(3) WHERE id=${positive(c.giftID, "giftID")};`
  )
}

export function orders(c, selection) {
  const where = Array.isArray(selection)
    ? `o.request_id IN (${selection.map(key).join(",")})`
    : `o.request_id LIKE CONCAT(${key(selection)},'%')`
  if (Array.isArray(selection) && !selection.length) return []
  const db = `\`${c.commerceDatabase}\``
  return jsonSQL(
    c,
    `SELECT COALESCE(JSON_ARRAYAGG(row_data),JSON_ARRAY()) FROM (
    SELECT JSON_OBJECT('requestID',o.request_id,'orderNo',o.order_no,'userID',o.user_id,'roomID',o.room_id,
      'giftID',o.gift_id,'count',o.gift_count,'price',o.unit_price,'amount',o.total_amount,'status',o.status,
      'transactions',(SELECT COUNT(*) FROM ${db}.wallet_transactions t WHERE t.biz_type='GIFT' AND t.biz_id=o.order_no),
      'badTransactions',(SELECT COUNT(*) FROM ${db}.wallet_transactions t WHERE t.biz_type='GIFT' AND t.biz_id=o.order_no
        AND (t.user_id<>o.user_id OR t.amount<>-o.total_amount OR t.balance_before-t.balance_after<>o.total_amount)),
      'events',(SELECT COUNT(*) FROM ${db}.outbox_events e WHERE e.aggregate_type='GIFT_ORDER' AND e.aggregate_id=o.order_no),
      'badEvents',(SELECT COUNT(*) FROM ${db}.outbox_events e WHERE e.aggregate_type='GIFT_ORDER' AND e.aggregate_id=o.order_no AND e.event_type<>'gift.sent')
    ) AS row_data FROM ${db}.gift_orders o WHERE ${where}
  ) AS selected_orders;`
  )
}

export function assertOrders(c, requestIDs, expected) {
  const rows = orders(c, requestIDs)
  assert.equal(rows.length, requestIDs.length, "order count mismatch")
  assert.equal(
    new Set(rows.map((r) => r.requestID)).size,
    requestIDs.length,
    "duplicate request key"
  )
  for (const row of rows) {
    assert.equal(row.userID, expected.userID)
    assert.equal(row.roomID, c.roomID)
    assert.equal(row.giftID, c.giftID)
    assert.equal(row.count, 1)
    assert.equal(row.price, expected.price)
    assert.equal(row.amount, expected.price)
    assert.equal(row.status, 1)
    assert.equal(row.transactions, 1, `wallet rows for ${row.requestID}`)
    assert.equal(row.events, 1, `outbox rows for ${row.requestID}`)
    assert.equal(row.badTransactions + row.badEvents, 0)
  }
  return rows
}

async function api(c, path, method = "GET", body, cookie) {
  const response = await fetch(`${c.baseURL}/api/platform/v1${path}`, {
    method,
    redirect: "error",
    signal: AbortSignal.timeout(20000),
    headers: {
      "content-type": "application/json",
      ...(cookie ? { cookie } : {}),
    },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  })
  const value = await response.json()
  return { response, value }
}

async function session(c, user, register = false) {
  let result = await api(c, "/auth/login", "POST", {
    account: user.account,
    password: user.password,
  })
  if (register && result.response.status === 401)
    result = await api(c, "/auth/register", "POST", user)
  assert(
    result.response.ok,
    `login/register failed: HTTP ${result.response.status}; check the configured account without retrying registration blindly`
  )
  assert(!result.value.access_token, "BFF exposed access token")
  const cookie = result.response.headers
    .getSetCookie()
    .map((v) => v.split(";", 1)[0])
    .find((v) => v.startsWith("lumiflow_access_token="))
  assert(cookie, "session cookie missing")
  const me = await api(c, "/me", "GET", undefined, cookie)
  assert.equal(me.response.status, 200, "identity bridge failed")
  return { id: positive(me.value.id, "live identity ID"), cookie }
}

function save(file, value, exclusive = false) {
  mkdirSync(reportDir, { recursive: true })
  writeFileSync(
    new URL(file, reportDir),
    JSON.stringify(value, null, 2) + "\n",
    { mode: 0o600, flag: exclusive ? "wx" : "w" }
  )
}

async function prepare(c) {
  const sessions = []
  for (const user of c.users) {
    const s = await session(c, user, true)
    assert(
      !sessions.some((old) => old.id === s.id),
      "accounts resolved to the same live identity"
    )
    sessions.push(s)
    const balance = await api(c, "/wallet", "GET", undefined, s.cookie)
    assert.equal(balance.response.status, 200)
    assert(
      Number.isSafeInteger(balance.value.balance) && balance.value.balance >= 0,
      "invalid wallet balance"
    )
    const amount = c.creditTarget - balance.value.balance
    if (amount > 0) {
      const credit = await api(
        c,
        "/wallet/dev-credit",
        "POST",
        { amount },
        s.cookie
      )
      assert.equal(
        credit.response.status,
        200,
        "dev-credit must be enabled in the isolated test stack"
      )
      assert.equal(
        credit.value.balance,
        c.creditTarget,
        "wallet credit result mismatch"
      )
    }
    console.log(`Prepared live user ${s.id}; no credentials exported`)
  }
  if (!c.roomID) {
    const room = await api(
      c,
      "/rooms",
      "POST",
      { title: "G01-G14 独立验收直播间" },
      sessions[0].cookie
    )
    assert.equal(room.response.status, 201)
    c.roomID = positive(room.value.room_id, "created roomID")
    writeFileSync(configPath, JSON.stringify(c, null, 2) + "\n", {
      mode: 0o600,
    })
  }
  console.log(
    `roomID=${c.roomID}; login as account A at ${c.baseURL}/rooms/${c.roomID}, publish OBS and start the room before acceptance`
  )
}

async function main() {
  const [command, runID] = process.argv.slice(2)
  const c = config()
  if (command === "prepare") return prepare(c)
  assert(
    ["before", "after"].includes(command),
    "usage: node support.mjs prepare | before RUN_ID | after RUN_ID"
  )
  assert(
    /^[a-zA-Z0-9-]{8,40}$/.test(runID || ""),
    "RUN_ID must contain 8..40 letters/digits/dashes"
  )
  const prefix = `g01k6-${runID}-`
  if (command === "before") {
    const { gift } = preflight(c)
    const plan = loadPlan(c)
    assert.equal(
      orders(c, prefix).length,
      0,
      "RUN_ID already used; choose a new ID"
    )
    const users = []
    for (const u of c.users.slice(2)) {
      const s = await session(c, u)
      const state = wallet(c, s.id)
      assert(
        !users.some((old) => old.id === s.id),
        "load accounts must have distinct live IDs"
      )
      const needed = users.length < plan.vus ? plan.iterations * gift.price : 0
      assert(
        state.balance >= needed,
        "insufficient load wallet balance; top up in the test stack"
      )
      users.push({ id: s.id, ...state })
    }
    save(
      `${runID}-before.json`,
      {
        runID,
        baseURL: c.baseURL,
        roomID: c.roomID,
        giftID: c.giftID,
        price: gift.price,
        plan,
        users,
        outboxEvents: outboxCount(c),
      },
      true
    )
    console.log(
      `Baseline saved for ${plan.expectedOrders} logical orders; RUN_ID=${runID}`
    )
    return
  }
  rmSync(new URL(`${runID}-audit.json`, reportDir), { force: true })
  rmSync(new URL(`${runID}-observed.json`, reportDir), { force: true })
  const before = JSON.parse(
    readFileSync(new URL(`${runID}-before.json`, reportDir), "utf8")
  )
  // Preserve actual charges even when k6 stopped early or a threshold failed.
  const observedRows = orders(c, prefix)
  const observedUsers = before.users.map((user) => ({
    userID: user.id,
    before: { balance: user.balance, orders: user.orders },
    after: wallet(c, user.id),
  }))
  save(`${runID}-observed.json`, {
    runID,
    observedAt: new Date().toISOString(),
    rows: observedRows,
    users: observedUsers,
    outboxEventsBefore: before.outboxEvents,
    outboxEventsAfter: outboxCount(c),
  })
  const summary = JSON.parse(
    readFileSync(new URL(`${runID}-k6-summary.json`, reportDir), "utf8")
  )
  assert.equal(before.baseURL, c.baseURL)
  assert.equal(before.roomID, c.roomID)
  assert.equal(before.giftID, c.giftID)
  assert.equal(summary.runID, runID)
  assert.deepEqual(summary.plan, before.plan)
  assert.equal(
    summary.metrics.iterations?.values.count,
    before.plan.expectedOrders,
    "k6 incomplete"
  )
  assert.equal(summary.metrics.invariant_errors?.values.count, 0)
  assert.equal(summary.metrics.rate_limited?.values.count, 0)
  assert.equal(summary.metrics.checks?.values.rate, 1)
  assert(
    summary.metrics.business_success?.values.rate >= 0.999,
    "business success rate below target"
  )
  let thresholds = 0
  for (const metric of Object.values(summary.metrics))
    for (const [name, value] of Object.entries(metric.thresholds || {})) {
      thresholds++
      assert.equal(value.ok, true, `k6 threshold failed: ${name}`)
    }
  assert(thresholds > 0, "summary contains no evaluated thresholds")
  const rows = observedRows
  assert.equal(
    rows.length,
    before.plan.expectedOrders,
    "missing or extra orders in this run"
  )
  const result = []
  for (const [index, user] of before.users.entries()) {
    const own = rows.filter((row) => row.userID === user.id)
    const count = index < before.plan.vus ? before.plan.iterations : 0
    assert.equal(
      own.length,
      count,
      `unexpected order count for user ${user.id}`
    )
    assertOrders(
      c,
      own.map((row) => row.requestID),
      { userID: user.id, price: before.price }
    )
    const after = wallet(c, user.id)
    assert.equal(
      after.balance,
      user.balance - count * before.price,
      "wallet delta mismatch"
    )
    assert.equal(
      after.orders,
      user.orders + count,
      "out-of-run order or incorrect order count"
    )
    assert.equal(
      after.transactions,
      user.transactions + count,
      "missing or orphan wallet transaction"
    )
    result.push({
      userID: user.id,
      orders: count,
      balanceBefore: user.balance,
      balanceAfter: after.balance,
    })
  }
  assert(
    rows.every((row) => before.users.some((u) => u.id === row.userID)),
    "unrecognized charged user"
  )
  assert.equal(
    outboxCount(c),
    before.outboxEvents + before.plan.expectedOrders,
    "missing or orphan gift Outbox event; the test stack must have no concurrent writers"
  )
  save(`${runID}-audit.json`, {
    passed: true,
    runID,
    verifiedAt: new Date().toISOString(),
    orders: rows.length,
    users: result,
  })
  console.log(
    `PASS: ${rows.length} orders; one wallet transaction and one Outbox per order; balances reconcile`
  )
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href)
  main().catch((error) => {
    console.error(error.message)
    process.exitCode = 1
  })
