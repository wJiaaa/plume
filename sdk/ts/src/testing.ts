/**
 * Plume 插件体系 v2 纯内存假宿主测试工具（`@plumeai/plugin-sdk/testing`）。
 *
 * 使用 Node `PassThrough` 双向内存流直连真实 `PluginServer` 线协议，自动完成 v2 `hello` 握手
 * 与 `shutdown` 清理，支持按能力精细授权（未授权返回 `permission_denied`）、内存 `settings`/`store`/
 * `sessionStore`/`secrets` 与带 `FileStamp` 乐观 CAS 冲突检测的虚拟 `workspace`。
 */

import { createHash } from "node:crypto";
import { PassThrough } from "node:stream";

import {
  DEFAULT_TOOL_CONCURRENCY,
  MAX_FRAME_BYTES,
  MAX_TIMEOUT_MS,
  MIN_TIMEOUT_MS,
  PROTOCOL_VERSION,
  PluginError,
  V2_0_RANGE,
  createWireError,
  decodeFrame,
  encodeFrame,
  formatRequestId,
  isPlainObject,
  isValidHostActionKind,
  validateHostAction,
} from "./protocol.ts";
import type {
  ApproveRequest,
  ApproveResult,
  AskHumanRequest,
  AskHumanResult,
  CancelBody,
  Capability,
  CapabilityRequest,
  CapabilityResult,
  CommandExecRequest,
  CommandExecResponse,
  CommandListResponse,
  Envelope,
  ExecRequest,
  ExecResult,
  FetchRequest,
  FetchResult,
  FileCommitRequest,
  FileCommitResult,
  FileReadResult,
  FileStamp,
  GitRequest,
  GitResult,
  HelloRequest,
  HelloResponse,
  HookEvent,
  HookInterceptRequest,
  HookInterceptResponse,
  HostAction,
  ImageGenRequest,
  ImageGenResult,
  MediaObject,
  MediaSaveRequest,
  MentionQueryRequest,
  MentionQueryResponse,
  ModelCompleteRequest,
  ModelCompleteResult,
  NotifyOp,
  Op,
  ProviderChangedBody,
  ProviderFailedRequest,
  ProviderListResponse,
  ProviderRemoveRequest,
  ProviderSaveRequest,
  RequestEnvelope,
  ResourceListRequest,
  ResourceListResponse,
  ResourceReadRequest,
  ResourceReadResponse,
  ResponseEnvelope,
  ServiceCallRequest,
  ServiceCallResponse,
  SessionEventBody,
  SessionSendRequest,
  SessionSendResult,
  SessionSummary,
  StateSyncBody,
  ToolCall,
  ToolDefV2,
  ToolProgress,
  ToolResult,
  UIActionRequest,
  UIMountRequest,
  UIPublishBody,
  UIRPCRequest,
  UIRPCResponse,
  UIUnmountBody,
  UsageScanRequest,
  UsageScanResult,
  WireError,
} from "./protocol.ts";
import type { PluginServer } from "./server.ts";

const DEFAULT_MANIFEST_SHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";
const DEFAULT_HELLO_NONCE = "fedcba9876543210fedcba9876543210";
const DEFAULT_HARNESS_TIMEOUT_MS = 5_000;
const FAKE_SEAL_PREFIX = "plume-test-sealed-v2:";
const MAX_ARTIFACTS_PER_SESSION = 30;
const INITIAL_VIRTUAL_MTIME_NS = 1_700_000_000_000_000_000;

export interface TestHarnessHandlers {
  approve?: (req: ApproveRequest, signal: AbortSignal) => ApproveResult | Promise<ApproveResult>;
  askHuman?: (req: AskHumanRequest, signal: AbortSignal) => AskHumanResult | Promise<AskHumanResult>;
  fetch?: (req: FetchRequest, signal: AbortSignal) => FetchResult | Promise<FetchResult>;
  exec?: (req: ExecRequest, signal: AbortSignal) => ExecResult | Promise<ExecResult>;
  git?: (req: GitRequest, signal: AbortSignal) => GitResult | Promise<GitResult>;
  modelComplete?: (
    req: ModelCompleteRequest,
    signal: AbortSignal,
  ) => ModelCompleteResult | Promise<ModelCompleteResult>;
  modelImage?: (
    req: ImageGenRequest,
    signal: AbortSignal,
  ) => ImageGenResult | Promise<ImageGenResult>;
  usageScan?: (
    req: UsageScanRequest,
    signal: AbortSignal,
  ) => UsageScanResult | Promise<UsageScanResult>;
  sessionSend?: (
    req: SessionSendRequest,
    signal: AbortSignal,
  ) => SessionSendResult | Promise<SessionSendResult>;
  services?: Record<
    string,
    (req: ServiceCallRequest, signal: AbortSignal) => ServiceCallResponse | unknown | Promise<ServiceCallResponse | unknown>
  >;
  capabilities?: Partial<
    Record<
      Capability,
      (req: CapabilityRequest, signal: AbortSignal) => CapabilityResult | Promise<CapabilityResult>
    >
  >;
}

