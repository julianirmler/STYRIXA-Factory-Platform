import { test } from "node:test";
import assert from "node:assert/strict";
import { getSession, login, loginErrorMessage, normalizeCode, validateLogin } from "./auth.js";
import { ApiError } from "./api.js";

test("Code: nur Ziffern, Trennzeichen fallen weg", () => {
  assert.equal(normalizeCode("123 456"), "123456");
  assert.equal(normalizeCode("123-456\n"), "123456");
  assert.equal(normalizeCode(undefined), "");
});

test("Pflichtfelder und Code-Länge", () => {
  assert.deepEqual(validateLogin({ name: "admin", password: "x", code: "123 456" }), {});
  const e = validateLogin({ name: " ", password: "", code: "" });
  assert.deepEqual(Object.keys(e).sort(), ["code", "name", "password"]);
  assert.match(validateLogin({ name: "a", password: "x", code: "12345" }).code, /6 Ziffern/);
  assert.match(validateLogin({ name: "a", password: "x", code: "1234567" }).code, /6 Ziffern/);
});

test("Fehlermeldungen ohne technischen Text", () => {
  const msgs = [401, 429, 403, 500, 502, undefined].map((s) => loginErrorMessage(new ApiError(s, "intern: stack trace")));
  for (const m of msgs) {
    assert.ok(m.length > 10);
    assert.doesNotMatch(m, /HTTP|stack|intern|\d{3}/);
  }
  assert.match(loginErrorMessage(new ApiError(429)), /15 Minuten/);
  assert.equal(new Set(msgs).size, 5, "500 und 502 teilen sich eine Meldung");
});

function fakeFetch(responses) {
  const calls = [];
  globalThis.fetch = async (url, opts = {}) => {
    calls.push({ url, opts });
    const r = responses.shift();
    if (r instanceof Error) throw r;
    return new Response(r.body ?? "", { status: r.status, headers: { "Content-Type": "application/json" } });
  };
  return calls;
}

test("getSession: 401 liefert Betriebsart für Banner und Login", async () => {
  fakeFetch([{ status: 401, body: '{"error":"Bitte melde dich an.","env":"test"}' }]);
  assert.deepEqual(await getSession(), { env: "test", authenticated: false });
  fakeFetch([{ status: 200, body: '{"env":"prod","user":"admin"}' }]);
  assert.deepEqual(await getSession(), { env: "prod", user: "admin", authenticated: true });
  fakeFetch([{ status: 200, body: '{"env":"local"}' }]);
  assert.equal((await getSession()).env, "local");
  fakeFetch([{ status: 502 }]);
  await assert.rejects(getSession(), ApiError);
});

test("login: sendet nur Ziffern, wirft Status bei Fehler", async () => {
  const calls = fakeFetch([{ status: 200, body: '{"env":"test","user":"admin"}' }]);
  assert.deepEqual(await login({ name: " admin ", password: "pw", code: "123 456" }), { env: "test", user: "admin" });
  assert.equal(calls[0].url, "/api/auth/login");
  assert.equal(calls[0].opts.method, "POST");
  assert.deepEqual(JSON.parse(calls[0].opts.body), { name: "admin", password: "pw", code: "123456" });

  fakeFetch([{ status: 429, body: "Zu viele" }]);
  await assert.rejects(login({ name: "a", password: "b", code: "1" }), (e) => e.status === 429);
  fakeFetch([new TypeError("fetch failed")]);
  await assert.rejects(login({ name: "a", password: "b", code: "1" }), (e) => e.status === undefined);
});
