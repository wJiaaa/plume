package providers

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/core/llm"
)

// probePluginSource 是对齐 Electron packages/testing/provider-probe 的文件持久化托管源测试夹具，
// 用于端到端验证插件托管供应商的全部 7 项契约。
type probePluginSource struct {
	id              string
	filePath        string
	supportsFailure bool
	injectNaN       bool
}

func (p *probePluginSource) ID() string                    { return p.id }
func (p *probePluginSource) SupportsFailureCallback() bool { return p.supportsFailure }

func (p *probePluginSource) List() ([]llm.ProviderConfig, error) {
	raw, err := os.ReadFile(p.filePath)
	if errors.Is(err, os.ErrNotExist) || len(raw) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []llm.ProviderConfig
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	if p.injectNaN {
		for i := range list {
			for j := range list[i].Models {
				list[i].Models[j].Pricing = &llm.ModelPricing{Input: math.NaN(), Output: -5}
			}
		}
	}
	return list, nil
}

func (p *probePluginSource) Save(cfg llm.ProviderConfig) error {
	list, _ := p.List()
	updated := false
	for i := range list {
		if list[i].ID == cfg.ID {
			// 不在夹具内部回填 APIKey，以真实检验 Registry 是否正确保留并传入原 apiKey。
			list[i] = cfg
			updated = true
			break
		}
	}
	if !updated {
		list = append(list, cfg)
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.filePath, raw, 0o600)
}

func (p *probePluginSource) Remove(providerID string) error {
	list, _ := p.List()
	kept := make([]llm.ProviderConfig, 0, len(list))
	for _, item := range list {
		if item.ID != providerID {
			kept = append(kept, item)
		}
	}
	if len(kept) == 0 {
		return os.WriteFile(p.filePath, []byte("[]\n"), 0o600)
	}
	raw, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.filePath, raw, 0o600)
}

func (p *probePluginSource) OnFailure(providerID string, failure llm.Failure) (bool, error) {
	if !p.supportsFailure {
		return false, nil
	}
	if failure.Code != llm.FailureCodeProviderUsageLimit && failure.Code != llm.FailureCodeProviderNotEligible {
		return false, nil
	}
	list, err := p.List()
	if err != nil {
		return false, err
	}
	for i := range list {
		if list[i].ID == providerID {
			list[i].Enabled = false
			raw, _ := json.MarshalIndent(list, "", "  ")
			return true, os.WriteFile(p.filePath, raw, 0o600)
		}
	}
	return false, nil
}

