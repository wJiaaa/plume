# 需求 #005：多智能体形象精细重构（彻底去外圈丑边框 + 完整复刻 Arc AI / Ghost / Cube / Pixel 四大 Mascot 家族）

| 字段 | 内容 |
|---|---|
| 编号 | `#005` |
| 创建时间 | `2026-12-09 16:55` |
| 代码基线 | `HEAD=e7e7f8f1` / `github.com/egoist/mygo@v1.0.0-beta.8` / `satin-mygo@v0.2.1` |
| 优先级 | **P1（核心品牌视觉与多智能体辨识度精细升级：彻底告别单一圆球 + 外圈丑边框的粗糙感）** |
| 状态 | `[x] 已实现`（提交 `96280f34` + 四大家族联动 `f3c9e434`，2026-12-09 验收 PASS） |
| 参考标杆 | Arc UI `AI mascot`（`https://uiarc.dev/components/ai-mascot`）、`Ghost mascot`（`https://uiarc.dev/components/ghost-mascot`）、`Cube mascot`（`https://uiarc.dev/components/cube-mascot`）、`Pixel mascot`（`https://uiarc.dev/components/pixel-mascot`） |
| 关联记录 | 迭代重构需求 `#002`（`d8d7c81d`），协同修复 `#016`（灵动岛胶囊多头像叠放脏圈与公转点穿模） |

---

## 一、现状实测差距（对照真机截图与 Arc 官网标杆）

1. **多余难看的外圈边框 / 灰白圆环脏圈**：
   - `internal/ui/atoms/mascot/mascot_draw.go:65, 192-193` 强制给本体绘制 `StrokePath(col.Outline)` 外描边圆环，在「设置 → 智能体」8 个内置智能体列表里每个头像外面都套着一圈灰白边框；
   - `internal/ui/atoms/display/avatar_pile.go:146-152` 与 `internal/ui/molecules/agentplan/status/status_mascots.go:148-154` 又在多只叠放头像外包了一层灰底圆币盘 + `1.5px` 粗白描边环，导致三只叠放时出现「灰白套娃脏圈」且公转小圆点反复穿模戳破圆环！
2. **配色与眼色完全偏离 Arc 质感**：
   - `mascot_draw.go:48-53` 把浅色眼阈值写死为 `colorLuminance(body) < 0.26`，导致几乎所有彩色本体都画成了「黑黝黝两根黑棍眼」，看起来像廉价糖果圆球贴纸；
   - 对照 Arc 原版（`ai-mascot` / `ghost-mascot` / `cube-mascot`）：精致高质感本体色（深墨炭或低噪饱和品牌色）配**明亮纯净的白色/浅色圆润竖眼**（仅经典极浅米白 `sheet` 小幽灵用深墨色眼），且本体无外圈描边、立体受光克制柔和。
3. **千篇一律全是同一个圆球，毫无多智能体丰富度**：
   - `display.AgentAvatar` 与 `display.AgentMascot` 直接丢弃了 `avatar.Shape`；
   - 导致「设置 → 智能体」中 8 个内置智能体（`explore`、`general`、`plan`、`plan-review`、`reason`、`review`、`simple`、`verify`）、并行运行中的多只子智能体、甚至设置页头像编辑器的「16 格形状选择器」（`settings_overlays.go:305-315`）里画出的**全都是一模一样的单调圆球**，缺乏形态差异与鲜活表情！

---

## 二、精细复刻规格：完整 Arc 4 大 Mascot 家族（零外圈边框 + 高对比明亮眼 + 6 态 + `stopped`）

在 `internal/ui/atoms/mascot/` 内部扩展 `Variant` 枚举与独立纯 GPU 矢量绘制模块（包内总文件数控制在 ≤ 9 个，严格 ≤ 12 上限；每文件 ≤ 400 行；严禁任何 `Element.Mask` / `clipMasker`）：

