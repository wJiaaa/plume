// vars.go 实现环境变量名/请求头名校验与机密名称识别（与原版 Electron vars.ts 逐词规则一致）。
package store

import (
	"regexp"
	"strings"
)

var (
	envNamePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	headerNamePattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	wordSplitPattern  = regexp.MustCompile(`[^A-Z0-9]+`)
	secretSuffixRe    = regexp.MustCompile(`(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PASSPHRASE|BEARER|JWT)$`)

	secretWords = map[string]bool{
		"KEY": true, "TOKEN": true, "SECRET": true, "PASSWORD": true,
		"PASS": true, "PASSWD": true, "PASSPHRASE": true, "PAT": true,
		"AUTH": true, "AUTHORIZATION": true, "BEARER": true,
		"CREDENTIAL": true, "CREDENTIALS": true, "COOKIE": true, "DSN": true,
		"JWT": true, "SIGNING": true, "PRIVATE": true,
	}

	databaseWords = map[string]bool{
		"DATABASE": true, "DB": true, "POSTGRES": true, "POSTGRESQL": true,
		"PG": true, "MYSQL": true, "MONGO": true, "MONGODB": true,
		"REDIS": true, "CONNECTION": true,
	}
)

// LooksSecret 按词切分判断变量名或请求头名是否疑似机密（密钥/令牌/密码/数据库连接串）。
// 避免按裸子串误伤 PATH（含 PAT）或 API_BASE_URL。
func LooksSecret(name string) bool {
	upper := strings.ToUpper(name)
	rawWords := wordSplitPattern.Split(upper, -1)
	hasDB := false
	hasConnTarget := false
	for _, w := range rawWords {
		if w == "" {
			continue
		}
		if secretWords[w] || secretSuffixRe.MatchString(w) {
			return true
		}
		if databaseWords[w] {
			hasDB = true
		}
		if w == "URL" || w == "URI" || w == "STRING" {
			hasConnTarget = true
		}
	}
	return hasDB && hasConnTarget
}

// IsValidEnvName 校验字符串是否为合法 POSIX 环境变量名。
func IsValidEnvName(name string) bool {
	return envNamePattern.MatchString(name)
}

// IsValidHeaderName 校验字符串是否为合法 HTTP 请求头名。
func IsValidHeaderName(name string) bool {
	return headerNamePattern.MatchString(name)
}

// BuildVarView 根据 LooksSecret 构造对界面安全的变量视图（机密项不暴露原值）。
func BuildVarView(name, value string, optional bool) VarView {
	if LooksSecret(name) {
		return VarView{
			Name:     name,
			Secret:   true,
			Filled:   value != "",
			Optional: optional,
		}
	}
	return VarView{
		Name:     name,
		Value:    value,
		Secret:   false,
		Filled:   value != "",
		Optional: optional,
	}
}
