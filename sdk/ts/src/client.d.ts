/**
 * Plume 插件 v2 隔离 HTML 视图层（`plume-plugin-ui://`）前端 `window.plume` Bridge 类型声明
 * 与 `:root` 实时主题 CSS 变量参考。
 *
 * 与宿主 `internal/app/shell/pluginui/types.go` 及 `bridge.js` 保持 100% 对齐。
 *
 * ## 主题 CSS 变量（由宿主自动注入 `:root` 并在明暗/换肤时实时刷新）
 * - `--plume-bg`: 主画布背景色
 * - `--plume-card`: 卡片/面板背景色
 * - `--plume-surface`: 次级容器表面色
 * - `--plume-ink`: 主文字颜色
 * - `--plume-ink-muted`: 次级说明文字颜色
 * - `--plume-accent`: 主题强调色
 * - `--plume-accent-soft`: 强调色浅底
 * - `--plume-line`: 1px 分隔线与边框色
 * - `--plume-danger`: 危险/错误语义色
 * - `--plume-warn`: 警告语义色
 * - `--plume-ok`: 成功语义色
 * - `--plume-dark`: 当前明暗标记（`0` 浅色 / `1` 暗色）
 * - `--plume-radius`: 标准圆角尺寸
 * - `--plume-font-sans`: 宿主界面无衬线字体栈
 * - `--plume-font-mono`: 宿主界面等宽代码字体栈
 */

export type PlumeUnsubscribe = () => void;

export type PlumeThemeVariable =
  | "--plume-bg"
  | "--plume-card"
  | "--plume-surface"
  | "--plume-ink"
  | "--plume-ink-muted"
  | "--plume-accent"
  | "--plume-accent-soft"
  | "--plume-line"
  | "--plume-danger"
  | "--plume-warn"
  | "--plume-ok"
  | "--plume-dark"
  | "--plume-radius"
  | "--plume-font-sans"
  | "--plume-font-mono";

/** 与宿主 `pluginui.BridgeRequest` 1:1 对应的 `/__plume_bridge` POST 载荷结构。 */
export interface PlumeBridgeRequest {
  kind: string;
  method?: string;
  key?: string;
  value?: unknown;
  args?: unknown;
  sessionId?: string;
  action?: string;
  target?: string;
  payload?: Record<string, unknown>;
  gestureToken?: string;
  height?: number;
  text?: string;
  requestId?: string;
  decision?: string;
}

export interface PlumeRemoteAPI {
  /** 调用插件后端 `onUIRPC` 处理器（经 `/__plume_bridge` -> 宿主 `ui.rpc` 路由）。 */
  call<TResult = unknown, TArgs = unknown>(method: string, args?: TArgs): Promise<TResult>;
  /** 订阅插件后端经 `ctx.publishUI({ surfaceId, event, payload })` 推送的增量事件。 */
  onEvent?<TPayload = unknown>(event: string, listener: (payload: TPayload) => void): PlumeUnsubscribe;
}

export interface PlumeSettingsBridgeAPI {
  /** 读取当前插件的指定设置项。 */
  get<T = unknown>(key: string): Promise<T | undefined>;
  /** 更新当前插件的指定设置项（由宿主校验并原子落盘）。 */
  set<T = unknown>(key: string, value: T): Promise<void>;
  /** 订阅设置变更推送，返回取消订阅函数。 */
  subscribe<T = Record<string, unknown>>(listener: (settings: T) => void): PlumeUnsubscribe;
}

export interface PlumeStoreBridgeAPI {
  /** 读取当前插件持久化 KV 中的指定键。 */
  get<T = unknown>(key: string): Promise<T | undefined>;
  /** 订阅插件持久化 KV 变更推送，返回取消订阅函数。 */
  subscribe<T = Record<string, unknown>>(listener: (store: T) => void): PlumeUnsubscribe;
}

export interface PlumeSessionStoreBridgeAPI {
  /** 读取指定会话（默认当前会话）临时 KV 中的指定键。 */
  get<T = unknown>(key: string, sessionId?: string): Promise<T | undefined>;
  /** 订阅当前会话临时 KV 变更推送，返回取消订阅函数。 */
  subscribe<T = Record<string, unknown>>(
    listener: (store: T, sessionId: string) => void,
  ): PlumeUnsubscribe;
}

export interface PlumeSessionSnapshot {
  id: string;
  title?: string;
  cwd?: string;
  status?: string;
  readOnly?: boolean;
}

export interface PlumeSessionBridgeAPI {
  /** 获取当前绑定会话的只读摘要；非会话上下文返回 `null`。 */
  current(): Promise<PlumeSessionSnapshot | null>;
  /** 订阅会话切换或摘要更新，返回取消订阅函数。 */
  subscribe(listener: (session: PlumeSessionSnapshot | null) => void): PlumeUnsubscribe;
}

export interface PlumeNotifyOptions {
  title?: string;
  message: string;
  level?: "info" | "success" | "warn" | "error";
}

export interface PlumeOpenPanelOptions {
  slotId?: string;
  title?: string;
  payload?: Record<string, unknown>;
  /** 短期用户点击手势令牌（默认由桥接脚本在真实点击事件中自动附加）。 */
  gestureToken?: string;
}

