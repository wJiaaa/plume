/**
 * `@plumeai/plugin-sdk` 纯 Node 内置测试套件（零第三方依赖，需 Node >=22.18.0）。
 * 覆盖：v2 握手、四通道并发（含超限 busy 与慢工具期间 ping/intercept/ui.rpc 不阻塞）、
 * 精准取消、全部能力客户端（重点验证 model.image / usage.scan / workspace.git / sessions.write
 * 统一线协议与 30 分钟 askHuman 超时透传）、6 大洋葱拦截钩子及 testing.ts 假宿主闭环。
 */

import assert from "node:assert/strict";
import { PassThrough } from "node:stream";
import test from "node:test";

import {
  DEFAULT_BUSY_RETRY_AFTER_MS,
  DEFAULT_HUMAN_REQUEST_TIMEOUT_MS,
  MAX_TIMEOUT_MS,
  PROTOCOL_VERSION,
  PluginError,
  V2_0_RANGE,
  decodeFrame,
  definePlugin,
  encodeFrame,
} from "../src/index.ts";
import { createTestHarness } from "../src/testing.ts";

const TEST_SHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
const TEST_NONCE = "0123456789abcdef0123456789abcdef";

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function createRawSession(plugin) {
  const hostToPlugin = new PassThrough();
  const pluginToHost = new PassThrough();
  const frames = [];
  const waiters = [];
  let buf = Buffer.alloc(0);

  pluginToHost.on("data", (chunk) => {
    const incoming = typeof chunk === "string" ? Buffer.from(chunk, "utf8") : chunk;
    buf = buf.byteLength === 0 ? incoming : Buffer.concat([buf, incoming]);
    while (true) {
      const nl = buf.indexOf(0x0a);
      if (nl < 0) break;
      const line = buf.subarray(0, nl);
      buf = buf.subarray(nl + 1);
      const env = decodeFrame(line);
      if (waiters.length > 0) {
        waiters.shift()(env);
      } else {
        frames.push(env);
      }
    }
  });

  const servePromise = plugin.serve(hostToPlugin, pluginToHost);

  return {
    send(env) {
      hostToPlugin.write(encodeFrame(env));
    },
    read(timeoutMs = 3_000) {
      if (frames.length > 0) {
        return Promise.resolve(frames.shift());
      }
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          const idx = waiters.indexOf(onFrame);
          if (idx >= 0) waiters.splice(idx, 1);
          reject(new Error(`timed out waiting for frame (${timeoutMs}ms)`));
        }, timeoutMs);
        const onFrame = (env) => {
          clearTimeout(timer);
          resolve(env);
        };
        waiters.push(onFrame);
      });
    },
    async handshake(id, version, concurrency = 4) {
      this.send({
        v: PROTOCOL_VERSION,
        kind: "request",
        id: "h:1",
        op: "hello",
        timeoutMs: 3_000,
        body: {
          pluginId: id,
          pluginVersion: version,
          manifestSha256: TEST_SHA,
          api: { ...V2_0_RANGE },
          nonce: TEST_NONCE,
          concurrency,
        },
      });
      const resp = await this.read();
      assert.equal(resp.kind, "response");
      assert.equal(resp.id, "h:1");
      assert.equal(resp.ok, true);
      return resp.body;
    },
    async shutdown(id = "h:999") {
      this.send({
        v: PROTOCOL_VERSION,
        kind: "request",
        id,
        op: "shutdown",
        timeoutMs: 1_000,
        body: {},
      });
      const resp = await this.read();
      assert.equal(resp.kind, "response");
      assert.equal(resp.id, id);
      assert.equal(resp.ok, true);
      hostToPlugin.end();
      await servePromise;
    },
    servePromise,
    hostToPlugin,
    pluginToHost,
  };
}

test("protocol constants and 30-minute timeout frame bounds", () => {
  assert.equal(MAX_TIMEOUT_MS, 1_800_000);
  assert.equal(DEFAULT_HUMAN_REQUEST_TIMEOUT_MS, 1_800_000);

  const encoded = encodeFrame({
    v: 2,
    kind: "request",
    id: "p:1",
    op: "capability.request",
    timeoutMs: MAX_TIMEOUT_MS,
    body: { capability: "human.request", action: "ask", payload: { question: "ok?" } },
  });
  assert.equal(encoded[encoded.byteLength - 1], 0x0a);
  const decoded = decodeFrame(encoded.subarray(0, encoded.byteLength - 1));
  assert.equal(decoded.kind, "request");
  assert.equal(decoded.timeoutMs, 1_800_000);

  for (const badLine of [
    '{"v":1,"kind":"request","id":"h:1","op":"ping","timeoutMs":100,"body":{}}',
    '{"v":2,"kind":"request","id":"h:1","op":"ping","timeoutMs":0,"body":{}}',
    '{"v":2,"kind":"request","id":"h:1","op":"ping","timeoutMs":1800001,"body":{}}',
    '{"v":2,"kind":"request","id":"h:1","op":"ping","timeoutMs":100,"body":{},"error":null}',
    '{"v":2,"kind":"request","id":"h:1","op":"ping","timeoutMs":100,"body":{},"extra":1}',
  ]) {
    assert.throws(
      () => decodeFrame(badLine),
      (err) => err instanceof PluginError && err.code === "protocol_error",
    );
  }
});

