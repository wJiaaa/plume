/**
 * Plume 插件 v2 隔离 HTML 视图层（`plume-plugin-ui://`）前端 `window.plume` Bridge 类型声明
 * 与 `:root` 主题 CSS 变量参考。
 *
 * 与宿主 `internal/app/shell/pluginui/bridge.js`、`bridge.go`、`theme_sync.go` 保持一致。
 *
 * ## 宿主自动提供、插件直接可用的界面能力
 * - **主题变量**：`:root` 注入下方 `PlumeThemeVariable` 列出的全部变量，切换明暗、换肤、代码主题或「减少动态效果」时实时刷新；
 *   取值与原生界面同源（按钮各语气取色与原生按钮一致，代码高亮跟随所选代码主题）。
 * - **基础样式**：注入 `.plume-*` 基础类（按钮 `.plume-btn` 及 `-primary/-accent/-secondary/-ghost/-danger/-sm/-lg/-pill/-block`、
 *   `.plume-icon-btn`、`.plume-input`、`.plume-textarea`、`.plume-select`、`.plume-switch`、`.plume-card`、`.plume-list`/`.plume-row`、
 *   `.plume-tabs`/`.plume-tab`、`.plume-tag`、`.plume-avatar`、`.plume-empty`、`.plume-skeleton`、`.plume-prose`、`.plume-code`、`.plume-page`），
 *   外观与原生控件一致，直接写类名即可。
 * - **图标**：`<i class="plume-icon plume-icon-<名称>"></i>` 显示与原生界面同款图标（随文字颜色着色，尺寸取 `--plume-icon-size`，默认 1em）；
 *   需要图片地址时用 `` `/${encodeURIComponent(plume.surfaceId)}/__plume_icons/<名称>.svg` ``。名称与 manifest / UI 文档的 `icon` 字段同一套。
 * - **原生弹窗**：`showMenu` / `confirm` / `pickModel` 直接弹出宿主原生菜单、确认框与模型选择器（需合法用户手势）。
 * - **页底输入框**：独立页在 manifest 声明 `page_composer` 槽位并发布 `composer` 文档后，宿主在网页下方画基座共用输入框，
 *   发送时把文字、@ 到的候选与所选模型通过 `ui.action` 交给插件。
 */

export type PlumeUnsubscribe = () => void;

/** 主题色变量名（`--plume-<名称>`）。 */
export type PlumeThemeColor =
  | "bg" | "shell" | "settings-bg" | "sidebar" | "card" | "surface-card" | "surface-border" | "card-hover" | "elevated"
  | "input" | "ink" | "ink-muted" | "ink-faint" | "icon" | "icon-muted" | "accent" | "accent-dim" | "on-accent"
  | "line" | "line-soft" | "line-float" | "danger" | "success" | "warning"
  | "inline-code-bg" | "inline-code-fg" | "inline-code-ring" | "skeleton-base" | "skeleton-sheen" | "skeleton-border";

/** 按钮语气（`--plume-btn-<语气>-<部位>`），与原生按钮同一套取色。 */
export type PlumeButtonTone = "primary" | "accent" | "danger" | "secondary" | "outline" | "ghost";
export type PlumeButtonPart =
  | "bg" | "bg-hover" | "bg-active" | "bg-disabled" | "fg" | "fg-hover" | "fg-disabled" | "border" | "border-hover" | "border-disabled";

/** 代码配色（`--plume-code-<名称>`），跟随用户所选代码主题。 */
export type PlumeCodeColor =
  | "bg" | "fg" | "added" | "deleted" | "keyword" | "string" | "number" | "comment" | "function" | "type"
  | "variable" | "operator" | "punctuation" | "tag" | "property";

