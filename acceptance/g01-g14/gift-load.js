import http from "k6/http";
import exec from "k6/execution";
import { check, fail, sleep } from "k6";
import { Counter, Rate } from "k6/metrics";

const cfg = JSON.parse(open("./config.local.json"));
const runID = __ENV.G01_RUN_ID || "";
if (!/^[a-zA-Z0-9-]{8,40}$/.test(runID))
  throw new Error("set a fresh G01_RUN_ID (8..40 letters/digits/dashes)");
const baseline = JSON.parse(open(`./reports/${runID}-before.json`));
const base = cfg.baseURL.replace(/\/$/, "");
function integer(raw, label, min = 1) {
  const n = Number(raw);
  if (!Number.isSafeInteger(n) || n < min) throw new Error(`invalid ${label}`);
  return n;
}
const vus = integer(__ENV.G01_VUS || cfg.load.vus, "G01_VUS");
const iterations = integer(
  __ENV.G01_ITERATIONS || cfg.load.iterations,
  "G01_ITERATIONS",
);
const copies = integer(cfg.load.copies, "load.copies", 2);
if (copies > 8) throw new Error("load.copies must be 2..8");
if (cfg.users.length - 2 < Math.max(2, vus))
  throw new Error(
    "need separate load accounts for all VUs and at least two accounts",
  );
if (
  baseline.baseURL !== base ||
  baseline.roomID !== cfg.roomID ||
  baseline.giftID !== cfg.giftID ||
  baseline.runID !== runID ||
  baseline.plan.vus !== vus ||
  baseline.plan.iterations !== iterations
)
  throw new Error(
    "baseline/config/plan mismatch: run support.mjs before with the same G01_VUS and G01_ITERATIONS",
  );
const pace = Number(cfg.load.paceSeconds);
if (!Number.isFinite(pace) || pace < 0.5)
  throw new Error("paceSeconds must be >= 0.5");
const plan = { vus, iterations, expectedOrders: vus * iterations };
const invariantErrors = new Counter("invariant_errors");
const businessSuccess = new Rate("business_success");
const limited = new Counter("rate_limited");

export const options = {
  setupTimeout: "2m",
  teardownTimeout: "30s",
  batchPerHost: 8,
  systemTags: ["status", "method", "name", "scenario", "expected_response"],
  scenarios: {
    gift_recovery: {
      executor: "per-vu-iterations",
      vus,
      iterations,
      maxDuration: cfg.load.maxDuration || "10m",
      gracefulStop: "30s",
      tags: { phase: "load" },
    },
  },
  thresholds: {
    checks: ["rate==1"],
    business_success: ["rate>=0.999"],
    invariant_errors: ["count==0"],
    rate_limited: ["count==0"],
    iterations: [`count==${plan.expectedOrders}`],
    "http_req_failed{phase:load}": ["rate<0.001"],
    "http_req_duration{phase:load}": [
      `p(95)<${integer(__ENV.G01_P95_MS || cfg.load.p95MS, "p95MS")}`,
      `p(99)<${integer(__ENV.G01_P99_MS || cfg.load.p99MS, "p99MS")}`,
    ],
  },
};

function params(cookie, op, expected = 200, requestID) {
  return {
    headers: {
      "Content-Type": "application/json",
      ...(cookie ? { Cookie: cookie } : {}),
      ...(requestID ? { "Idempotency-Key": requestID } : {}),
    },
    tags: { name: op },
    timeout: "20s",
    redirects: 0,
    responseCallback: http.expectedStatuses(expected),
  };
}
function json(response) {
  try {
    return response.json();
  } catch (_) {
    return null;
  }
}
function observe(response) {
  limited.add(response.status === 429 ? 1 : 0);
}
function requireSetup(ok, label) {
  if (!ok)
    fail(
      `setup failed: ${label}; credentials and response bodies are intentionally omitted`,
    );
}

export function setup() {
  const room = http.get(
    `${base}/api/platform/v1/rooms/${cfg.roomID}`,
    params("", "setup:room"),
  );
  requireSetup(
    room.status === 200 && json(room)?.status === "LIVING",
    "room must be LIVING",
  );
  const catalog = http.get(
    `${base}/api/platform/v1/gifts`,
    params("", "setup:gifts"),
  );
  const gift = json(catalog)?.items?.find((g) => g.gift_id === cfg.giftID);
  requireSetup(
    catalog.status === 200 && gift?.price === baseline.price,
    "active gift/price changed",
  );
  const users = cfg.users.slice(2).map((u, index) => {
    // Independent setup jars prevent one login from replacing another user's session.
    const jar = new http.CookieJar();
    const login = http.post(
      `${base}/api/platform/v1/auth/login`,
      JSON.stringify({ account: u.account, password: u.password }),
      {
        ...params("", "setup:login"),
        jar,
      },
    );
    const body = json(login);
    requireSetup(
      login.status === 200 &&
        body &&
        !Object.prototype.hasOwnProperty.call(body, "access_token"),
      "BFF login/token redaction",
    );
    const session = jar.cookiesForURL(base).lumiflow_access_token?.[0];
    requireSetup(Boolean(session), "HttpOnly session cookie missing");
    const cookie = `lumiflow_access_token=${session}`;
    const me = http.get(
      `${base}/api/platform/v1/me`,
      params(cookie, "setup:me"),
    );
    const wallet = http.get(
      `${base}/api/platform/v1/wallet`,
      params(cookie, "setup:wallet"),
    );
    requireSetup(
      me.status === 200 && json(me)?.id === baseline.users[index]?.id,
      "live identity mismatch",
    );
    requireSetup(
      wallet.status === 200 &&
        json(wallet)?.balance === baseline.users[index]?.balance,
      "wallet changed since baseline",
    );
    return { id: json(me).id, cookie };
  });
  return { users };
}