test("v2 hello handshake negotiation, identity mismatch rejection, and graceful shutdown", async () => {
  const plugin = definePlugin({
    id: "com.example.hello",
    version: "2.1.0",
    concurrency: { tool: 6 },
    features: ["channels-v2", "ui.html"],
    setup() {},
  });

  const session = createRawSession(plugin);
  const hello = await session.handshake("com.example.hello", "2.1.0", 3);
  assert.equal(hello.pluginId, "com.example.hello");
  assert.equal(hello.pluginVersion, "2.1.0");
  assert.equal(hello.manifestSha256, TEST_SHA);
  assert.equal(hello.nonce, TEST_NONCE);
  assert.deepEqual(hello.selected, { major: 2, minor: 0 });
  assert.equal(hello.concurrency, 3);
  assert.deepEqual(hello.features, ["channels-v2", "ui.html"]);
  await session.shutdown("h:2");

  // 身份不匹配时必须返回 incompatible 并终止会话。
  const mismatchSession = createRawSession(plugin);
  const serveErrPromise = mismatchSession.servePromise.catch((err) => err);
  mismatchSession.send({
    v: 2,
    kind: "request",
    id: "h:1",
    op: "hello",
    timeoutMs: 3_000,
    body: {
      pluginId: "com.example.other",
      pluginVersion: "2.1.0",
      manifestSha256: TEST_SHA,
      api: { ...V2_0_RANGE },
      nonce: TEST_NONCE,
    },
  });
  const badResp = await mismatchSession.read();
  assert.equal(badResp.kind, "response");
  assert.equal(badResp.ok, false);
  assert.equal(badResp.error.code, "incompatible");
  const serveErr = await serveErrPromise;
  mismatchSession.hostToPlugin.end();
  assert.ok(serveErr instanceof PluginError);
  assert.equal(serveErr.code, "incompatible");
});

test("four-channel concurrency returns retryable busy on overflow without blocking ping, intercept, or ui.rpc", async () => {
  const started = [createDeferred(), createDeferred()];
  let startIdx = 0;
  const releaseTools = createDeferred();
  const stateSyncGot = createDeferred();

  const plugin = definePlugin({
    id: "com.example.conc",
    version: "2.0.0",
    concurrency: { tool: 2 },
    setup(ctx) {
      ctx.tool("slow", async (_input, run) => {
        const slot = startIdx++;
        if (slot < started.length) {
          started[slot].resolve(run.callId);
        }
        await releaseTools.promise;
        return { content: `done:${run.callId}` };
      });
      ctx.onIntercept("prompt.submit", "before", async () => ({ action: "allow" }));
      ctx.onUIRPC("health", async (args) => ({ healthy: true, args }));
      ctx.onStateSync((body) => {
        stateSyncGot.resolve(body);
      });
    },
  });

  const session = createRawSession(plugin);
  try {
    const hello = await session.handshake("com.example.conc", "2.0.0", 2);
    assert.equal(hello.concurrency, 2);

    // 1. 占满 2 个工具并发槽。
    session.send({
      v: 2,
      kind: "request",
      id: "h:2",
      op: "tool.call",
      timeoutMs: 10_000,
      body: { callId: "c1", tool: "slow", input: {} },
    });
    session.send({
      v: 2,
      kind: "request",
      id: "h:3",
      op: "tool.call",
      timeoutMs: 10_000,
      body: { callId: "c2", tool: "slow", input: {} },
    });
    await Promise.all(started.map((d) => d.promise));

    // 2. 第 3 个工具调用必须立即返回可重试 busy。
    session.send({
      v: 2,
      kind: "request",
      id: "h:4",
      op: "tool.call",
      timeoutMs: 5_000,
      body: { callId: "c3", tool: "slow", input: {} },
    });
    const busyResp = await session.read();
    assert.equal(busyResp.id, "h:4");
    assert.equal(busyResp.ok, false);
    assert.equal(busyResp.error.code, "busy");
    assert.equal(busyResp.error.retryable, true);
    assert.equal(busyResp.error.retryAfterMs, DEFAULT_BUSY_RETRY_AFTER_MS);

    // 3. 慢工具满载期间，控制通道（ping / state.sync）、同步钩子通道与 UI 通道均零阻塞响应。
    session.send({ v: 2, kind: "request", id: "h:5", op: "ping", timeoutMs: 1_000, body: {} });
    const pingResp = await session.read();
    assert.equal(pingResp.id, "h:5");
    assert.equal(pingResp.ok, true);

    session.send({
      v: 2,
      kind: "notify",
      op: "state.sync",
      body: { scope: "settings", revision: 1, data: { enabled: true } },
    });
    const synced = await stateSyncGot.promise;
    assert.equal(synced.scope, "settings");
    assert.deepEqual(synced.data, { enabled: true });

    session.send({
      v: 2,
      kind: "request",
      id: "h:6",
      op: "hook.intercept",
      timeoutMs: 1_000,
      body: { hook: "prompt.submit", phase: "before", payload: { text: "hi" } },
    });
    const icResp = await session.read();
    assert.equal(icResp.id, "h:6");
    assert.equal(icResp.ok, true);
    assert.equal(icResp.body.action, "allow");

    session.send({
      v: 2,
      kind: "request",
      id: "h:7",
      op: "ui.rpc",
      timeoutMs: 1_000,
      body: { surfaceId: "s1", method: "health", args: { check: 1 } },
    });
    const rpcResp = await session.read();
    assert.equal(rpcResp.id, "h:7");
    assert.equal(rpcResp.ok, true);
    assert.deepEqual(rpcResp.body.result, { healthy: true, args: { check: 1 } });

    // 4. 释放慢工具并确认两个在途调用正常完成。
    releaseTools.resolve();
    const done1 = await session.read();
    const done2 = await session.read();
    const ids = [done1.id, done2.id].sort();
    assert.deepEqual(ids, ["h:2", "h:3"]);
    assert.equal(done1.ok, true);
    assert.equal(done2.ok, true);

    await session.shutdown("h:8");
  } finally {
    releaseTools.resolve();
  }
});