### 1. 全局统一视觉铁律（4 大家族共同遵守）
- **绝对零外圈边框**：删除 `mascot_draw.go:192-193` 的 `StrokePath(col.Outline)`；删除 `avatar_pile.go:146-152` 与 `status_mascots.go:148-154` 的灰白圆币底盘与外环描边（多只微叠改为干净的纯本体错位叠放或极克制轻量透明间距，绝不画厚重灰白圈，且公转点/闪光星严格收束在安全画布内绝不穿模）；
- **高质感色彩与明亮白眼**：饱和主体色 / 深墨色一律搭配**纯净明亮白眼**（`#ffffff` / `#f8fafc`），仅极浅高亮色（亮度 `> 0.72`，如经典 `sheet` 白幽灵）切换为深墨色眼（`#181a20`）；调校 16 色盘去廉价荧光感，确保明暗双主题通透耐看；
- **尺寸自适应（`<56px` 紧凑清晰模式 vs `≥56px` 精致完整模式）**：小尺寸（16px–36px）紧致撑满画布、加大眼睛与特征元素、隐藏地面细线与繁杂微噪确保 1× 清晰锐利；大尺寸完整呈现柔和接触投影、立体暗面与书写/打印地面线；
- **全状态 400–420ms 无缝姿态融合 + 静态终态/`ReduceMotion` 零空转 CPU**。

### 2. 四大 Mascot 家族逐一精细复刻规格

