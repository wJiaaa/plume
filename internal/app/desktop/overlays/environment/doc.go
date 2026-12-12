// Package registry 实现注册制「环境卡片」引擎，负责统一管理、排序并渲染快捷入口、项目脚本、
// 子代理、侧边提问、后台任务、定时任务、已用技能与压缩记录分节。
//
// 职责边界与不变量：
//   - 仅向下依赖 environment、bgjobs、wakeups、scripts、locales 与 L2 UI 原语，零横向依赖其他 L3 业务域；
//   - 界面文案统一来自 internal/infra/locales，严禁在包内维护静态中文 Labels 表。
package registry