export interface PlumeDraftInSessionOptions {
  sessionId?: string;
  text: string;
  /** 短期用户点击手势令牌。 */
  gestureToken?: string;
}

export interface PlumeRequestCardAPI {
  /** 响应 `request_card` 的人工提问或审批请求并提交用户回答。 */
  answer(
    requestId: string,
    answer: string | Record<string, unknown>,
    decision?: string,
  ): Promise<void>;
  /** 拒绝或取消当前 `request_card` 请求。 */
  decline(requestId: string, reason?: string): Promise<void>;
  /** 批准当前请求并允许同类操作自动放行（受宿主安全边界与 Steward 限制）。 */
  allowAuto(requestId: string, scope?: string): Promise<void>;
}

/** `showMenu` / `pickModel` 的锚点：页面元素，或视口坐标矩形（宽高省略时按点处理，如右键位置）。 */
export type PlumePopupAnchor = Element | { x: number; y: number; width?: number; height?: number };

/** 宿主原生菜单的一项；传 `"-"` 或 `{ type: "separator" }` 表示分隔线。 */
export type PlumeMenuItem =
  | "-"
  | { type: "separator" }
  | {
      id: string;
      label: string;
      /** 宿主图标名（与 `.plume-icon-<name>` 同名），未知名称不显示图标。 */
      icon?: string;
      /** 右侧提示文字，如快捷键。 */
      hint?: string;
      danger?: boolean;
      disabled?: boolean;
      checked?: boolean;
    };

export interface PlumeShowMenuOptions {
  /** 省略时锚定到触发本次手势的按钮。 */
  anchor?: PlumePopupAnchor;
  /** 菜单的无障碍名称。 */
  label?: string;
}

export interface PlumeConfirmOptions {
  title?: string;
  message?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: "primary" | "danger";
}

export interface PlumePickModelOptions {
  /** 省略时锚定到触发本次手势的按钮。 */
  anchor?: PlumePopupAnchor;
  /** 当前选中的模型 ID（`<providerId>/<modelId>`），用于打勾。 */
  current?: string;
  /** 选择器的无障碍名称。 */
  label?: string;
  /** 非空时在列表顶部提供「跟随默认」项，选中后返回 `{ id: "" }`。 */
  defaultLabel?: string;
}

export interface PlumePickedModel {
  /** 规范模型 ID；空串表示选了「跟随默认」。 */
  id: string;
  name?: string;
  provider?: string;
  modelId?: string;
}

/** 宿主向隔离 HTML 插件页面注入的冻结 `window.plume` Bridge 对象。 */
export interface PlumeClientBridge {
  readonly remote: PlumeRemoteAPI;
  readonly settings: PlumeSettingsBridgeAPI;
  readonly store: PlumeStoreBridgeAPI;
  readonly sessionStore: PlumeSessionStoreBridgeAPI;
  readonly session: PlumeSessionBridgeAPI;
  readonly request: PlumeRequestCardAPI;

  /** 弹出宿主 Toast 提示。 */
  notify(messageOrOptions: string | PlumeNotifyOptions): Promise<void>;
  /** 打开右侧插件面板（需合法点击手势）。 */
  openPanel(target: string, options?: PlumeOpenPanelOptions): Promise<void>;
  /** 关闭指定或当前右侧插件面板。 */
  closePanel(target?: string): Promise<void>;
  /** 切换到目标会话（需合法点击手势）。 */
  openSession(sessionId: string, options?: { gestureToken?: string }): Promise<void>;
  /** 使用系统默认浏览器打开 `http://` 或 `https://` 外部链接（需合法点击手势）。 */
  openExternal(url: string, options?: { gestureToken?: string }): Promise<void>;
  /** 向目标或当前会话输入框填入草稿文本（需合法点击手势）。 */
  draftInSession(
    textOrOptions: string | PlumeDraftInSessionOptions,
    sessionId?: string,
  ): Promise<void>;
  /** 向当前对话直接发送用户消息（仅限合法点击手势与顶层卡片上下文）。 */
  send(text: string, options?: { gestureToken?: string }): Promise<void>;
  /** 将 `media://<id>` 引用转换为隔离视图内可安全展示的受限 URL。 */
  mediaUrl(uri: string): string;
  /** 主动申报内嵌卡片所需像素高度（合法范围 32..2400）。 */
  resize(height: number): Promise<void>;
  /** 在锚点处弹出宿主原生菜单（需合法用户手势），返回选中项 id；点外或按 Esc 关闭时为 null。 */
  showMenu(items: PlumeMenuItem[], options?: PlumeShowMenuOptions): Promise<string | null>;
  /** 弹出宿主原生确认框（需合法用户手势），点确定返回 true，取消或关闭返回 false。 */
  confirm(titleOrOptions: string | PlumeConfirmOptions): Promise<boolean>;
  /** 在锚点处弹出宿主模型选择器（需合法用户手势），未选择就关闭时为 null。 */
  pickModel(options?: PlumePickModelOptions): Promise<PlumePickedModel | null>;
}

declare global {
  interface Window {
    readonly plume: PlumeClientBridge;
  }
}

export {};