| 家族枚举 | 对标组件 | 几何形态与视觉精髓（1:1 对齐 Arc 实测参数） | 6 态 + `stopped` 专属表情与微动效 |
|---|---|---|---|
| **`VariantPebble`** | Arc `AI mascot` | 基准 `112×112`（`<56px` 紧凑版紧缩至 `84×84`），饱满圆润软卵石 `72×68`（宽高比 `1.06:1`，路径 `M60 28 C84 28 96 44 96 64 C96 84 82 96 60 96 C38 96 24 84 24 64 C24 44 36 28 60 28 Z`）；**无外圈描边、无渐变杂噪**，采用同轮廓**双层错位立体暗面**（底层暗一阶 `shade`，上层主色 `body` 左上偏移 `(-2.5, -4)` 自然露出一弯右下月牙暗面）；两根垂直圆头胶囊眼（宽 `8` 高 `16`，中心 `(47,60)/(73,60)`，紧凑版加粗至 `10.5`）；右上角独立伴随圆点 `(93,25) r=4.5`（紧凑 `r=7`）；变换锚点钉在脚底 `(60,96)` 稳如泰山；`≥56px` 底影 `(60,104) rx=29 ry=3.2` | `idle` 无公倍数慢正弦浮/摇/呼吸 + 2.4–5.2s 偶发双眨（160ms）+ 轻瞥；`listening` 上抬前倾放大 `scale(1.04,1.03)` + 眼放大 `1.16×` + 圆点声波脉动；`thinking` 歪头 `+2.6°` 仰望 + **圆点 3D 椭圆公转（前/后双层切换，跨额前显露眼色 glint）**；`writing` 俯视追读笔尖在地面画出虚线行再清零回程；`done` 眼经横线平滑弯成开心拱弧 `^ ^` + 圆点缩零长出**一大一小两颗尖锐四角星芒**反向轻转；`error` 0.7s 衰减摇头沉降 + 缩小眼 + 八字担忧短眉 + 圆点暗沉；`stopped` 柔和去饱和微闭休眠眼 |
| **`VariantGhost`** | Arc `Ghost mascot` | 基准 `120×120`（`<56px` 紧凑 `104×104`），经典圆顶幽灵（宽 `60~64` 高 `72~76`，宽高比 `0.84:1`）：顶部半圆穹顶（圆心 `(60,46) r=28`），两侧微张至底部由**两列行进正弦波合成的精确 Hermite 三次曲线 3 波浪裙摆**（逐帧重建且滞后浮沉——上升拉长收窄、下落裙摆扬起外展）；同轮廓双层错位暗面 `(-1.8, -3)` 制造右下体积感（零外圈圆框）；两颗实心竖卵形眼 `(50,50)/(70,50)`（宽 `7.4` 高 `10.6`，紧凑版加宽至 `10`）；底影 `(60,112) rx=23 ry=3.1` 随浮高同步缩放并淡化（透明度 `0.57~0.97`） | `idle` 柔和上下漂浮 + 轻摇 + 3 波行进裙摆 + 眨眼张望；`listening` 前凑下沉 + 左歪头 `-4.4°` + `scale(1.05)` + 眼放大圆睁；`thinking` 高浮 + **本体进入半透明灵体态（`opacity≈0.56`）而双眼清晰不透明** + 抬头看右上 `(90,21)` **动态卷入/擦除自转小漩涡**；`writing` 左移让位 + 右倾俯视 + **右下悬浮双段斜向极简钢笔沿地面逐词写出波浪手写折线**；`done` 恢复不透明微扬 + 实心弯月笑眼 + 右上大/小双四角星（320ms 旋转放大入场）；`error` 1.2s 衰减轻晃下沉 + 裙摆收敛 + 下垂八字忧郁泪滴眼；`stopped` 柔淡低浮闭眼 |
| **`VariantCube`** | Arc `Cube mascot` | 基准 `100×100`，**真 3D 数学驱动 8 顶点 `(yaw, roll, pitch)` + 固定 32° 俯角相机投影**：对外凸包 6 外角做二次贝塞尔圆角剪裁（外廓温润柔和），内部 3 个可见棱面按精确尖角四边形铺满（交界棱线锐利清晰，零外圈圆框）；左上方光源实时按面法线在 Oklab 空间三锚色连续插值（`top` 最亮 / `front` 居中 / `side` 最暗）；五官（双圆角竖矩形眼 `10×17 rx=5`，紧凑 `14×24` + 微笑嘴弧）经每帧实时 2D 仿射矩阵严丝合缝贴合正面平面；`≥56px` 配底部菱形接触影 | `idle` 无公倍数慢正弦微摇/浮/倾 + 2.6–4.9s 眨眼（170ms）；`thinking` 停顿 `0.5s` → **`0.8s` cubic ease-in-out 90° 四分之一圈步进自转**（旧正面脸转至侧缘淡出、新转来面脸淡入睁眼，零接缝无限循环）；`writing` 前倾低头 + 眼睛下移左右扫视 + 每 `360ms` 脚下前方**斜向打印滑出 1.44s 文本线段**（每 4 行轻点头）；`done` 微蹲回稳 + 开心弯弧眼 + 加深微笑嘴 + 右上大/小双四角星；`error` `0.56s` 平方包络 3.5 次干净抖停（末速归零）+ 八字愁眉 + 倒拱撇嘴；`stopped` 静止去饱和闭眼 |
| **`VariantPixel`** | Arc `Pixel mascot` | 严格 **`24×24` 整数像素栅格**（边缘锐利无抗锯齿发糊，零外圈圆框）：主体基准 `(5,9)` 复古 CRT 小机器人（顶中 `2×2` 发光尖端天线、`14×10` 切角像素机身含 `1px` 内侧右下暗影、左右 `1×2` 可动像素短臂、内嵌 `10×5` 切角深色 CRT 屏幕、屏内两块 `2×3` 亮色像素眼、底行 `y=22` `10×1` 像素投影）；固定 **`40ms` 步进时钟（25fps）**，全整像素跳变，状态切换逐像素平滑过渡绝不硬切 | `idle` `2s` 周期 `1px` 轻弹（上浮时底影淡至 `0.7`）+ `8s` 周期眨眼与 `1px` 左右张望；`thinking` 眼缩 `2×2` 右看 + 右上逐格弹出 `9×5` 像素思考云气泡（内 3 颗像素点 `1.12s` 依次跑马灯高亮）；`writing` 双短臂错拍敲击机身下方逐格弹出的 `16×3` 像素键盘（键帽像素随机闪烁，1.6s 8 拍节奏）+ 眼俯视扫描；`done` 步进欢呼跳跃（顶部停顿 `120ms` 无回弹落稳）+ `^ ^` 像素笑眼 + 脸颊 `1×1` 像素腮红；`error` 机身/短臂无力下沉 `1px` 底影加宽至 `12px` + **危险玫红色 `3×3` 像素叉眼 `× ×`** 配微染红底屏；`stopped` 屏暗像素闭眼 `- -` |

---

## 三、全仓落地与角色映射（含「设置 → 智能体」焕新）

