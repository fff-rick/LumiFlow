import http from "k6/http";
import { check } from "k6";
import { Counter, Trend } from "k6/metrics";

const cfg = JSON.parse(open(__ENV.G02_CONFIG));
if (!['hot', 'spread'].includes(cfg.mode) || !Number.isInteger(cfg.vus) || cfg.vus < 1 || cfg.users.length !== cfg.vus)
  throw new Error("invalid G02 fixture; use acceptance/g02/load.sh");
const invariantErrors = new Counter("invariant_errors");
const cycles = new Counter("completed_cycles");
const writeDuration = new Trend("write_duration", true);
const expectedCycles = cfg.vus * cfg.iterations;

export const options = {
  scenarios: {
    interaction: { executor: "per-vu-iterations", vus: cfg.vus, iterations: cfg.iterations, maxDuration: "15m" },
  },
  batch: 4,
  batchPerHost: 4,
  systemTags: ["status", "method", "name", "scenario", "expected_response"],
  summaryTrendStats: ["avg", "med", "p(95)", "p(99)", "max"],
  thresholds: {
    checks: ["rate==1"],
    invariant_errors: ["count==0"],
    completed_cycles: [`count==${expectedCycles}`],
    iterations: [`count==${expectedCycles}`],
    "http_reqs{phase:load}": [`count==${expectedCycles * 17}`],
    "http_req_failed{phase:load}": ["rate==0"],
    write_duration: [`p(95)<${cfg.p95MS}`, `p(99)<${cfg.p99MS}`],
    "write_duration{action:like}": [`p(95)<${cfg.p95MS}`],
    "write_duration{action:favorite}": [`p(95)<${cfg.p95MS}`],
  },
};

function params(user, name, phase = "load", key = "", expected = 200) {
  return {
    headers: {
      ...(user ? { Authorization: `Bearer ${user.token}` } : {}),
      ...(key ? { "Idempotency-Key": key } : {}),
    },
    tags: { name, phase },
    redirects: 0,
    timeout: "10s",
    responseCallback: http.expectedStatuses(expected),
  };
}
function json(response) { try { return response.json(); } catch (_) { return null; } }
function verify(ok, label) {
  invariantErrors.add(ok ? 0 : 1);
  check(ok, { [label]: (value) => value });
}
function inspect(response, user, action, active, exact = false) {
  writeDuration.add(response.timings.duration, { action });
  const body = json(response);
  const count = body?.[action === "like" ? "like_count" : "favorite_count"];
  const ok = response.status === 200 && body?.video_id === user.videoID &&
    body?.action_type === action.toUpperCase() && body?.active === active &&
    Number.isInteger(count) && count >= 0 && count <= cfg.vus &&
    (!exact || cfg.mode !== "spread" || count === (active ? 1 : 0));
  if (!ok) console.error(JSON.stringify({ stage: "write", action, expectedActive: active,
    status: response.status, actualActive: body?.active, count, apiError: body?.error,
    error: response.error, errorCode: response.error_code }));
  verify(ok, `${action}: committed response matches target and count`);
}
function write(user, action, active, key, exact = false) {
  const response = http.request(active ? "PUT" : "DELETE",
    `${cfg.baseURL}/api/videos/${user.videoID}/${action}`, null,
    params(user, `${action}:${active ? "put" : "delete"}`, "load", key));
  inspect(response, user, action, active, exact);
}

export function setup() {
  const user = cfg.users[0];
  for (const action of ["like", "favorite"]) {
    for (const method of ["PUT", "DELETE"]) {
      const cases = [
        { id: user.videoID, user: null, status: 401, label: "missing auth" },
        { id: 0, user, status: 400, label: "zero ID" },
        { id: "bad-id", user, status: 400, label: "malformed ID" },
        { id: cfg.missingVideoID, user, status: 404, label: "missing video" },
        { id: cfg.unpublishedVideoID, user, status: 404, label: "unpublished video" },
        { id: user.videoID, user, status: 400, key: "x".repeat(129), label: "oversized key" },
      ];
      for (const test of cases) {
        const response = http.request(method, `${cfg.baseURL}/api/videos/${test.id}/${action}`, null,
          params(test.user, `validation:${test.label}`, "validation", test.key, test.status));
        verify(response.status === test.status, `${method} ${action}: ${test.label}`);
      }
    }
  }
}

export default function () {
  const user = cfg.users[__VU - 1];
  const prefix = `${cfg.runID}-${__VU}-${__ITER}`;
  const finalActive = (__VU - 1) % 2 === 0;
  for (const action of ["like", "favorite"]) {
    const key = `${prefix}-${action}-on`;
    write(user, action, true, key, true);
    write(user, action, true, key, true);
    write(user, action, true, "", true);
    const states = [true, false, true, false];
    const responses = http.batch(states.map((active, index) => ({
      method: active ? "PUT" : "DELETE",
      url: `${cfg.baseURL}/api/videos/${user.videoID}/${action}`,
      params: params(user, `${action}:race`, "load", `${prefix}-${action}-race-${index}`),
    })));
    responses.forEach((response, index) => inspect(response, user, action, states[index]));
    // The explicit last write gives SQL reconciliation an unambiguous final state.
    write(user, action, finalActive, `${prefix}-${action}-final`, true);
  }
  const response = http.get(`${cfg.baseURL}/api/feed-items?scene=timeline&limit=100`, params(user, "feed:read"));
  const item = json(response)?.items?.find((item) => item.video_id === user.videoID);
  const feedOK = response.status === 200 && item?.liked === finalActive && item?.favorited === finalActive &&
    Number.isInteger(item?.like_count) && item.like_count >= 0 && item.like_count <= cfg.vus &&
    Number.isInteger(item?.favorite_count) && item.favorite_count >= 0 && item.favorite_count <= cfg.vus;
  if (!feedOK) console.error(JSON.stringify({ stage: "feed", status: response.status,
    apiError: json(response)?.error, found: Boolean(item), expectedActive: finalActive,
    liked: item?.liked, favorited: item?.favorited, error: response.error, errorCode: response.error_code }));
  verify(feedOK, "Feed flags match last committed target; counts remain bounded during concurrent writes");
  cycles.add(1);
}

export function handleSummary(data) {
  const metrics = data.metrics;
  const report = {
    plan: { runID: cfg.runID, mode: cfg.mode, vus: cfg.vus, iterations: cfg.iterations,
      expectedCycles, expectedLoadRequests: expectedCycles * 17, p95MS: cfg.p95MS, p99MS: cfg.p99MS },
    metrics,
  };
  return {
    [__ENV.G02_SUMMARY]: JSON.stringify(report, null, 2) + "\n",
    stdout: JSON.stringify({ mode: cfg.mode, vus: cfg.vus,
      requests: metrics["http_reqs{phase:load}"]?.values,
      writes: metrics.write_duration?.values,
      errors: metrics.invariant_errors?.values,
      checks: metrics.checks?.values }, null, 2) + "\n",
  };
}