export interface TestHarnessOptions {
  /** 授予插件的受控宿主能力列表（默认空集合，未授权一律返回 `permission_denied`）。 */
  capabilities?: Capability[];
  /** 放行全部能力鉴权，便于聚焦业务主路径测试。 */
  allowAllCapabilities?: boolean;
  /** 宿主握手建议的工具通道并发上限（1..8）。 */
  concurrency?: number;
  /** 默认单次请求超时毫秒数（默认 5000）。 */
  timeoutMs?: number;
  /** 默认测试会话 ID（默认 `"test-session"`）。 */
  sessionId?: string;
  /** 默认测试工作区目录（默认 `"/workspace"`）。 */
  cwd?: string;
  /** 预置内存插件设置项。 */
  settings?: Record<string, unknown>;
  /** 预置内存插件持久化 KV。 */
  store?: Record<string, unknown>;
  /** 按会话预置会话级 KV（sessionId -> key -> value）。 */
  sessionStore?: Record<string, Record<string, unknown>>;
  /** 预置虚拟工作区文件及其初始 CAS `FileStamp`。 */
  workspaceFiles?: Record<string, string>;
  /** 预置可供 `sessions.read` 查询的会话摘要列表。 */
  sessions?: SessionSummary[];
  /** 外部交互与网络/命令/服务能力 stub 处理器。 */
  handlers?: TestHarnessHandlers;
}

export interface ToolCallOutcome {
  result: ToolResult;
  progress: ToolProgress[];
}

interface VirtualFile {
  content: string;
  stamp: FileStamp;
}

interface PendingHostRPC {
  resolve: (body: Record<string, unknown>) => void;
  reject: (err: PluginError) => void;
  timer: ReturnType<typeof setTimeout>;
  cleanupAbort?: () => void;
}

export class TestHarness {
  readonly hello: HelloResponse;

  private readonly hostToPlugin: PassThrough;
  private readonly pluginToHost: PassThrough;
  private readonly servePromise: Promise<void>;
  private readonly timeoutMs: number;
  private readonly sessionId: string;
  private readonly cwd: string;
  private readonly allowAllCaps: boolean;
  private readonly grantedCaps: Set<Capability>;
  private readonly handlers: TestHarnessHandlers;

  private readonly settings = new Map<string, unknown>();
  private readonly store = new Map<string, unknown>();
  private readonly sessionStore = new Map<string, Map<string, unknown>>();
  private readonly workspace = new Map<string, VirtualFile>();
  private readonly scratch = new Map<string, string>();
  private readonly artifacts = new Map<string, string>();
  private readonly artifactCount = new Map<string, number>();
  private readonly media = new Map<string, MediaObject>();
  private readonly sessions = new Map<string, SessionSummary>();

  private readonly pendingHost = new Map<string, PendingHostRPC>();
  private readonly activePluginReqs = new Map<string, AbortController>();
  private readonly progressByCall = new Map<string, ToolProgress[]>();
  private readonly publishedUIList: UIPublishBody[] = [];
  private readonly hostActionList: HostAction[] = [];
  private readonly syncedToolsList: ToolDefV2[][] = [];
  private readonly providerChangeList: ProviderChangedBody[] = [];
  private readonly stateSyncList: StateSyncBody[] = [];

  private clockNano = INITIAL_VIRTUAL_MTIME_NS;
  private nextHostSeq = 0;
  private nextCallSeq = 0;
  private mediaSeq = 0;
  private subsessionSeq = 0;
  private closed = false;
  private closePromise: Promise<void> | null = null;

  private constructor(
    hostToPlugin: PassThrough,
    pluginToHost: PassThrough,
    servePromise: Promise<void>,
    opts: TestHarnessOptions,
  ) {
    this.hostToPlugin = hostToPlugin;
    this.pluginToHost = pluginToHost;
    this.servePromise = servePromise;
    this.timeoutMs = opts.timeoutMs && opts.timeoutMs > 0 ? opts.timeoutMs : DEFAULT_HARNESS_TIMEOUT_MS;
    this.sessionId = opts.sessionId || "test-session";
    this.cwd = opts.cwd || "/workspace";
    this.allowAllCaps = Boolean(opts.allowAllCapabilities);
    this.grantedCaps = new Set<Capability>(opts.capabilities ?? []);
    this.handlers = opts.handlers ?? {};
    this.hello = {
      pluginId: "",
      pluginVersion: "",
      manifestSha256: DEFAULT_MANIFEST_SHA,
      selected: { major: 2, minor: 0 },
      nonce: DEFAULT_HELLO_NONCE,
    };

    if (opts.settings) {
      for (const [k, v] of Object.entries(opts.settings)) {
        this.settings.set(k, cloneValue(v));
      }
    }
    if (opts.store) {
      for (const [k, v] of Object.entries(opts.store)) {
        this.store.set(k, cloneValue(v));
      }
    }
    if (opts.sessionStore) {
      for (const [sid, entries] of Object.entries(opts.sessionStore)) {
        const bucket = new Map<string, unknown>();
        for (const [k, v] of Object.entries(entries)) {
          bucket.set(k, cloneValue(v));
        }
        this.sessionStore.set(sid || "default", bucket);
      }
    }
    if (opts.workspaceFiles) {
      for (const [p, content] of Object.entries(opts.workspaceFiles)) {
        this.setWorkspaceFile(p, content);
      }
    }
    if (opts.sessions) {
      for (const s of opts.sessions) {
        if (s.id) this.sessions.set(s.id, { ...s });
      }
    }

    this.attachReader();
  }