export default function (data) {
  const index = exec.vu.idInTest - 1;
  const user = data.users[index];
  const other = data.users[(index + 1) % data.users.length];
  const id = `g01k6-${runID}-${exec.vu.idInTest}-${exec.vu.iterationInInstance}`;
  const url = `${base}/api/platform/v1/rooms/${cfg.roomID}/gifts`;
  const body = { gift_id: cfg.giftID, count: 1, expected_user_id: user.id };
  invariantErrors.add(0);
  limited.add(0);
  const replies = http.batch(
    Array.from({ length: copies }, () => ({
      method: "POST",
      url,
      body: JSON.stringify(body),
      params: params(
        user.cookie,
        "POST /rooms/:id/gifts duplicate batch",
        200,
        id,
      ),
    })),
  );
  let reference = null;
  let newOrders = 0;
  let ok = true;
  for (const response of replies) {
    observe(response);
    const result = json(response);
    const order = result?.order;
    const valid =
      response.status === 200 &&
      order?.status === "SUCCESS" &&
      order.request_id === id &&
      order.user_id === user.id &&
      order.room_id === cfg.roomID &&
      order.gift_id === cfg.giftID &&
      order.gift_count === 1 &&
      order.total_amount === baseline.price &&
      typeof order.order_no === "string";
    ok =
      check(valid, {
        "duplicate response matches original intent": (v) => v,
      }) && ok;
    if (valid) {
      if (reference === null) reference = order.order_no;
      if (reference !== order.order_no) {
        invariantErrors.add(1);
        ok = false;
      }
      if (result.idempotent_replay === false) newOrders++;
      else if (result.idempotent_replay !== true) {
        invariantErrors.add(1);
        ok = false;
      }
    }
  }
  const singleCommit = reference !== null && newOrders === 1;
  check(singleCommit, {
    "concurrent duplicates create exactly one order": (v) => v,
  });
  if (!singleCommit) invariantErrors.add(1);
  ok = singleCommit && ok;

  const conflict = http.post(
    url,
    JSON.stringify({ ...body, count: 2 }),
    params(user.cookie, "POST /gifts expected conflict", 409, id),
  );
  observe(conflict);
  ok =
    check(conflict, {
      "same key different count rejects with conflict": (r) =>
        r.status === 409 && json(r)?.code === "IDEMPOTENCY_CONFLICT",
    }) && ok;
  const changed = http.post(
    url,
    JSON.stringify(body),
    params(
      other.cookie,
      "POST /gifts expected account change",
      409,
      `${id}-wrong`,
    ),
  );
  observe(changed);
  ok =
    check(changed, {
      "wrong shared account rejects before debit": (r) =>
        r.status === 409 && json(r)?.code === "GIFT_USER_CHANGED",
    }) && ok;

  const reads = http.batch([
    {
      method: "GET",
      url: `${base}/api/platform/v1/wallet`,
      params: params(user.cookie, "GET /wallet"),
    },
    {
      method: "GET",
      url: `${base}/api/platform/v1/rooms/${cfg.roomID}`,
      params: params("", "GET /rooms/:id"),
    },
  ]);
  reads.forEach(observe);
  const expectedBalance =
    baseline.users[index].balance -
    (exec.vu.iterationInInstance + 1) * baseline.price;
  ok =
    check(reads[0], {
      "wallet equals one debit per logical intent": (r) =>
        r.status === 200 && json(r)?.balance === expectedBalance,
    }) && ok;
  ok =
    check(reads[1], {
      "room remains living under load": (r) =>
        r.status === 200 && json(r)?.status === "LIVING",
    }) && ok;
  if (!ok) invariantErrors.add(1);
  businessSuccess.add(ok);
  sleep(pace);
}

export function handleSummary(data) {
  // Export metrics only: setup data contains session cookies and must never enter reports.
  const result = {
    runID,
    plan,
    roomID: cfg.roomID,
    giftID: cfg.giftID,
    metrics: data.metrics,
    checks: data.root_group,
  };
  const brief = {
    runID,
    expectedOrders: plan.expectedOrders,
    completed: data.metrics.iterations?.values.count || 0,
    businessSuccess: data.metrics.business_success?.values.rate,
    invariantErrors: data.metrics.invariant_errors?.values.count,
    report: `acceptance/g01-g14/reports/${runID}-k6-summary.json`,
    next: `node frontend/next-app/acceptance/support.mjs after ${runID}`,
  };
  return {
    [`acceptance/g01-g14/reports/${runID}-k6-summary.json`]: JSON.stringify(
      result,
      null,
      2,
    ),
    stdout: JSON.stringify(brief, null, 2) + "\n",
  };
}