test("targeted cancel aborts only the specified in-flight request", async () => {
  const startedMap = new Map([
    ["c1", createDeferred()],
    ["c2", createDeferred()],
  ]);
  const signals = new Map();
  const release = createDeferred();

  const plugin = definePlugin({
    id: "com.example.cancel",
    version: "2.0.0",
    concurrency: { tool: 2 },
    setup(ctx) {
      ctx.tool("waiter", async (_input, run) => {
        signals.set(run.callId, run.signal);
        startedMap.get(run.callId).resolve();
        return await new Promise((resolve, reject) => {
          const onAbort = () => reject(new PluginError("cancelled", "aborted by signal"));
          if (run.signal.aborted) {
            onAbort();
            return;
          }
          run.signal.addEventListener("abort", onAbort, { once: true });
          release.promise.then(() => {
            run.signal.removeEventListener("abort", onAbort);
            resolve({ content: `completed:${run.callId}` });
          });
        });
      });
    },
  });

  const session = createRawSession(plugin);
  try {
    await session.handshake("com.example.cancel", "2.0.0", 2);
    session.send({
      v: 2,
      kind: "request",
      id: "h:2",
      op: "tool.call",
      timeoutMs: 10_000,
      body: { callId: "c1", tool: "waiter", input: {} },
    });
    session.send({
      v: 2,
      kind: "request",
      id: "h:3",
      op: "tool.call",
      timeoutMs: 10_000,
      body: { callId: "c2", tool: "waiter", input: {} },
    });
    await Promise.all([startedMap.get("c1").promise, startedMap.get("c2").promise]);

    // 仅精准取消 h:2，不应波及同插件在途的 h:3。
    session.send({
      v: 2,
      kind: "notify",
      op: "cancel",
      body: { requestId: "h:2" },
    });
    const cancelResp = await session.read();
    assert.equal(cancelResp.id, "h:2");
    assert.equal(cancelResp.ok, false);
    assert.equal(cancelResp.error.code, "cancelled");
    assert.equal(signals.get("c1").aborted, true);
    assert.equal(signals.get("c2").aborted, false);

    release.resolve();
    const okResp = await session.read();
    assert.equal(okResp.id, "h:3");
    assert.equal(okResp.ok, true);
    assert.equal(okResp.body.content, "completed:c2");

    await session.shutdown("h:4");
  } finally {
    release.resolve();
  }
});