  static async create(plugin: PluginServer, opts: TestHarnessOptions = {}): Promise<TestHarness> {
    const hostToPlugin = new PassThrough();
    const pluginToHost = new PassThrough();
    let serveErr: unknown = null;
    const servePromise = plugin.serve(hostToPlugin, pluginToHost).catch((err) => {
      serveErr = err;
      pluginToHost.end();
    });
    const harness = new TestHarness(hostToPlugin, pluginToHost, servePromise, opts);

    const id = plugin.identity;
    const helloReq: HelloRequest = {
      pluginId: id.id,
      pluginVersion: id.version,
      manifestSha256: DEFAULT_MANIFEST_SHA,
      api: { ...V2_0_RANGE },
      nonce: DEFAULT_HELLO_NONCE,
      concurrency: opts.concurrency ?? DEFAULT_TOOL_CONCURRENCY,
    };
    try {
      const resp = await harness.sendRequest("hello", helloReq as unknown as Record<string, unknown>, {
        timeoutMs: 3_000,
      });
      (harness as { hello: HelloResponse }).hello = resp as unknown as HelloResponse;
      return harness;
    } catch (err) {
      await harness.close();
      throw serveErr ?? err;
    }
  }

  async ping(): Promise<void> {
    await this.sendRequest("ping", {});
  }

  async callTool(
    name: string,
    input: Record<string, unknown> = {},
    opts?: Partial<Omit<ToolCall, "tool" | "input">> & { timeoutMs?: number; signal?: AbortSignal },
  ): Promise<ToolCallOutcome> {
    this.nextCallSeq++;
    const callId = opts?.callId || `call:${this.nextCallSeq}`;
    const call: ToolCall = {
      callId,
      tool: name,
      sessionId: opts?.sessionId ?? this.sessionId,
      cwd: opts?.cwd ?? this.cwd,
      readOnly: opts?.readOnly,
      permissionMode: opts?.permissionMode,
      shell: opts?.shell,
      input,
    };
    this.progressByCall.set(callId, []);
    try {
      const resp = await this.sendRequest("tool.call", call as unknown as Record<string, unknown>, {
        timeoutMs: opts?.timeoutMs,
        signal: opts?.signal,
      });
      const progress = [...(this.progressByCall.get(callId) ?? [])];
      return { result: resp as ToolResult, progress };
    } finally {
      this.progressByCall.delete(callId);
    }
  }

  async intercept(req: HookInterceptRequest): Promise<HookInterceptResponse> {
    const merged: HookInterceptRequest = {
      ...req,
      sessionId: req.sessionId ?? this.sessionId,
      payload: req.payload ?? {},
    };
    const resp = await this.sendRequest("hook.intercept", merged as unknown as Record<string, unknown>);
    return resp as HookInterceptResponse;
  }

  async listCommands(): Promise<CommandListResponse> {
    const resp = await this.sendRequest("command.list", {});
    return resp as unknown as CommandListResponse;
  }

  async execCommand(req: CommandExecRequest): Promise<CommandExecResponse> {
    const merged: CommandExecRequest = {
      ...req,
      sessionId: req.sessionId ?? this.sessionId,
      cwd: req.cwd ?? this.cwd,
    };
    const resp = await this.sendRequest("command.exec", merged as unknown as Record<string, unknown>);
    return resp as unknown as CommandExecResponse;
  }

  async queryMention(req: MentionQueryRequest): Promise<MentionQueryResponse> {
    const merged: MentionQueryRequest = {
      ...req,
      sessionId: req.sessionId ?? this.sessionId,
      cwd: req.cwd ?? this.cwd,
    };
    const resp = await this.sendRequest("mention.query", merged as unknown as Record<string, unknown>);
    return resp as unknown as MentionQueryResponse;
  }

  async listProviders(): Promise<ProviderListResponse> {
    const resp = await this.sendRequest("provider.list", {});
    return resp as unknown as ProviderListResponse;
  }

  async saveProvider(req: ProviderSaveRequest): Promise<void> {
    await this.sendRequest("provider.save", req as unknown as Record<string, unknown>);
  }

  async removeProvider(req: ProviderRemoveRequest): Promise<void> {
    await this.sendRequest("provider.remove", req as unknown as Record<string, unknown>);
  }

  async failProvider(req: ProviderFailedRequest): Promise<void> {
    await this.sendRequest("provider.failed", req as unknown as Record<string, unknown>);
  }

  async listResources(req: ResourceListRequest = {}): Promise<ResourceListResponse> {
    const merged: ResourceListRequest = { ...req, sessionId: req.sessionId ?? this.sessionId };
    const resp = await this.sendRequest("resource.list", merged as unknown as Record<string, unknown>);
    return resp as unknown as ResourceListResponse;
  }

  async readResource(req: ResourceReadRequest): Promise<ResourceReadResponse> {
    const merged: ResourceReadRequest = { ...req, sessionId: req.sessionId ?? this.sessionId };
    const resp = await this.sendRequest("resource.read", merged as unknown as Record<string, unknown>);
    return resp as unknown as ResourceReadResponse;
  }