1. **内置 8 个智能体丰富造型与个性分配（`internal/plugin/builtin/collab/subagents/builtin_schemas.go`）**：
   - 将 8 个内置角色均匀映射到 **4 大 Mascot 家族 × 8 种互异精致配色**（彻底消除千篇一律）：
     * **`explore`**（只读探索）：`VariantGhost`（清透翠绿/薄荷青，飘逸探索感）
     * **`general`**（通用全能）：`VariantPebble`（经典钴蓝，可靠伙伴感）
     * **`plan`**（分析规划）：`VariantCube`（优雅紫罗兰，结构严谨感）
     * **`plan-review`**（方案核实）：`VariantCube`（沉稳靛蓝，三维审视感）
     * **`reason`**（深度推理）：`VariantGhost`（温暖琥珀橙，灵光思索感）
     * **`review`**（代码审查）：`VariantPixel`（质感洋红/玫瑰，精准检视感）
     * **`simple`**（批量速办）：`VariantPixel`（精致暖褐/石墨，高效机械感）
     * **`verify`**（执行验证）：`VariantPebble`（清冽青绿，验证闭环感）
   - 同角色多实例并行时，保留 `DistinctAvatarVariant(base, slot)`（互质步长防撞）——**同一家族或跨家族多只并行时每只颜色/造型高辨识不撞脸**；兼容历史 16 个旧 `AvatarShape` 持久化字符串，通过 `MascotVariantForShape` 确定性无损映射，老用户磁盘配置 0 破坏。
2. **「设置 → 智能体」页面（`settings_page.go`、`settings_editor.go`、`settings_overlays.go`）全面升级**：
   - 列表中 8 个内置智能体全部渲染各自所属的 **Arc 家族无外圈活体 Mascot**（`34px`），支持轻微自然眨眼呼吸与**鼠标悬停整行时触发灵动交互表情**（如 `listening`/`thinking`/`done` 轻交互反馈，`ReduceMotion` 自动静止），让设置列表瞬间鲜活高级；
   - 编辑弹窗的头像选择器（`settings_overlays.go:303-315`）将原本「16 个一模一样的圆球」重构为清晰的 **4 大家族造型切换（AI 卵石 / 幽灵 / 3D 方块 / 像素机器人）+ 16 色盘选择器 + 实时表情状态预览**！
3. **全仓全部 10 处头像调用点统一透传 `Variant` + `Palette`**：
   - 覆盖 `settings_page.go`、`settings_editor.go`、`settings_overlays.go`、`cards.go`（TaskCard / DeliveryRow / AvatarPile）、`contributors.go`、`panel.go`（右侧 26px 纯净详情头）、`status_mascots.go`（主会话灵动岛胶囊 + 展开列表行），彻底统一无外圈风格与主题插值同步。

---

## 四、验收标准与实测结果（`96280f34` / `f3c9e434`）

- [x] **视觉零外圈核验**：彻底移除 `mascot` 外轮廓描边环与 `avatar_pile` / `status_mascots` 灰白圆币脏圈；双主题 24 帧 2× 动态审计与真机核验确认全仓零外圈描边、零圆币脏圈、零公转穿模，饱和本体配干净明亮白眼。
- [x] **4 大家族 × 7 态独立测试与双主题 2× 渲染核验**：`internal/ui/atoms/mascot/mascot_test.go`、`internal/ui/atoms/display/agent_avatar_test.go` 与 `internal/ui/molecules/agentplan/status/status_mascots_variant_test.go` 完整覆盖 `Pebble` / `Ghost` / `Cube` / `Pixel` 4 家族 × 7 态 + 16 种历史 `AvatarShape` 无损兼容；24 帧动态序列实证 Pebble 3D 公转前景融色、Ghost 3 波裙摆/半透明旋涡/悬浮钢笔、Cube 90° 步进自转贴脸五官与吐线、Pixel 40ms 步进思考云与闪烁键盘。
- [x] **「设置 → 智能体」真机双主题 E2E 核验**：实机浅/深双主题核实 8 个内置智能体按 4 大家族呈现（Ghost：`explore`/`reason`；Pebble：`general`/`verify`；Cube：`plan`/`plan-review`；Pixel：`review`/`simple`），头像编辑器呈现「实时预览舞台 + 7 态切换 + 4 家族宽卡 + 16 色盘」；`f3c9e434` 完成灵动岛胶囊簇、展开列表与右侧单智能体详情头全量 `Variant` 透传。
- [x] **性能与红线**：`make check`、`make check-sdk`、改动包 `-race`、`TestNoProductionMaskLinearGradient` 与真机 Metal `sample`（`waitLast=0` / `syncAtlas=0`）全绿。