test("30-minute askHuman timeout passthrough and unified 4 capability wire contracts", async () => {
  const plugin = definePlugin({
    id: "com.example.wire",
    version: "2.0.0",
    setup(ctx) {
      ctx.tool("verify_wire", async (_input, run) => {
        const askRes = await run.askHuman({
          question: "Deploy release?",
          options: ["yes", "no"],
        });
        const readRes = await run.workspace.read("README.md");
        const imgRes = await run.model.generateImage({
          prompt: "plume feather logo",
          size: "1024x1024",
          quality: "high",
          count: 1,
          sessionId: "sess-42",
        });
        const usageRes = await run.model.scanUsage({
          sinceUnix: 1700000000,
          untilUnix: 1700086400,
          since: "2026-01-01T00:00:00Z",
          until: "2026-01-02T00:00:00Z",
          sessionId: "sess-42",
        });
        const gitLogRes = await run.workspace.git({
          op: "log",
          cwd: "/repo",
          path: "src/index.ts",
          staged: false,
          limit: 5,
          args: ["--oneline"],
        });
        const sendDraftRes = await run.sessions.send({
          sessionId: "sess-42",
          text: "draft reply",
          draft: true,
        });
        let bareArrayRejected = false;
        try {
          await run.workspace.git({ op: "log", limit: 1 });
        } catch (err) {
          bareArrayRejected = err instanceof PluginError && err.code === "protocol_error";
        }
        return {
          output: {
            askRes,
            readContent: readRes.content,
            imgRes,
            usageRes,
            gitLogRes,
            sendDraftRes,
            bareArrayRejected,
          },
        };
      });
    },
  });

  const session = createRawSession(plugin);
  await session.handshake("com.example.wire", "2.0.0", 4);
  session.send({
    v: 2,
    kind: "request",
    id: "h:2",
    op: "tool.call",
    timeoutMs: MAX_TIMEOUT_MS,
    body: { callId: "c-wire", tool: "verify_wire", sessionId: "sess-42", input: {} },
  });

  // 1. human.request 必须透传 30 分钟超时（> 10m 且 <= 30m）。
  const askFrame = await session.read();
  assert.equal(askFrame.kind, "request");
  assert.equal(askFrame.id, "p:1");
  assert.equal(askFrame.op, "capability.request");
  assert.equal(askFrame.body.capability, "human.request");
  assert.equal(askFrame.body.action, "ask");
  assert.ok(
    askFrame.timeoutMs > 600_000 && askFrame.timeoutMs <= 1_800_000,
    `expected 30m human.request timeout, got ${askFrame.timeoutMs}`,
  );
  session.send({
    v: 2,
    kind: "response",
    id: askFrame.id,
    ok: true,
    body: { data: { answered: true, answer: "yes" } },
  });

  // 2. 其他能力仍维持 10s 默认超时预算。
  const readFrame = await session.read();
  assert.equal(readFrame.id, "p:2");
  assert.equal(readFrame.body.capability, "workspace.read");
  assert.equal(readFrame.timeoutMs, 10_000);
  session.send({
    v: 2,
    kind: "response",
    id: readFrame.id,
    ok: true,
    body: {
      data: {
        path: "README.md",
        content: "hello-plume",
        stamp: { mtimeUnixNano: 1, size: 11, sha256: TEST_SHA },
      },
    },
  });

  // 3. model.image 请求与响应线协议核对。
  const imgFrame = await session.read();
  assert.equal(imgFrame.body.capability, "model.image");
  assert.equal(imgFrame.body.action, "generate");
  assert.deepEqual(imgFrame.body.payload, {
    prompt: "plume feather logo",
    size: "1024x1024",
    quality: "high",
    count: 1,
    sessionId: "sess-42",
  });
  session.send({
    v: 2,
    kind: "response",
    id: imgFrame.id,
    ok: true,
    body: {
      data: {
        images: [
          {
            ref: "media://sess-42/logo.png",
            mime: "image/png",
            width: 1024,
            height: 1024,
            caption: "plume feather logo",
          },
        ],
      },
    },
  });

  // 4. usage.scan 请求与响应线协议核对。
  const usageFrame = await session.read();
  assert.equal(usageFrame.body.capability, "usage.scan");
  assert.equal(usageFrame.body.action, "scan");
  assert.deepEqual(usageFrame.body.payload, {
    sinceUnix: 1700000000,
    untilUnix: 1700086400,
    since: "2026-01-01T00:00:00Z",
    until: "2026-01-02T00:00:00Z",
    sessionId: "sess-42",
  });
  session.send({
    v: 2,
    kind: "response",
    id: usageFrame.id,
    ok: true,
    body: {
      data: {
        inputTokens: 1200,
        outputTokens: 340,
        cacheReadTokens: 800,
        cacheWriteTokens: 150,
        requests: 4,
        totalCost: 0.125,
        entries: [{ model: "claude", requests: 4 }],
        breakdown: { bySession: { "sess-42": 0.125 } },
      },
    },
  });

  // 5. workspace.git 请求与对象响应线协议核对。
  const gitFrame = await session.read();
  assert.equal(gitFrame.body.capability, "workspace.git");
  assert.equal(gitFrame.body.action, "git");
  assert.deepEqual(gitFrame.body.payload, {
    op: "log",
    cwd: "/repo",
    path: "src/index.ts",
    staged: false,
    limit: 5,
    args: ["--oneline"],
  });
  session.send({
    v: 2,
    kind: "response",
    id: gitFrame.id,
    ok: true,
    body: {
      data: {
        output: "abc1234 feat: v2\n",
        branch: "main",
        dirty: true,
        entries: [{ hash: "abc1234", subject: "feat: v2" }],
      },
    },
  });

  // 6. sessions.write（send 动作 + draft）线协议核对。
  const sendFrame = await session.read();
  assert.equal(sendFrame.body.capability, "sessions.write");
  assert.equal(sendFrame.body.action, "send");
  assert.deepEqual(sendFrame.body.payload, {
    sessionId: "sess-42",
    text: "draft reply",
    draft: true,
  });
  session.send({
    v: 2,
    kind: "response",
    id: sendFrame.id,
    ok: true,
    body: { data: { ok: true, drafted: true } },
  });

  // 7. workspace.git 收到非法裸数组响应时必须以 protocol_error 拒绝。
  const badGitFrame = await session.read();
  assert.equal(badGitFrame.body.capability, "workspace.git");
  session.send({
    v: 2,
    kind: "response",
    id: badGitFrame.id,
    ok: true,
    body: { data: [{ hash: "abc1234" }] },
  });

  const finalResp = await session.read();
  assert.equal(finalResp.id, "h:2");
  assert.equal(finalResp.ok, true);
  assert.equal(finalResp.body.output.askRes.answer, "yes");
  assert.equal(finalResp.body.output.readContent, "hello-plume");
  assert.equal(finalResp.body.output.imgRes.images[0].ref, "media://sess-42/logo.png");
  assert.equal(finalResp.body.output.imgRes.images[0].mime, "image/png");
  assert.equal(finalResp.body.output.usageRes.cacheReadTokens, 800);
  assert.equal(finalResp.body.output.usageRes.totalCost, 0.125);
  assert.equal(finalResp.body.output.gitLogRes.entries.length, 1);
  assert.equal(finalResp.body.output.sendDraftRes.drafted, true);
  assert.equal(finalResp.body.output.bareArrayRejected, true);

  await session.shutdown("h:3");
});