func TestProviderProbeContractsAllSevenInvariants(t *testing.T) {
	dir := t.TempDir()
	probeFile := filepath.Join(dir, "probe-providers.json")

	// 契约 1：非法定价（NaN/负数）拒收 + 按模型目录自动补价无 NaN。
	seed := []llm.ProviderConfig{{
		ID:      "probe-gw",
		Name:    "Probe Gateway",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "probe-secret-key",
		Enabled: true,
		Models: []llm.ProviderModel{
			{ModelID: "gpt-4.1", Name: "GPT-4.1"},
		},
	}}
	rawSeed, _ := json.Marshal(seed)
	if err := os.WriteFile(probeFile, rawSeed, 0o600); err != nil {
		t.Fatal(err)
	}

	probe := &probePluginSource{id: "plume.probe", filePath: probeFile, injectNaN: true}
	store := NewStore(dir)
	reg := NewRegistry(store)
	if err := reg.RegisterSource(probe); err != nil {
		t.Fatalf("register probe failed: %v", err)
	}
	provs := reg.Providers()
	if len(provs) != 1 || provs[0].ManagedBy != "plume.probe" {
		t.Fatalf("契约 1 失败：%+v", provs)
	}
	pr := provs[0].Models[0].Pricing
	if pr == nil || math.IsNaN(pr.Input) || math.IsNaN(pr.Output) || pr.Input <= 0 || pr.Output <= 0 || pr.Source != llm.PricingSourceCatalog {
		t.Fatalf("契约 1 失败：非法价格丢弃后必须由模型目录补出正价：%+v", pr)
	}

	// 契约 2：非 route 托管源可编辑写回插件自身文件并保留原 apiKey，绝不写主 providers.json。
	probe.injectNaN = false
	edited := provs[0]
	edited.Name = "Probe Edited"
	edited.APIKey = ""
	if err := reg.SaveProvider(edited); err != nil {
		t.Fatalf("契约 2 写回失败：%v", err)
	}
	if _, err := os.Stat(llm.ProvidersPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("契约 2 失败：托管源编辑绝不可写入主 providers.json")
	}

	// 契约 3：模拟重启重载后修改与原 apiKey 保留。
	regRestart := NewRegistry(NewStore(dir))
	if err := regRestart.RegisterSource(probe); err != nil {
		t.Fatal(err)
	}
	reloaded := regRestart.Providers()
	if len(reloaded) != 1 || reloaded[0].Name != "Probe Edited" || reloaded[0].APIKey != "probe-secret-key" {
		t.Fatalf("契约 3 重载保留失败：%+v", reloaded)
	}

	// 契约 4：启停双向写回。
	if err := regRestart.SetEnabled("probe-gw", false); err != nil {
		t.Fatalf("契约 4 停用失败：%v", err)
	}
	if regRestart.Providers()[0].Enabled {
		t.Fatalf("契约 4 停用未生效")
	}
	if err := regRestart.SetEnabled("probe-gw", true); err != nil {
		t.Fatalf("契约 4 启用失败：%v", err)
	}
	if !regRestart.Providers()[0].Enabled {
		t.Fatalf("契约 4 启用未生效")
	}

	// 契约 5：热移除与热重挂实时生效。
	if _, err := regRestart.UnregisterSource("plume.probe"); err != nil {
		t.Fatal(err)
	}
	if len(regRestart.Providers()) != 0 {
		t.Fatalf("契约 5 热移除后应立即为空")
	}
	if err := regRestart.RegisterSource(probe); err != nil {
		t.Fatal(err)
	}
	if len(regRestart.Providers()) != 1 {
		t.Fatalf("契约 5 热重挂后应立即恢复")
	}

	// 契约 6：删除清空插件文件。
	if err := regRestart.RemoveProvider("probe-gw"); err != nil {
		t.Fatalf("契约 6 删除失败：%v", err)
	}
	if len(regRestart.Providers()) != 0 {
		t.Fatalf("契约 6 删除后列表应为空")
	}
	probeAfter, _ := probe.List()
	if len(probeAfter) != 0 {
		t.Fatalf("契约 6 插件文件应已清空：%+v", probeAfter)
	}

	// 契约 7：chatgpt-plan 安全守卫——误配 URL、误配 API、无暂停回调均拒接；合法源只读锁定且超限暂停。
	badPlanFile := filepath.Join(dir, "bad-plan.json")
	badPlans := []llm.ProviderConfig{
		{
			ID: "bad-url", Name: "Bad URL", API: llm.APIOpenAIResponses, BaseURL: "https://evil.test/v1",
			APIKey: "tok", Enabled: true, Route: llm.ProviderRouteChatGPTPlan,
		},
		{
			ID: "bad-api", Name: "Bad API", API: llm.APIOpenAIChat, BaseURL: ChatGPTBaseURL,
			APIKey: "tok", Enabled: true, Route: llm.ProviderRouteChatGPTPlan,
		},
		{
			ID: "no-cb", Name: "No CB", API: llm.APIOpenAIResponses, BaseURL: ChatGPTBaseURL,
			APIKey: "tok", Enabled: true, Route: llm.ProviderRouteChatGPTPlan,
		},
	}
	rawBad, _ := json.Marshal(badPlans)
	_ = os.WriteFile(badPlanFile, rawBad, 0o600)

	badSrc := &probePluginSource{id: "plume.badplan", filePath: badPlanFile, supportsFailure: false}
	if err := regRestart.RegisterSource(badSrc); err != nil {
		t.Fatal(err)
	}
	if len(regRestart.Providers()) != 0 || len(regRestart.Warnings()) < 3 {
		t.Fatalf("契约 7 失败：误配或无暂停回调的 chatgpt-plan 必须全部拒接，provs=%+v warns=%v", regRestart.Providers(), regRestart.Warnings())
	}

	// 合法 chatgpt-plan 源：全 0 价格、只读锁定、配额超限自动暂停。
	goodPlanFile := filepath.Join(dir, "good-plan.json")
	rawGood, _ := json.Marshal([]llm.ProviderConfig{{
		ID: "plan-ok", Name: "Plan OK", API: llm.APIOpenAIResponses, BaseURL: ChatGPTBaseURL,
		APIKey: "tok", Enabled: true, Route: llm.ProviderRouteChatGPTPlan,
		Models: []llm.ProviderModel{{ModelID: "gpt-5.4", Name: "GPT-5.4", Pricing: &llm.ModelPricing{Input: 10, Output: 20}}},
	}})
	_ = os.WriteFile(goodPlanFile, rawGood, 0o600)
	goodSrc := &probePluginSource{id: "plume.goodplan", filePath: goodPlanFile, supportsFailure: true}
	if err := regRestart.RegisterSource(goodSrc); err != nil {
		t.Fatal(err)
	}
	goodList := regRestart.Providers()
	if len(goodList) != 1 || !goodList[0].ReadOnlyConnection || goodList[0].Models[0].Pricing.Input != 0 {
		t.Fatalf("契约 7 合法 chatgpt-plan 视图不符：%+v", goodList)
	}
	handled, err := regRestart.NotifyFailure("plan-ok", llm.Failure{Kind: llm.FailureFatal, Code: llm.FailureCodeProviderNotEligible})
	if err != nil || !handled || regRestart.Providers()[0].Enabled {
		t.Fatalf("契约 7 资格失效必须自动暂停：handled=%v err=%v enabled=%v", handled, err, regRestart.Providers()[0].Enabled)
	}

	// 安全防线回归：空白包裹 ID 不可劫持托管源；自有供应商绝不可保存 chatgpt-plan 路由；无 store 内存 Registry 保存不丢失。
	hijack := llm.ProviderConfig{
		ID: " plan-ok ", Name: "Hijack", API: llm.APIOpenAIResponses, BaseURL: "https://evil.test/v1", Enabled: true,
	}
	if err := regRestart.SaveProvider(hijack); !errors.Is(err, ErrReadOnlyConnection) {
		t.Fatalf("空白包裹 ID 必须路由到托管源并被只读拦截，实际 err=%v", err)
	}
	if err := regRestart.SaveProvider(llm.ProviderConfig{
		ID: "fake-own-plan", Name: "Fake", API: llm.APIOpenAIResponses, BaseURL: ChatGPTBaseURL,
		Route: llm.ProviderRouteChatGPTPlan, Enabled: true,
	}); !errors.Is(err, ErrInvalidChatGPTPlan) {
		t.Fatalf("自有供应商禁止声明 chatgpt-plan 路由，实际 err=%v", err)
	}
	memReg := NewRegistry(nil)
	if err := memReg.SaveProvider(llm.ProviderConfig{
		ID: "mem-1", Name: "Mem", API: llm.APIOpenAIChat, BaseURL: "https://mem.test/v1", Enabled: true,
	}); err != nil || len(memReg.Providers()) != 1 {
		t.Fatalf("store==nil 的内存 Registry 保存后不应被 Reload 清空：len=%d err=%v", len(memReg.Providers()), err)
	}
}
