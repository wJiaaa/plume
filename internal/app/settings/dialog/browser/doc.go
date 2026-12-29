// Package browser 实现「设置 › 浏览器」与「设置 › 插件 › 内置 › 内置浏览器」共享的本体原生设置页。
// 直连 browserdata.BrowserSettings 单轨事实源（统一搜索引擎列表与起始页收藏），经窄 Host 解耦，
// 零插件 RPC 与互斥锁，通过 reqGen 世代围栏阻断异步乱序回包覆写。
package browser
