import assert from "node:assert/strict";
import test from "node:test";
import { rustPreviewTarget, sendRustPreview } from "./rust-chat-preview.mjs";

test("preview needs explicit opt-in and a loopback page and host", () => {
  const page = "http://localhost:4400/?rustChat=1";
  assert.equal(rustPreviewTarget(page, "http://127.0.0.1:8790/"), "http://127.0.0.1:8790");
  for (const address of ["https://example.com", "http://localhost.example.com", "http://localhost@ex.com", "http://test@localhost", "http://localhost/forward"]) {
    assert.equal(rustPreviewTarget(page, address), null);
  }
  assert.equal(rustPreviewTarget("https://example.com/?rustChat=1", "http://localhost:8790"), null);
  assert.equal(rustPreviewTarget("http://localhost:4400/", "http://localhost:8790"), null);
});

test("only sends a bounded-shape text chat to the local authenticated path", async () => {
  const output = await sendRustPreview("http://127.0.0.1:8790", "fixture-token", "demo", "Hello", async (url, options) => {
    assert.equal(url, "http://127.0.0.1:8790/v1/chat/experimental");
    assert.equal(options.headers.authorization, "Bearer fixture-token");
    assert.equal(options.redirect, "error");
    assert.deepEqual(JSON.parse(options.body), { agent: "default", thread: "demo", message: "Hello" });
    return { ok: true, json: async () => ({ text: "Verified reply." }) };
  });
  assert.equal(output, "Verified reply.");
  await assert.rejects(sendRustPreview("https://example.com", "fixture-token", "demo", "Hello",
    () => assert.fail("token would leave loopback")), /unavailable/);
});

test("does not retry if the engine cannot confirm a reply", async () => {
  let calls = 0;
  await assert.rejects(sendRustPreview("http://localhost:8790", "test", "t1", "Hello", async () => {
    calls++;
    return { ok: false, status: 504, json: async () => ({ error: "chat timed out" }) };
  }), /chat timed out/);
  assert.equal(calls, 1);
});