/** 宿主注入 `:root` 的全部 CSS 变量。`-rgb` 变量是 `r, g, b` 三元组，可写 `rgba(var(--plume-accent-rgb), 0.12)`。 */
export type PlumeThemeVariable =
  | `--plume-${PlumeThemeColor}`
  | `--plume-${"ink" | "ink-faint" | "accent" | "danger" | "success" | "warning"}-rgb`
  | `--plume-btn-${PlumeButtonTone}-${PlumeButtonPart}`
  | `--plume-code-${PlumeCodeColor}`
  | `--plume-radius-${"xs" | "sm" | "btn" | "card" | "dialog" | "bubble" | "pill"}`
  | `--plume-shadow-${"card" | "popover" | "dialog" | "pill"}`
  | `--plume-prose-${"line-height" | "letter-spacing" | "block-spacing" | "item-spacing" | "list-indent" | "quote-bar" | "code-radius" | "code-padding"}`
  | `--plume-duration-${"instant" | "overlay-in" | "overlay-out" | "small" | "small-out" | "medium" | "medium-out" | "large"}`
  | `--plume-font-${"sans" | "mono" | "display" | "title" | "body" | "control" | "small" | "caption" | "label" | "micro"}`
  | `--plume-space-${2 | 4 | 6 | 8 | 10 | 12 | 16 | 20 | 24 | 32}`
  | `--plume-height-${"xs" | "sm" | "compact" | "md" | "default" | "form" | "lg"}`
  | `--plume-weight-${"regular" | "medium" | "semibold"}`
  | `--plume-ease-${"out" | "out-strong" | "enter" | "in" | "in-out" | "overshoot" | "open"}`
  | "--plume-press-scale"
  | "--plume-dark"
  | "--plume-dark-mix";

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
  /** 覆盖提示的首行；省略时首行就是 `message`。 */
  title?: string;
  /** 首行下方的补充说明。 */
  body?: string;
  level?: "info" | "success" | "warning" | "error";
}

export interface PlumeOpenPanelOptions {
  slotId?: string;
  title?: string;
  payload?: Record<string, unknown>;
  /** 短期用户点击手势令牌（默认由桥接脚本在真实点击事件中自动附加）。 */
  gestureToken?: string;
}

export interface PlumePickDirectoryOptions {
  /** 系统目录选择框的标题。 */
  title?: string;
}

export interface PlumePickDirectoryResult {
  /** 选中的目录（宿主已为本插件授权读写）；取消时为空串。 */
  path: string;
  paths: string[];
  cancelled: boolean;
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

  readonly pluginId: string;
  readonly surfaceId: string;

  /** 页面将被宿主回收前回调（如超出同时打开上限），可在 90ms 内保存状态；返回取消订阅函数。 */
  onBeforeUnmount(listener: (event: { surfaceId: string; reason: string }) => void | Promise<void>): PlumeUnsubscribe;
  /** 弹出宿主 Toast 提示。 */
  notify(message: string, options?: PlumeNotifyOptions): Promise<void>;
  /** 打开右侧插件面板（需合法点击手势）。 */
  openPanel(target: string, options?: PlumeOpenPanelOptions): Promise<void>;
  /** 关闭指定或当前右侧插件面板。 */
  closePanel(target?: string): Promise<void>;
  /** 切换到目标会话（需合法点击手势）。 */
  openSession(sessionId: string, options?: { gestureToken?: string }): Promise<void>;
  /** 使用系统默认浏览器打开 `http://` 或 `https://` 外部链接（需合法点击手势）。 */
  openExternal(url: string, options?: { gestureToken?: string }): Promise<void>;
  /** 向目标会话（空串为当前会话）输入框填入草稿文本（需合法点击手势）。 */
  draftInSession(sessionId: string, text: string): Promise<void>;
  /** 弹出系统目录选择框并为本插件授权所选目录（需合法用户手势）。 */
  pickDirectory(options?: PlumePickDirectoryOptions): Promise<PlumePickDirectoryResult>;
  /** 设置本插件入口的角标数字，0 为清除；target 省略时作用于当前页面或面板（setTitle / setUnread 同理）。 */
  setBadge(count: number, target?: string): Promise<void>;
  /** 设置本插件入口或面板标签的标题。 */
  setTitle(title: string, target?: string): Promise<void>;
  /** 设置本插件入口或面板标签的未读圆点。 */
  setUnread(unread: boolean, target?: string): Promise<void>;
  /** 向当前对话直接发送用户消息（仅限合法点击手势与顶层卡片上下文）。 */
  send(text: string, options?: { gestureToken?: string }): Promise<void>;
  /** 将 `media://<id>` 引用转换为隔离视图内可安全展示的受限 URL。 */
  mediaUrl(uri: string): string;
  /** 主动申报内嵌卡片所需像素高度（合法范围 32..2400）。 */
  resize(height: number): Promise<void>;
  /** 告诉宿主页面已画好首屏，可撤掉加载骨架；不调用时宿主在页面加载后自动判定。 */
  ready(): Promise<unknown>;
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
