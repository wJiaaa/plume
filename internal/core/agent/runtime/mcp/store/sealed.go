// sealed.go 基于 Plume Vault（plume-sealed:v1:）对配置中的机密环境变量、请求头与插件状态值执行加密落盘与读出解密。
package store

import (
	"fmt"

	"plume/internal/infra/storage/vault"
)

const vaultNamespace = "plume.mcp"

// SealServers 在写盘前加密所有疑似机密（LooksSecret）、非空、非占位符且尚未加密的配置值。
func SealServers(servers []ServerConfig, v *vault.Vault) ([]ServerConfig, error) {
	if v == nil || len(servers) == 0 {
		return cloneServers(servers), nil
	}
	pv := v.PluginSecrets(vaultNamespace)
	out := make([]ServerConfig, len(servers))
	for i, s := range servers {
		cp := s.Clone()
		var err error
		if cp.Env, err = mapStringVars(cp.Env, sealValue(pv)); err != nil {
			return nil, fmt.Errorf("mcp store: seal env for %s: %w", s.ID, err)
		}
		if cp.Transport != TransportStdio {
			if cp.Headers, err = mapStringVars(cp.Headers, sealValue(pv)); err != nil {
				return nil, fmt.Errorf("mcp store: seal headers for %s: %w", s.ID, err)
			}
		}
		out[i] = cp
	}
	return out, nil
}

// OpenServers 读出配置时解密全部 plume-sealed:v1: 密文；密钥不匹配视为空串，钥匙文件不可读时返回错误。
func OpenServers(servers []ServerConfig, v *vault.Vault) ([]ServerConfig, error) {
	if v == nil || len(servers) == 0 {
		return cloneServers(servers), nil
	}
	pv := v.PluginSecrets(vaultNamespace)
	out := make([]ServerConfig, len(servers))
	for i, s := range servers {
		cp := s.Clone()
		var err error
		if cp.Env, err = mapStringVars(cp.Env, openValue(pv)); err != nil {
			return nil, fmt.Errorf("mcp store: open env for %s: %w", s.ID, err)
		}
		if cp.Transport != TransportStdio {
			if cp.Headers, err = mapStringVars(cp.Headers, openValue(pv)); err != nil {
				return nil, fmt.Errorf("mcp store: open headers for %s: %w", s.ID, err)
			}
		}
		out[i] = cp
	}
	return out, nil
}

// SealPluginStates 在写盘前加密 plugins 段中疑似机密的占位符取值。
func SealPluginStates(states map[string]PluginServerState, v *vault.Vault) (map[string]PluginServerState, error) {
	if len(states) == 0 {
		return map[string]PluginServerState{}, nil
	}
	out := make(map[string]PluginServerState, len(states))
	var pv *vault.PluginVault
	if v != nil {
		pv = v.PluginSecrets(vaultNamespace)
	}
	for id, st := range states {
		cp := st.Clone()
		if pv != nil {
			var err error
			if cp.Env, err = mapStringVars(cp.Env, sealValue(pv)); err != nil {
				return nil, fmt.Errorf("mcp store: seal plugin state %s: %w", id, err)
			}
		}
		out[id] = cp
	}
	return out, nil
}

// OpenPluginStates 读出配置时解密 plugins 段中的密文条目。
func OpenPluginStates(states map[string]PluginServerState, v *vault.Vault) (map[string]PluginServerState, error) {
	if len(states) == 0 {
		return map[string]PluginServerState{}, nil
	}
	out := make(map[string]PluginServerState, len(states))
	var pv *vault.PluginVault
	if v != nil {
		pv = v.PluginSecrets(vaultNamespace)
	}
	for id, st := range states {
		cp := st.Clone()
		if pv != nil {
			var err error
			if cp.Env, err = mapStringVars(cp.Env, openValue(pv)); err != nil {
				return nil, fmt.Errorf("mcp store: open plugin state %s: %w", id, err)
			}
		}
		out[id] = cp
	}
	return out, nil
}

func sealValue(pv *vault.PluginVault) func(name, value string) (string, error) {
	return func(name, value string) (string, error) {
		if !LooksSecret(name) || value == "" || IsPlaceholder(value) || vault.IsPluginSealed(value) {
			return value, nil
		}
		return pv.Seal(value)
	}
}

func openValue(pv *vault.PluginVault) func(name, value string) (string, error) {
	return func(_ string, value string) (string, error) {
		if !vault.IsPluginSealed(value) {
			return value, nil
		}
		plain, ok, err := pv.Unseal(value)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", nil
		}
		return plain, nil
	}
}

func mapStringVars(vars map[string]string, fn func(name, value string) (string, error)) (map[string]string, error) {
	if len(vars) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(vars))
	for k, v := range vars {
		nv, err := fn(k, v)
		if err != nil {
			return nil, err
		}
		out[k] = nv
	}
	return out, nil
}

func cloneServers(in []ServerConfig) []ServerConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]ServerConfig, len(in))
	for i, s := range in {
		out[i] = s.Clone()
	}
	return out
}
