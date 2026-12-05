// math_symbols.go 维护 LaTeX 数学符号映射表、算子表、字体字母变换与 trust:false 安全命令黑名单。
package diagram

import "strings"

// forbiddenMathCommands 实现严格 trust: false 安全基线，禁用外部链接、图片注入、宏定义与 HTML 属性指令。
var forbiddenMathCommands = map[string]bool{
	"href":            true,
	"url":             true,
	"includegraphics": true,
	"htmlId":          true,
	"htmlClass":       true,
	"htmlStyle":       true,
	"htmlData":        true,
	"def":             true,
	"gdef":            true,
	"edef":            true,
	"xdef":            true,
	"let":             true,
	"newcommand":      true,
	"renewcommand":    true,
	"catcode":         true,
	"input":           true,
	"include":         true,
	"write":           true,
	"openout":         true,
	"immediate":       true,
	"special":         true,
	"csname":          true,
	"expandafter":     true,
}

// mathBigOps 为大算子映射（在块级公式中支持上下限堆叠）。
var mathBigOps = map[string]string{
	"sum":       "∑",
	"prod":      "∏",
	"coprod":    "∐",
	"int":       "∫",
	"iint":      "∬",
	"iiint":     "∭",
	"oint":      "∮",
	"bigcup":    "⋃",
	"bigcap":    "⋂",
	"bigoplus":  "⨁",
	"bigotimes": "⨂",
	"bigvee":    "⋁",
	"bigwedge":  "⋀",
	"bigsqcup":  "⨆",
}

// mathNamedOps 为正体数学函数/极限算子（limitsOps 表示块级公式中上下标放置于正上下方）。
var mathNamedOps = map[string]bool{
	"lim": true, "limsup": true, "liminf": true, "sup": true, "inf": true,
	"max": true, "min": true, "arg": true, "argmax": true, "argmin": true,
	"det": true, "dim": true, "exp": true, "gcd": true, "hom": true,
	"ker": true, "lg": true, "ln": true, "log": true, "Pr": true,
	"sin": true, "cos": true, "tan": true, "cot": true, "sec": true, "csc": true,
	"arcsin": true, "arccos": true, "arctan": true,
	"sinh": true, "cosh": true, "tanh": true, "coth": true,
	"deg": true, "mod": true, "bmod": true, "pmod": true,
}

var mathLimitsOps = map[string]bool{
	"lim": true, "limsup": true, "liminf": true, "sup": true, "inf": true,
	"max": true, "min": true, "argmax": true, "argmin": true, "det": true, "Pr": true,
	"sum": true, "prod": true, "coprod": true, "bigcup": true, "bigcap": true,
	"bigoplus": true, "bigotimes": true, "bigvee": true, "bigwedge": true, "bigsqcup": true,
}

// mathSymbols 覆盖常用希腊字母、二元运算、关系符、集合逻辑、箭头与微积分符号。
var mathSymbols = map[string]string{
	// 小写希腊字母
	"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ϵ",
	"varepsilon": "ε", "zeta": "ζ", "eta": "η", "theta": "θ", "vartheta": "ϑ",
	"iota": "ι", "kappa": "κ", "lambda": "λ", "mu": "μ", "nu": "ν",
	"xi": "ξ", "pi": "π", "varpi": "ϖ", "rho": "ρ", "varrho": "ϱ",
	"sigma": "σ", "varsigma": "ς", "tau": "τ", "upsilon": "υ", "phi": "ϕ",
	"varphi": "φ", "chi": "χ", "psi": "ψ", "omega": "ω",
	// 大写希腊字母
	"Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ",
	"Pi": "Π", "Sigma": "Σ", "Upsilon": "Υ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω",
	// 关系与比较
	"leq": "≤", "le": "≤", "geq": "≥", "ge": "≥", "neq": "≠", "ne": "≠",
	"approx": "≈", "equiv": "≡", "sim": "∼", "simeq": "≃", "cong": "≅",
	"propto": "∝", "ll": "≪", "gg": "≫", "prec": "≺", "succ": "≻",
	"preceq": "⪯", "succeq": "⪰", "asymp": "≍", "doteq": "≐", "models": "⊨",
	"vdash": "⊢", "dashv": "⊣", "perp": "⊥", "parallel": "∥", "mid": "∣", "nmid": "∤",
	// 运算符
	"pm": "±", "mp": "∓", "times": "×", "div": "÷", "cdot": "·", "cdots": "⋯",
	"ldots": "…", "dots": "…", "vdots": "⋮", "ddots": "⋱", "ast": "∗", "star": "⋆",
	"circ": "∘", "bullet": "•", "oplus": "⊕", "ominus": "⊖", "otimes": "⊗",
	"oslash": "⊘", "odot": "⊙", "dagger": "†", "ddagger": "‡", "setminus": "∖",
	"wedge": "∧", "land": "∧", "vee": "∨", "lor": "∨", "neg": "¬", "lnot": "¬",
	"cup": "∪", "cap": "∩", "uplus": "⊎", "sqcap": "⊓", "sqcup": "⊔",
	// 集合与逻辑
	"in": "∈", "notin": "∉", "ni": "∋", "subset": "⊂", "supset": "⊃",
	"subseteq": "⊆", "supseteq": "⊇", "subsetneq": "⊊", "supsetneq": "⊋",
	"emptyset": "∅", "varnothing": "∅", "forall": "∀", "exists": "∃", "nexists": "∄",
	"therefore": "∴", "because": "∵", "top": "⊤", "bot": "⊥",
	// 箭头
	"to": "→", "rightarrow": "→", "leftarrow": "←", "gets": "←", "leftrightarrow": "↔",
	"Rightarrow": "⇒", "Leftarrow": "⇐", "Leftrightarrow": "⇔", "iff": "⇔",
	"implies": "⇒", "impliedby": "⇐", "mapsto": "↦", "longmapsto": "⟼",
	"longrightarrow": "⟶", "longleftarrow": "⟵", "longleftrightarrow": "⟷",
	"Longrightarrow": "⟹", "Longleftarrow": "⟸", "Longleftrightarrow": "⟺",
	"uparrow": "↑", "downarrow": "↓", "updownarrow": "↕",
	"Uparrow": "⇑", "Downarrow": "⇓", "nearrow": "↗", "searrow": "↘",
	"swarrow": "↙", "nwarrow": "↖", "hookrightarrow": "↪", "hookleftarrow": "↩",
	// 微积分与杂项
	"infty": "∞", "partial": "∂", "nabla": "∇", "hbar": "ℏ", "ell": "ℓ",
	"Re": "ℜ", "Im": "ℑ", "wp": "℘", "aleph": "ℵ", "angle": "∠", "triangle": "△",
	"square": "□", "diamond": "◇", "clubsuit": "♣", "diamondsuit": "♢",
	"heartsuit": "♡", "spadesuit": "♠", "prime": "′", "degree": "°",
	"checkmark": "✓", "backslash": "\\",
	// 括号与转义符
	"langle": "⟨", "rangle": "⟩", "lfloor": "⌊", "rfloor": "⌋",
	"lceil": "⌈", "rceil": "⌉", "lbrace": "{", "rbrace": "}",
	"vert": "|", "Vert": "‖", "{": "{", "}": "}", "%": "%", "$": "$", "&": "&", "#": "#", "_": "_",
}