test("all 6 onion interceptor hooks dispatch across before, after, and both phases", async () => {
  const observed = [];
  const plugin = definePlugin({
    id: "com.example.intercepts",
    version: "2.0.0",
    setup(ctx) {
      ctx.onIntercept("prompt.submit", "before", (req) => {
        observed.push(`${req.hook}:${req.phase}`);
        return { action: "allow", patch: { append: "extra-context" } };
      });
      ctx.onIntercept("model.context", "before", (req) => {
        observed.push(`${req.hook}:${req.phase}`);
        return { patch: { addedSection: "policy" } };
      });
      ctx.onIntercept("tool.approve", "both", (req) => {
        observed.push(`${req.hook}:${req.phase}`);
        return req.phase === "before"
          ? { action: "allow", reason: "risk-checked" }
          : { action: "observed" };
      });
      ctx.onIntercept("tool.execute", "both", (req) => {
        observed.push(`${req.hook}:${req.phase}`);
        return req.phase === "before"
          ? { shortCircuit: { content: "short-circuited" } }
          : { patch: { footer: "audited" } };
      });
      ctx.onIntercept("step.end", "after", (req) => {
        observed.push(`${req.hook}:${req.phase}`);
        return { action: "done" };
      });
      ctx.onIntercept("context.compact", "before", (req) => {
        observed.push(`${req.hook}:${req.phase}`);
        return { patch: { keep: 4, summary: "condensed" } };
      });
    },
  });

  const harness = await createTestHarness(plugin);
  try {
    const r1 = await harness.intercept({ hook: "prompt.submit", phase: "before", payload: { text: "hi" } });
    assert.equal(r1.action, "allow");
    assert.deepEqual(r1.patch, { append: "extra-context" });

    const r2 = await harness.intercept({ hook: "model.context", phase: "before", payload: { sections: [] } });
    assert.deepEqual(r2.patch, { addedSection: "policy" });

    const r3a = await harness.intercept({ hook: "tool.approve", phase: "before", payload: { tool: "bash" } });
    const r3b = await harness.intercept({ hook: "tool.approve", phase: "after", payload: { approved: true } });
    assert.equal(r3a.reason, "risk-checked");
    assert.equal(r3b.action, "observed");

    const r4a = await harness.intercept({ hook: "tool.execute", phase: "before", payload: { tool: "read" } });
    const r4b = await harness.intercept({ hook: "tool.execute", phase: "after", payload: { tool: "read" } });
    assert.deepEqual(r4a.shortCircuit, { content: "short-circuited" });
    assert.deepEqual(r4b.patch, { footer: "audited" });

    const r5 = await harness.intercept({ hook: "step.end", phase: "after", payload: { step: 1 } });
    assert.equal(r5.action, "done");

    const r6 = await harness.intercept({ hook: "context.compact", phase: "before", payload: { count: 20 } });
    assert.deepEqual(r6.patch, { keep: 4, summary: "condensed" });

    assert.deepEqual(observed, [
      "prompt.submit:before",
      "model.context:before",
      "tool.approve:before",
      "tool.approve:after",
      "tool.execute:before",
      "tool.execute:after",
      "step.end:after",
      "context.compact:before",
    ]);
  } finally {
    await harness.close();
  }
});

