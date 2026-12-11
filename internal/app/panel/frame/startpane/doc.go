// Package startpane 实现右侧面板「开始」页的居中排版、胶囊搜索/网址框、
// 快捷入口与插件扩展子菜单，以及 11 类会话动态分区与「自定义分区」勾选浮层。
//
// 职责边界与不变量：
//   - 本包仅消费聚合后的纯值快照与显式 Host 回调，零反向依赖 *state.App；
//   - 动态分区顺序由权威注册表 SectionCatalog 唯一定义。
package startpane