  async callService(req: ServiceCallRequest): Promise<ServiceCallResponse> {
    const merged: ServiceCallRequest = {
      ...req,
      sessionId: req.sessionId ?? this.sessionId,
      payload: req.payload ?? {},
    };
    const resp = await this.sendRequest("service.call", merged as unknown as Record<string, unknown>);
    return resp as unknown as ServiceCallResponse;
  }

  async mountUI(req: UIMountRequest): Promise<void> {
    const merged: UIMountRequest = { ...req, sessionId: req.sessionId ?? this.sessionId };
    await this.sendRequest("ui.mount", merged as unknown as Record<string, unknown>);
  }

  async unmountUI(body: UIUnmountBody): Promise<void> {
    await this.sendRequest("ui.unmount", body as unknown as Record<string, unknown>);
  }

  async callUIRPC(req: UIRPCRequest): Promise<UIRPCResponse> {
    const merged: UIRPCRequest = { ...req, sessionId: req.sessionId ?? this.sessionId };
    const resp = await this.sendRequest("ui.rpc", merged as unknown as Record<string, unknown>);
    return resp as unknown as UIRPCResponse;
  }

  async triggerUIAction(req: UIActionRequest): Promise<void> {
    const merged: UIActionRequest = { ...req, sessionId: req.sessionId ?? this.sessionId };
    await this.sendRequest("ui.action", merged as unknown as Record<string, unknown>);
  }

  emitHook(ev: Omit<HookEvent, "eventId" | "sessionId"> & { eventId?: string; sessionId?: string }): void {
    const full: HookEvent = {
      ...ev,
      eventId: ev.eventId || "ev:1",
      sessionId: ev.sessionId || this.sessionId,
    };
    this.sendNotify("hook.event", full as unknown as Record<string, unknown>);
  }

  emitSessionEvent(ev: Omit<SessionEventBody, "sessionId"> & { sessionId?: string }): void {
    const full: SessionEventBody = {
      ...ev,
      sessionId: ev.sessionId || this.sessionId,
    };
    this.sendNotify("session.event", full as unknown as Record<string, unknown>);
  }

  emitStateSync(body: StateSyncBody): void {
    this.sendNotify("state.sync", body as unknown as Record<string, unknown>);
  }

  cancel(requestId: string): void {
    const body: CancelBody = { requestId };
    this.sendNotify("cancel", body as unknown as Record<string, unknown>);
  }

  setWorkspaceFile(path: string, content: string): FileStamp {
    const stamp = this.makeStamp(content);
    this.workspace.set(path, { content, stamp });
    return { ...stamp };
  }

  getWorkspaceFile(path: string): { content: string; stamp: FileStamp } | undefined {
    const vf = this.workspace.get(path);
    return vf ? { content: vf.content, stamp: { ...vf.stamp } } : undefined;
  }

  getScratchFile(name: string): string | undefined {
    return this.scratch.get(name);
  }

  getArtifact(name: string): string | undefined {
    return this.artifacts.get(name);
  }

  getSetting<T = unknown>(key: string): T | undefined {
    return this.settings.has(key) ? (cloneValue(this.settings.get(key)) as T) : undefined;
  }

  getStoreValue<T = unknown>(key: string): T | undefined {
    return this.store.has(key) ? (cloneValue(this.store.get(key)) as T) : undefined;
  }

  getSessionStoreValue<T = unknown>(sessionId: string, key: string): T | undefined {
    const bucket = this.sessionStore.get(sessionId || "default");
    if (!bucket || !bucket.has(key)) return undefined;
    return cloneValue(bucket.get(key)) as T;
  }

  publishedUIs(): UIPublishBody[] {
    return this.publishedUIList.map((item) => cloneValue(item) as UIPublishBody);
  }

  hostActions(): HostAction[] {
    return this.hostActionList.map((item) => cloneValue(item) as HostAction);
  }

  syncedTools(): ToolDefV2[][] {
    return this.syncedToolsList.map((list) => cloneValue(list) as ToolDefV2[]);
  }

  providerChanges(): ProviderChangedBody[] {
    return this.providerChangeList.map((item) => ({ ...item }));
  }

  stateSyncs(): StateSyncBody[] {
    return this.stateSyncList.map((item) => cloneValue(item) as StateSyncBody);
  }

  /** 发送 `shutdown` 优雅关闭插件并释放内存流与计时器。 */
  close(): Promise<void> {
    if (this.closePromise) return this.closePromise;
    this.closePromise = (async () => {
      if (!this.closed) {
        try {
          await this.sendRequest("shutdown", {}, { timeoutMs: 500 });
        } catch {
          // 忽略已断开或超时情况，继续清理流资源。
        }
      }
      this.closed = true;
      for (const [id, pending] of this.pendingHost) {
        this.pendingHost.delete(id);
        clearTimeout(pending.timer);
        pending.cleanupAbort?.();
        pending.reject(new PluginError("process_exited", "test harness closed"));
      }
      for (const [id, ctrl] of this.activePluginReqs) {
        this.activePluginReqs.delete(id);
        ctrl.abort(new PluginError("cancelled", "test harness closed"));
      }
      this.hostToPlugin.end();
      this.pluginToHost.destroy();
      await this.servePromise;
    })();
    return this.closePromise;
  }

  async [Symbol.asyncDispose](): Promise<void> {
    await this.close();
  }