test("testing.ts fake host closed loop: all capabilities, CAS conflict, permission_denied, redaction, UI, and events", async () => {
  const hookReceived = createDeferred();
  const sessionEventReceived = createDeferred();
  const stateSyncReceived = createDeferred();
  const mountedSurfaces = [];
  const unmountedSurfaces = [];
  const savedProviders = [];
  const removedProviders = [];
  const failedProviders = [];

  const plugin = definePlugin({
    id: "com.example.full",
    version: "2.0.0",
    setup(ctx) {
      ctx.tool("full_workflow", {
        aliases: ["wf"],
        async run(input, run) {
          await run.progress({ stage: "init", message: "starting", percent: 10 });

          // Secrets + Settings + Store + SessionStore
          const sealed = await run.secrets.seal("api-token-secret");
          const plain = await run.secrets.unseal(sealed);
          await run.settings.set("endpoint", "https://api.example.com");
          const endpointEntry = await run.settings.getEntry("endpoint");
          await run.store.set("runs", 1);
          const runsVal = await run.store.get("runs");
          await run.store.set("temp", "del");
          const deletedStore = await run.store.delete("temp");
          await run.sessionStore.set("phase", "active");
          const sessVal = await run.sessionStore.forSession(run.sessionId).get("phase");

          // Workspace CAS + Scratch + ArtifactSpill + Git
          const readLocked = await run.workspace.fileReadLock("notes.txt");
          const committed = await run.workspace.fileCommit({
            path: "notes.txt",
            content: `${readLocked.content} ${String(input.suffix ?? "")}`,
            expectedStamp: readLocked.stamp,
          });
          const scratchUri = await run.workspace.scratchWrite("trace.log", "trace-ok");
          const artifactUri = await run.workspace.artifactSpill("report.txt", "big-report", "text/plain");
          const gitLog = await run.workspace.git({ op: "log", limit: 3 });

          // Exec + Approve + AskHuman + Fetch
          const approval = await run.approve({ title: "Run build", action: "build" });
          const answer = await run.askHuman({ question: "Target env?" });
          const execRes = await run.exec({ command: "echo", args: [answer.answer ?? ""] });
          const fetchResp = await run.fetch({ url: "https://api.example.com/status" });
          const fetchJson = await fetchResp.json();

          // Sessions + Model (complete, image, usage) + Media + Cross-plugin service
          const sessions = await run.sessions.list();
          const curSession = await run.sessions.get("s-init");
          const sentTurn = await run.sessions.send({ sessionId: "s-init", text: "go" });
          const sentDraft = await run.sessions.send({ sessionId: "s-init", text: "later", draft: true });
          const subId = await run.sessions.spawnSubsession({ prompt: "inspect" });
          const completion = await run.model.complete({
            model: "test-model",
            messages: [{ role: "user", content: "hi" }],
          });
          const genImg = await run.model.generateImage({ prompt: "mountain sunrise", count: 1 });
          const usage = await run.model.scanUsage({ since: "2026-01-01T00:00:00Z" });
          const savedMedia = await run.media.save({
            name: "thumb.png",
            mimeType: "image/png",
            dataBase64: "iVBORw0=",
          });
          const loadedMedia = await run.media.read(savedMedia.uri);
          const svcRes = await run.service("dep.audit", "log", { env: answer.answer });

          await ctx.syncTools([
            {
              name: "dynamic_ping",
              description: "Dynamic tool",
              inputSchema: { type: "object", additionalProperties: false },
            },
          ]);
          await ctx.notifyProviderChanged("refreshed");
          await ctx.emitStateSync({ scope: "store", revision: 2, data: { runs: runsVal } });
          await run.progress("finished");

          return {
            content: "workflow-ok",
            output: {
              plain,
              endpointFound: endpointEntry.found,
              deletedStore,
              sessVal,
              commitSha: committed.stamp.sha256,
              scratchUri,
              artifactUri,
              gitLog,
              approval,
              execStdout: execRes.stdout,
              fetchOk: fetchResp.ok,
              fetchJson,
              sessionCount: sessions.length,
              curTitle: curSession.title,
              sentTurn,
              sentDraft,
              subId,
              completionText: completion.text,
              genImg,
              usage,
              mediaMatch: loadedMedia.dataBase64 === "iVBORw0=",
              svcData: svcRes.data,
            },
          };
        },
      });

      ctx.tool("secret_crash", async () => {
        throw new Error("SENSITIVE_PATH_/Users/secret/token");
      });

      ctx.onCommandList(() => [{ name: "status", prefix: "/", description: "Show status" }]);
      ctx.onCommand("status", (req) => ({ handled: true, output: `ok:${req.args ?? ""}` }));
      ctx.onMention((req) => ({ items: [{ id: "m1", label: `item:${req.query}` }] }));
      ctx.onProvider({
        list: () => [{ id: "p1", name: "Provider One" }],
        save: (req) => {
          savedProviders.push(req.provider.id);
        },
        remove: (req) => {
          removedProviders.push(req.providerId);
        },
        failed: (req) => {
          failedProviders.push(`${req.providerId}:${req.message}`);
        },
      });
      ctx.onResource("note", {
        list: () => [{ uri: "note://readme", name: "Readme" }],
        read: (req) => ({ uri: req.uri, mimeType: "text/plain", text: "note-body" }),
      });
      ctx.onService("com.example.full.echo", (req) => ({ echoed: req.method, payload: req.payload }));
      ctx.onUIMount((req) => {
        mountedSurfaces.push(req.surfaceId);
      });
      ctx.onUIUnmount((body) => {
        unmountedSurfaces.push(body.surfaceId);
      });
      ctx.onUIRPC("ping", async (args) => ({ pong: true, args }));
      ctx.onUIRPC(async (req) => ({ catchAll: req.method }));
      ctx.onUIAction(async (req) => {
        await ctx.publishUI({
          surfaceId: req.surfaceId,
          slotId: req.slotId,
          event: "action_done",
          payload: { actionId: req.actionId },
        });
        await ctx.hostAction({ kind: "notify", payload: { message: `ran:${req.actionId}` } });
      });
      ctx.onHook("turn.finished", (ev) => {
        hookReceived.resolve(ev);
      });
      ctx.onSessionEvent((ev) => {
        sessionEventReceived.resolve(ev);
      });
      ctx.onStateSync((body) => {
        stateSyncReceived.resolve(body);
      });
    },
  });

  const harness = await createTestHarness(plugin, {
    allowAllCapabilities: true,
    sessionId: "sess-test",
    workspaceFiles: { "notes.txt": "hello" },
    sessions: [{ id: "s-init", title: "Initial Session", status: "active" }],
    handlers: {
      approve: () => ({ approved: true }),
      askHuman: () => ({ answered: true, answer: "staging" }),
      exec: (req) => ({ exitCode: 0, stdout: req.args?.join(" ") ?? "", stderr: "" }),
      fetch: () => ({ status: 200, headers: { "content-type": "application/json" }, body: '{"up":true}' }),
      services: {
        "dep.audit": (req) => ({ logged: true, method: req.method }),
      },
    },
  });

  try {
    // 通过别名调用工具并验证全部能力客户端闭环。
    const { result, progress } = await harness.callTool("wf", { suffix: "world" });
    assert.equal(result.content, "workflow-ok");
    assert.equal(progress.length, 2);
    assert.equal(progress[0].stage, "init");
    assert.equal(progress[1].message, "finished");

    const out = result.output;
    assert.equal(out.plain, "api-token-secret");
    assert.equal(out.endpointFound, true);
    assert.equal(out.deletedStore, true);
    assert.equal(out.sessVal, "active");
    assert.equal(out.scratchUri, "scratch://trace.log");
    assert.equal(out.artifactUri, "artifact://report.txt");
    assert.equal(out.gitLog.branch, "main");
    assert.equal(Array.isArray(out.gitLog.entries), true);
    assert.equal(out.approval.approved, true);
    assert.equal(out.execStdout, "staging");
    assert.equal(out.fetchOk, true);
    assert.deepEqual(out.fetchJson, { up: true });
    assert.equal(out.sessionCount, 1);
    assert.equal(out.curTitle, "Initial Session");
    assert.deepEqual(out.sentTurn, { ok: true, turnId: "turn:1" });
    assert.deepEqual(out.sentDraft, { ok: true, drafted: true });
    assert.equal(out.subId, "sub:1");
    assert.equal(out.completionText, "ok");
    assert.equal(out.genImg.images[0].ref, "media://sess-test/img-1.png");
    assert.equal(out.genImg.images[0].mime, "image/png");
    assert.equal(out.usage.inputTokens, 100);
    assert.equal(out.usage.cacheReadTokens, 20);
    assert.equal(out.mediaMatch, true);
    assert.deepEqual(out.svcData, { logged: true, method: "log" });

    assert.equal(harness.getWorkspaceFile("notes.txt")?.content, "hello world");
    assert.equal(harness.getScratchFile("trace.log"), "trace-ok");
    assert.equal(harness.getArtifact("report.txt"), "big-report");
    assert.equal(harness.getSetting("endpoint"), "https://api.example.com");
    assert.equal(harness.getStoreValue("runs"), 1);
    assert.equal(harness.getSessionStoreValue("sess-test", "phase"), "active");
    assert.equal(harness.syncedTools().length, 1);
    assert.equal(harness.providerChanges()[0].reason, "refreshed");
    assert.equal(harness.stateSyncs().length, 1);

    // 非 PluginError 必须脱敏为 handler_error，严禁泄露内部路径。
    await assert.rejects(
      () => harness.callTool("secret_crash", {}),
      (err) =>
        err instanceof PluginError &&
        err.code === "handler_error" &&
        !err.message.includes("SENSITIVE_PATH"),
    );

    // 命令、提及、供应商、资源、服务与双层 UI 闭环。
    assert.equal((await harness.listCommands()).commands[0].name, "status");
    assert.equal((await harness.execCommand({ command: "status", prefix: "/", args: "all" })).output, "ok:all");
    assert.equal((await harness.queryMention({ query: "doc" })).items[0].label, "item:doc");
    assert.equal((await harness.listProviders()).providers[0].id, "p1");
    await harness.saveProvider({ provider: { id: "p2", name: "P2" } });
    await harness.removeProvider({ providerId: "p2" });
    await harness.failProvider({ providerId: "p1", message: "quota" });
    assert.deepEqual(savedProviders, ["p2"]);
    assert.deepEqual(removedProviders, ["p2"]);
    assert.deepEqual(failedProviders, ["p1:quota"]);

    assert.equal((await harness.listResources()).resources[0].uri, "note://readme");
    assert.equal((await harness.readResource({ uri: "note://readme" })).text, "note-body");
    assert.deepEqual(
      (await harness.callService({ service: "com.example.full.echo", method: "hi", payload: { n: 1 } })).data,
      { echoed: "hi", payload: { n: 1 } },
    );

    await harness.mountUI({ surfaceId: "panel-1", slotId: "main", kind: "panel" });
    assert.deepEqual(
      (await harness.callUIRPC({ surfaceId: "panel-1", method: "ping", args: { v: 2 } })).result,
      { pong: true, args: { v: 2 } },
    );
    assert.deepEqual(
      (await harness.callUIRPC({ surfaceId: "panel-1", method: "other" })).result,
      { catchAll: "other" },
    );
    await harness.triggerUIAction({ surfaceId: "panel-1", slotId: "main", actionId: "refresh" });
    assert.equal(harness.publishedUIs()[0].event, "action_done");
    assert.equal(harness.hostActions()[0].kind, "notify");
    await harness.unmountUI({ surfaceId: "panel-1", reason: "closed" });
    assert.deepEqual(mountedSurfaces, ["panel-1"]);
    assert.deepEqual(unmountedSurfaces, ["panel-1"]);

    // 异步事件通道（hook.event / session.event / state.sync）。
    harness.emitHook({ name: "turn.finished", turnId: "t1", outcome: "completed" });
    harness.emitSessionEvent({ event: "draft.changed", draft: "hello" });
    harness.emitStateSync({ scope: "settings", revision: 3, data: { k: "v" } });

    assert.equal((await hookReceived.promise).outcome, "completed");
    assert.equal((await sessionEventReceived.promise).draft, "hello");
    assert.equal((await stateSyncReceived.promise).revision, 3);
  } finally {
    await harness.close();
  }
});

