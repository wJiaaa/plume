// Package bots 实现 Bots 插件（plume.bots）的原生页面与左栏：智能体列表、空状态、新建草稿、私聊与配置页。
// 视图只经 pluginsurface.View 的 Call/Subscribe 与插件通信；会话状态、私聊窗格、头像位图与模型菜单全部由宿主经 hostKit 注入。
package bots