  private sendRequest(
    op: Op,
    body: Record<string, unknown>,
    opts?: { timeoutMs?: number; signal?: AbortSignal },
  ): Promise<Record<string, unknown>> {
    if (this.closed) {
      return Promise.reject(new PluginError("process_exited", "test harness closed"));
    }
    if (opts?.signal?.aborted) {
      return Promise.reject(new PluginError("cancelled", "request cancelled"));
    }
    const timeoutMs = Math.max(
      MIN_TIMEOUT_MS,
      Math.min(MAX_TIMEOUT_MS, Math.trunc(opts?.timeoutMs ?? this.timeoutMs)),
    );
    this.nextHostSeq++;
    const reqId = formatRequestId("h", this.nextHostSeq);

    return new Promise<Record<string, unknown>>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pendingHost.delete(reqId);
        this.cancel(reqId);
        reject(new PluginError("deadline_exceeded", "request timed out"));
      }, timeoutMs);

      let cleanupAbort: (() => void) | undefined;
      if (opts?.signal) {
        const onAbort = () => {
          this.pendingHost.delete(reqId);
          clearTimeout(timer);
          this.cancel(reqId);
          reject(new PluginError("cancelled", "request cancelled"));
        };
        opts.signal.addEventListener("abort", onAbort, { once: true });
        cleanupAbort = () => opts.signal!.removeEventListener("abort", onAbort);
      }

      this.pendingHost.set(reqId, { resolve, reject, timer, cleanupAbort });

      try {
        const frame = encodeFrame({
          v: PROTOCOL_VERSION,
          kind: "request",
          id: reqId,
          op,
          timeoutMs,
          body,
        });
        this.hostToPlugin.write(frame);
      } catch (err) {
        this.pendingHost.delete(reqId);
        clearTimeout(timer);
        cleanupAbort?.();
        reject(err instanceof PluginError ? err : new PluginError("protocol_error", "failed to write request"));
      }
    });
  }

  private sendNotify(op: NotifyOp, body: Record<string, unknown>): void {
    if (this.closed) return;
    const frame = encodeFrame({
      v: PROTOCOL_VERSION,
      kind: "notify",
      op,
      body,
    });
    this.hostToPlugin.write(frame);
  }

  private writePluginResponse(id: string, body: Record<string, unknown> | null, err: WireError | null): void {
    if (this.closed) return;
    const env: ResponseEnvelope = err
      ? { v: PROTOCOL_VERSION, kind: "response", id, ok: false, error: err }
      : { v: PROTOCOL_VERSION, kind: "response", id, ok: true, body: body ?? {} };
    this.hostToPlugin.write(encodeFrame(env));
  }

  private attachReader(): void {
    let buffered: Buffer = Buffer.alloc(0);

    const onStreamEnd = () => {
      this.closed = true;
      for (const [id, pending] of this.pendingHost) {
        this.pendingHost.delete(id);
        clearTimeout(pending.timer);
        pending.cleanupAbort?.();
        pending.reject(new PluginError("process_exited", "plugin stream closed"));
      }
      for (const [id, ctrl] of this.activePluginReqs) {
        this.activePluginReqs.delete(id);
        ctrl.abort(new PluginError("process_exited", "plugin stream closed"));
      }
    };

    this.pluginToHost.on("data", (chunk: Buffer | string) => {
      const incoming = typeof chunk === "string" ? Buffer.from(chunk, "utf8") : chunk;
      buffered = buffered.byteLength === 0 ? incoming : Buffer.concat([buffered, incoming]);
      while (true) {
        const nlIdx = buffered.indexOf(0x0a);
        if (nlIdx < 0) {
          if (buffered.byteLength > MAX_FRAME_BYTES) {
            onStreamEnd();
          }
          return;
        }
        const line = buffered.subarray(0, nlIdx);
        buffered = buffered.subarray(nlIdx + 1);
        let env: Envelope;
        try {
          env = decodeFrame(line);
        } catch {
          onStreamEnd();
          return;
        }
        this.handlePluginFrame(env);
      }
    });

    this.pluginToHost.on("end", onStreamEnd);
    this.pluginToHost.on("close", onStreamEnd);
    this.pluginToHost.on("error", onStreamEnd);
  }

  private handlePluginFrame(env: Envelope): void {
    if (env.kind === "response") {
      const pending = this.pendingHost.get(env.id);
      if (!pending) return;
      this.pendingHost.delete(env.id);
      clearTimeout(pending.timer);
      pending.cleanupAbort?.();
      if (env.ok) {
        pending.resolve(env.body);
      } else {
        pending.reject(PluginError.fromWireError(env.error));
      }
      return;
    }

    if (env.kind === "notify") {
      this.handlePluginNotify(env);
      return;
    }

    const controller = new AbortController();
    const timer = setTimeout(() => {
      controller.abort(new PluginError("deadline_exceeded", "plugin request timed out"));
    }, env.timeoutMs);
    this.activePluginReqs.set(env.id, controller);

    void this.handlePluginRequest(env, controller.signal)
      .then((body) => {
        this.writePluginResponse(env.id, body, null);
      })
      .catch((err) => {
        const wire =
          err instanceof PluginError
            ? err.toWireError()
            : createWireError("handler_error", err instanceof Error ? err.message : "fake host error");
        this.writePluginResponse(env.id, null, wire);
      })
      .finally(() => {
        clearTimeout(timer);
        this.activePluginReqs.delete(env.id);
      });
  }

  private handlePluginNotify(env: Envelope & { kind: "notify" }): void {
    switch (env.op) {
      case "tool.progress": {
        const callId = typeof env.body.callId === "string" ? env.body.callId : "";
        const list = this.progressByCall.get(callId);
        if (list) {
          list.push(cloneValue(env.body) as ToolProgress);
        }
        return;
      }
      case "ui.publish":
        this.publishedUIList.push(cloneValue(env.body) as UIPublishBody);
        return;
      case "tools.sync":
        if (Array.isArray(env.body.tools)) {
          this.syncedToolsList.push(cloneValue(env.body.tools) as ToolDefV2[]);
        }
        return;
      case "provider.changed":
        this.providerChangeList.push(cloneValue(env.body) as ProviderChangedBody);
        return;
      case "state.sync":
        this.stateSyncList.push(cloneValue(env.body) as StateSyncBody);
        return;
      case "cancel": {
        const reqId = typeof env.body.requestId === "string" ? env.body.requestId : "";
        const ctrl = this.activePluginReqs.get(reqId);
        if (ctrl) ctrl.abort(new PluginError("cancelled", "cancelled by plugin"));
        return;
      }
      default:
        return;
    }
  }

  private async handlePluginRequest(
    env: RequestEnvelope,
    signal: AbortSignal,
  ): Promise<Record<string, unknown>> {
    switch (env.op) {
      case "capability.request": {
        const req = env.body as unknown as CapabilityRequest;
        if (!req || typeof req.capability !== "string" || !isPlainObject(req.payload)) {
          throw new PluginError("protocol_error", "invalid capability.request payload");
        }
        const res = await this.handleCapability(req, signal);
        return { data: res.data ?? {} };
      }
      case "ui.host_action": {
        const action = this.parseAndValidateHostAction(env.body);
        this.hostActionList.push(action);
        return {};
      }
      case "service.call": {
        const req = env.body as unknown as ServiceCallRequest;
        if (!req?.service || !req?.method) {
          throw new PluginError("invalid_argument", "invalid service.call request");
        }
        const fn = this.handlers.services?.[req.service];
        if (!fn) {
          throw new PluginError("not_found", `service ${req.service} not registered in fake host`);
        }
        const out = await fn(req, signal);
        if (isPlainObject(out) && "data" in out && Object.keys(out).length === 1) {
          return { data: out.data ?? {} };
        }
        return { data: out ?? {} };
      }
      default:
        throw new PluginError("unsupported", "unsupported plugin-to-host op");
    }
  }

  private async handleCapability(
    req: CapabilityRequest,
    signal: AbortSignal,
  ): Promise<CapabilityResult> {
    if (!this.allowAllCaps && !this.grantedCaps.has(req.capability)) {
      throw new PluginError("permission_denied", `capability "${req.capability}" is not granted`);
    }
    const custom = this.handlers.capabilities?.[req.capability];
    if (custom) {
      return custom(req, signal);
    }

    switch (req.capability) {
      case "secrets.seal": {
        const plaintext = typeof req.payload.plaintext === "string" ? req.payload.plaintext : null;
        if (plaintext === null) {
          throw new PluginError("invalid_argument", "invalid secrets.seal payload");
        }
        return { data: { sealed: FAKE_SEAL_PREFIX + Buffer.from(plaintext, "utf8").toString("base64") } };
      }
      case "secrets.unseal": {
        const sealed = typeof req.payload.sealed === "string" ? req.payload.sealed : "";
        if (!sealed.startsWith(FAKE_SEAL_PREFIX)) {
          throw new PluginError("invalid_argument", "invalid sealed secret");
        }
        const b64 = sealed.slice(FAKE_SEAL_PREFIX.length);
        return { data: { plaintext: Buffer.from(b64, "base64").toString("utf8") } };
      }
      case "settings.read":
      case "settings.write":
      case "store.read":
      case "store.write":
      case "session_store.read":
      case "session_store.write":
        return this.handleKV(req);
      case "workspace.read":
      case "workspace.file_read_lock":
      case "workspace.file_commit":
      case "scratch.write":
      case "artifact.spill":
      case "workspace.git":
        return this.handleWorkspace(req, signal);
      case "process.exec": {
        const inReq = req.payload as unknown as ExecRequest;
        if (!inReq.command) throw new PluginError("invalid_argument", "process.exec requires command");
        if (!this.handlers.exec) throw new PluginError("unsupported", "no process.exec stub configured");
        return { data: await this.handlers.exec(inReq, signal) };
      }
      case "approval.request":
      case "approval.ask_layer": {
        const inReq = req.payload as unknown as ApproveRequest;
        if (this.handlers.approve) {
          return { data: await this.handlers.approve(inReq, signal) };
        }
        return { data: { approved: true } };
      }
      case "human.request": {
        const inReq = req.payload as unknown as AskHumanRequest;
        if (this.handlers.askHuman) {
          return { data: await this.handlers.askHuman(inReq, signal) };
        }
        return { data: { answered: false, declined: true } };
      }
      case "net.fetch": {
        const inReq = req.payload as unknown as FetchRequest;
        if (!inReq.url) throw new PluginError("invalid_argument", "net.fetch requires url");
        if (!this.handlers.fetch) throw new PluginError("unsupported", "no net.fetch stub configured");
        return { data: await this.handlers.fetch(inReq, signal) };
      }
      case "sessions.read": {
        if (req.action === "get") {
          const sid = typeof req.payload.sessionId === "string" ? req.payload.sessionId : "";
          if (!sid) throw new PluginError("invalid_argument", "sessions.get requires sessionId");
          const found = this.sessions.get(sid);
          if (!found) throw new PluginError("not_found", "session not found");
          return { data: { session: { ...found } } };
        }
        return { data: { sessions: [...this.sessions.values()].map((s) => ({ ...s })) } };
      }
      case "sessions.write": {
        const inReq = req.payload as unknown as SessionSendRequest;
        if (!inReq || typeof inReq.sessionId !== "string" || !inReq.sessionId || typeof inReq.text !== "string" || !inReq.text) {
          throw new PluginError("invalid_argument", "sessions.write requires sessionId and text");
        }
        if (this.handlers.sessionSend) {
          return { data: await this.handlers.sessionSend(inReq, signal) };
        }
        const out: SessionSendResult = inReq.draft
          ? { ok: true, drafted: true }
          : { ok: true, turnId: "turn:1" };
        return { data: out };
      }
      case "sessions.subsession": {
        this.subsessionSeq++;
        const id = `sub:${this.subsessionSeq}`;
        this.sessions.set(id, { id, status: "active" });
        return { data: { sessionId: id } };
      }
      case "model.complete": {
        const inReq = req.payload as unknown as ModelCompleteRequest;
        if (this.handlers.modelComplete) {
          return { data: await this.handlers.modelComplete(inReq, signal) };
        }
        return { data: { text: "ok", model: inReq.model } };
      }
      case "model.image": {
        const inReq = req.payload as unknown as ImageGenRequest;
        if (!inReq || typeof inReq.prompt !== "string" || !inReq.prompt) {
          throw new PluginError("invalid_argument", "model.image requires prompt");
        }
        if (this.handlers.modelImage) {
          return { data: await this.handlers.modelImage(inReq, signal) };
        }
        const sid = inReq.sessionId || req.sessionId || this.sessionId;
        const out: ImageGenResult = {
          images: [
            {
              ref: `media://${sid}/img-1.png`,
              mime: "image/png",
              width: 1024,
              height: 1024,
              caption: inReq.prompt,
            },
          ],
        };
        return { data: out };
      }
      case "usage.scan": {
        const inReq = req.payload as unknown as UsageScanRequest;
        if (this.handlers.usageScan) {
          return { data: await this.handlers.usageScan(inReq, signal) };
        }
        const out: UsageScanResult = {
          inputTokens: 100,
          outputTokens: 50,
          cacheReadTokens: 20,
          cacheWriteTokens: 10,
          requests: 1,
          totalCost: 0.0025,
          entries: [],
        };
        return { data: out };
      }
      case "media.rw":
        return this.handleMedia(req);
      default:
        throw new PluginError("unsupported", `capability "${req.capability}" has no fake backend`);
    }
  }

  private handleKV(req: CapabilityRequest): CapabilityResult {
    const key = typeof req.payload.key === "string" ? req.payload.key : "";
    if (!key) {
      throw new PluginError("invalid_argument", "kv operation requires key");
    }
    let bucket: Map<string, unknown>;
    if (req.capability === "settings.read" || req.capability === "settings.write") {
      bucket = this.settings;
    } else if (req.capability === "store.read" || req.capability === "store.write") {
      bucket = this.store;
    } else {
      const sid = req.sessionId || "default";
      let found = this.sessionStore.get(sid);
      if (!found) {
        found = new Map<string, unknown>();
        this.sessionStore.set(sid, found);
      }
      bucket = found;
    }

    switch (req.action) {
      case "get":
        if (!bucket.has(key)) return { data: { found: false } };
        return { data: { found: true, value: cloneValue(bucket.get(key)) } };
      case "set":
        bucket.set(key, cloneValue(req.payload.value));
        return { data: { ok: true } };
      case "delete": {
        const existed = bucket.delete(key);
        return { data: { deleted: existed } };
      }
      default:
        throw new PluginError("invalid_argument", "unknown kv action");
    }
  }

  private async handleWorkspace(
    req: CapabilityRequest,
    signal: AbortSignal,
  ): Promise<CapabilityResult> {
    switch (req.capability) {
      case "workspace.read":
      case "workspace.file_read_lock": {
        const path = typeof req.payload.path === "string" ? req.payload.path : "";
        if (!path) throw new PluginError("invalid_argument", "workspace read requires path");
        const vf = this.workspace.get(path);
        if (!vf) throw new PluginError("not_found", "workspace file not found");
        const out: FileReadResult = { path, content: vf.content, stamp: { ...vf.stamp } };
        return { data: out };
      }
      case "workspace.file_commit": {
        const inReq = req.payload as unknown as FileCommitRequest;
        if (!inReq.path || typeof inReq.content !== "string") {
          throw new PluginError("invalid_argument", "workspace commit requires path and content");
        }
        const cur = this.workspace.get(inReq.path);
        if (!cur && !inReq.create) {
          throw new PluginError("not_found", "workspace file not found");
        }
        if (inReq.expectedStamp) {
          if (
            !cur ||
            cur.stamp.mtimeUnixNano !== inReq.expectedStamp.mtimeUnixNano ||
            cur.stamp.size !== inReq.expectedStamp.size ||
            cur.stamp.sha256 !== inReq.expectedStamp.sha256
          ) {
            throw new PluginError("busy", "workspace file stamp conflict");
          }
        }
        const nextStamp = this.makeStamp(inReq.content);
        this.workspace.set(inReq.path, { content: inReq.content, stamp: nextStamp });
        const out: FileCommitResult = { path: inReq.path, stamp: { ...nextStamp } };
        return { data: out };
      }
      case "scratch.write": {
        const name = typeof req.payload.name === "string" ? req.payload.name : "";
        const content = typeof req.payload.content === "string" ? req.payload.content : "";
        if (!name) throw new PluginError("invalid_argument", "scratch.write requires name");
        this.scratch.set(name, content);
        return { data: { uri: `scratch://${name}` } };
      }
      case "artifact.spill": {
        const name = typeof req.payload.name === "string" ? req.payload.name : "";
        const content = typeof req.payload.content === "string" ? req.payload.content : "";
        if (!name) throw new PluginError("invalid_argument", "artifact.spill requires name");
        const sid = req.sessionId || "";
        if (!this.artifacts.has(name)) {
          const count = this.artifactCount.get(sid) ?? 0;
          if (count >= MAX_ARTIFACTS_PER_SESSION) {
            throw new PluginError("quota_exceeded", "session artifact spill limit reached");
          }
          this.artifactCount.set(sid, count + 1);
        }
        this.artifacts.set(name, content);
        return { data: { uri: `artifact://${name}` } };
      }
      case "workspace.git": {
        const inReq = req.payload as unknown as GitRequest;
        if (!inReq || typeof inReq.op !== "string" || !inReq.op) {
          throw new PluginError("invalid_argument", "workspace.git requires op");
        }
        if (this.handlers.git) {
          const out = await this.handlers.git(inReq, signal);
          if (!isPlainObject(out)) {
            throw new PluginError("invalid_result", "workspace.git result must be an object");
          }
          return { data: out };
        }
        if (inReq.op === "log") {
          const out: GitResult = {
            output: "abc1234 initial commit\n",
            branch: "main",
            dirty: false,
            entries: [{ hash: "abc1234", subject: "initial commit" }],
          };
          return { data: out };
        }
        const out: GitResult = { branch: "main", output: "", dirty: false };
        return { data: out };
      }
      default:
        throw new PluginError("unsupported", "unsupported workspace capability");
    }
  }

  private handleMedia(req: CapabilityRequest): CapabilityResult {
    if (req.action === "save") {
      const inReq = req.payload as unknown as MediaSaveRequest;
      this.mediaSeq++;
      const uri = `media://m${this.mediaSeq}`;
      const obj: MediaObject = {
        uri,
        mimeType: inReq.mimeType,
        dataBase64: inReq.dataBase64,
        size: typeof inReq.dataBase64 === "string" ? inReq.dataBase64.length : 0,
      };
      this.media.set(uri, obj);
      return { data: { ...obj } };
    }
    const uri = typeof req.payload.uri === "string" ? req.payload.uri : "";
    if (!uri) throw new PluginError("invalid_argument", "media.read requires uri");
    const found = this.media.get(uri);
    if (!found) throw new PluginError("not_found", "media object not found");
    return { data: { ...found } };
  }

  private parseAndValidateHostAction(body: Record<string, unknown>): HostAction {
    if (isPlainObject(body.payload) && typeof body.payload.kind === "string" && isValidHostActionKind(body.payload.kind)) {
      const candidate = cloneValue(body.payload) as HostAction;
      validateHostAction(candidate);
      return candidate;
    }
    const actionKind = typeof body.action === "string" ? body.action : "";
    if (!isValidHostActionKind(actionKind)) {
      throw new PluginError("invalid_argument", "invalid ui.host_action request");
    }
    const act: HostAction = {
      kind: actionKind,
      gestureToken: typeof body.gestureToken === "string" ? body.gestureToken : undefined,
      payload: isPlainObject(body.payload) ? (cloneValue(body.payload) as Record<string, unknown>) : undefined,
    };
    validateHostAction(act);
    return act;
  }

  private makeStamp(content: string): FileStamp {
    this.clockNano++;
    const buf = Buffer.from(content, "utf8");
    const sha256 = createHash("sha256").update(buf).digest("hex");
    return {
      mtimeUnixNano: this.clockNano,
      size: buf.byteLength,
      sha256,
    };
  }
}

/** 创建直连真实 `PluginServer` 线协议的纯内存假宿主测试实例，自动完成 v2 `hello` 握手。 */
export function createTestHarness(
  plugin: PluginServer,
  opts?: TestHarnessOptions,
): Promise<TestHarness> {
  return TestHarness.create(plugin, opts);
}

function cloneValue<T>(value: T): T {
  if (value === undefined) return value;
  return JSON.parse(JSON.stringify(value)) as T;
}