test("testing.ts enforces capability permission_denied and workspace CAS busy conflict", async () => {
  const locked = createDeferred();
  const proceed = createDeferred();

  const plugin = definePlugin({
    id: "com.example.guard",
    version: "2.0.0",
    setup(ctx) {
      ctx.tool("try_fetch", async (_input, run) => {
        await run.fetch({ url: "https://example.com" });
        return { content: "unreachable" };
      });
      ctx.tool("cas_race", async (_input, run) => {
        const res = await run.workspace.fileReadLock("a.txt");
        locked.resolve();
        await proceed.promise;
        await run.workspace.fileCommit({
          path: "a.txt",
          content: "stale-write",
          expectedStamp: res.stamp,
        });
        return { content: "unreachable" };
      });
    },
  });

  const harness = await createTestHarness(plugin, {
    capabilities: ["workspace.file_read_lock", "workspace.file_commit"],
    workspaceFiles: { "a.txt": "v1" },
  });

  try {
    // 1. 未授权能力必须返回 permission_denied。
    await assert.rejects(
      () => harness.callTool("try_fetch", {}),
      (err) => err instanceof PluginError && err.code === "permission_denied",
    );

    // 2. 并发改写触发 FileStamp 乐观 CAS 冲突返回 busy。
    const racePromise = harness.callTool("cas_race", {});
    await locked.promise;
    harness.setWorkspaceFile("a.txt", "v2-concurrent");
    proceed.resolve();

    await assert.rejects(
      () => racePromise,
      (err) => err instanceof PluginError && err.code === "busy",
    );
  } finally {
    proceed.resolve();
    await harness.close();
  }
});