// mathSpacing 映射 TeX 显式水平间距（单位 em）。
var mathSpacing = map[string]float64{
	",":         0.17,
	":":         0.22,
	">":         0.22,
	";":         0.28,
	" ":         0.33,
	"!":         -0.12,
	"quad":      1.0,
	"qquad":     2.0,
	"enspace":   0.5,
	"thinspace": 0.17,
}

// mathRelationSet 判断是否为需要在两侧加宽间距的关系符或二元运算符。
var mathRelationSet = map[string]bool{
	"=": true, "<": true, ">": true, "≤": true, "≥": true, "≠": true,
	"≈": true, "≡": true, "∼": true, "≃": true, "≅": true, "∝": true,
	"∈": true, "∉": true, "⊂": true, "⊃": true, "⊆": true, "⊇": true,
	"→": true, "←": true, "↔": true, "⇒": true, "⇐": true, "⇔": true, "↦": true,
	"⟶": true, "⟹": true, "⟺": true,
}

var mathBinarySet = map[string]bool{
	"+": true, "-": true, "−": true, "±": true, "∓": true, "×": true, "÷": true,
	"·": true, "⊕": true, "⊗": true, "∪": true, "∩": true, "∧": true, "∨": true, "∘": true,
}

// mathBlackboard 将常见黑板粗体字母映射为标准 Unicode 双线体符号。
var mathBlackboard = map[rune]rune{
	'A': '𝔸', 'B': '𝔹', 'C': 'ℂ', 'D': '𝔻', 'E': '𝔼', 'F': '𝔽', 'G': '𝔾',
	'H': 'ℍ', 'I': '𝕀', 'J': '𝕁', 'K': '𝕂', 'L': '𝕃', 'M': '𝕄', 'N': 'ℕ',
	'O': '𝕆', 'P': 'ℙ', 'Q': 'ℚ', 'R': 'ℝ', 'S': '𝕊', 'T': '𝕋', 'U': '𝕌',
	'V': '𝕍', 'W': '𝕎', 'X': '𝕏', 'Y': '𝕐', 'Z': 'ℤ',
	'0': '𝟘', '1': '𝟙', '2': '𝟚',
}

func applyMathFontTransform(s string, style mathFontStyle) string {
	if style != fontBlackboard {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) * 2)
	for _, r := range s {
		if bb, ok := mathBlackboard[r]; ok {
			b.WriteRune(bb)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mathDelimiterPair(env string) (left, right string) {
	switch env {
	case "pmatrix":
		return "(", ")"
	case "bmatrix":
		return "[", "]"
	case "Bmatrix":
		return "{", "}"
	case "vmatrix":
		return "|", "|"
	case "Vmatrix":
		return "‖", "‖"
	case "cases", "dcases":
		return "{", ""
	default:
		return "", ""
	}
}
