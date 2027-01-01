// providers_actions.go 负责供应商连接测试、拉取端点模型列表与导入导出文件的异步执行。
package providers

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/llm"
	"plume/internal/core/llm/ops"
	"plume/internal/core/llm/transfer"
	"plume/internal/infra/locales"
)

type providerTestRun struct {
	seq       uint64
	cancel    context.CancelFunc
	startedAt time.Time
	target    string
}

type providerTestStore struct {
	nextSeq uint64
	runs    map[string]*providerTestRun
}

func providerTestKey(providerID, targetModelID string) string {
	if targetModelID == "" {
		return providerID
	}
	return providerID + "/" + targetModelID
}

// providerTestStoreFor 返回宿主共享的探测状态表，首次写入时在主线程惰性初始化。
func providerTestStoreFor(h *Host) *providerTestStore {
	if h == nil {
		return &providerTestStore{runs: map[string]*providerTestRun{}}
	}
	if h.activeTests == nil {
		h.activeTests = &providerTestStore{runs: map[string]*providerTestRun{}}
	}
	return h.activeTests
}

// providerTestStoreRead 只读返回宿主当前探测状态表，避免查询或取消路径产生额外分配。
func providerTestStoreRead(h *Host) *providerTestStore {
	if h == nil {
		return nil
	}
	return h.activeTests
}

func (a *view) testStore() *providerTestStore {
	if a.host == nil {
		a.host = &Host{}
	}
	return providerTestStoreFor(a.host)
}

func (a *view) activeTestRun(providerID, targetModelID string) *providerTestRun {
	s := providerTestStoreRead(a.host)
	if s == nil {
		return nil
	}
	return s.runs[providerTestKey(providerID, targetModelID)]
}

func (a *view) cancelProviderTest(providerID, targetModelID string) {
	key := providerTestKey(providerID, targetModelID)
	if s := providerTestStoreRead(a.host); s != nil {
		if run, exists := s.runs[key]; exists {
			delete(s.runs, key)
			if run.cancel != nil {
				run.cancel()
			}
		}
	}
	st := a.modelsState()
	if targetModelID == "" {
		delete(st.TestingProviders, providerID)
	} else {
		delete(st.TestingModels, key)
	}
	st.BumpPageRev()
}

// clearProviderTestResult 在连接参数变更、清密钥或删除/断开供应商时清理过时的测试状态，并取消进行中的旧探测。
func (a *view) clearProviderTestResult(providerID string) {
	a.cancelProviderTest(providerID, "")
	st := a.modelsState()
	delete(st.ProviderTestResults, providerID)
	prefix := providerID + "/"
	if s := providerTestStoreRead(a.host); s != nil {
		for key, run := range s.runs {
			if strings.HasPrefix(key, prefix) {
				delete(s.runs, key)
				if run.cancel != nil {
					run.cancel()
				}
			}
		}
	}
	for key := range st.TestingModels {
		if strings.HasPrefix(key, prefix) {
			delete(st.TestingModels, key)
		}
	}
	for key := range st.ModelTestResults {
		if strings.HasPrefix(key, prefix) {
			delete(st.ModelTestResults, key)
		}
	}
	st.BumpPageRev()
}

func probeTargetDisplayName(p llm.ProviderConfig, targetModelID string) string {
	if mod := ops.ResolveProviderProbeModel(p, targetModelID); mod != nil {
		if strings.TrimSpace(mod.Name) != "" {
			return strings.TrimSpace(mod.Name)
		}
		return mod.ModelID
	}
	if targetModelID != "" {
		return targetModelID
	}
	return "/v1/models"
}

func formatProviderTestToast(providerName, target string, res llm.ProviderTestResult) ui.Toast {
	label := strings.TrimSpace(res.Message)
	if label == "" {
		label = target
	}
	if label == "" {
		label = providerName
	}
	if res.OK {
		title := fmt.Sprintf("%s · %s", locales.ProviderTestPassed(), label)
		if res.LatencyMs > 0 {
			title = fmt.Sprintf("%s · %s (%dms)", locales.ProviderTestPassed(), label, res.LatencyMs)
		}
		return ui.Toast{Title: title, Type: "success"}
	}
	title := locales.ProviderTestFailed()
	if strings.TrimSpace(providerName) != "" {
		title = fmt.Sprintf("%s · %s", locales.ProviderTestFailed(), providerName)
	}
	return ui.Toast{Title: title, Description: res.Message, Type: "error"}
}

func (a *view) runProviderTest(providerID, targetModelID string) {
	if a.managedProviderBusy(providerID) {
		return
	}
	p := a.findDisplayProvider(providerID)
	if p == nil {
		return
	}
	st := a.modelsState()
	key := providerTestKey(providerID, targetModelID)
	if targetModelID == "" {
		if st.TestingProviders == nil {
			st.TestingProviders = map[string]bool{}
		}
		if st.TestingProviders[providerID] {
			return
		}
		st.TestingProviders[providerID] = true
	} else {
		if st.TestingModels == nil {
			st.TestingModels = map[string]bool{}
		}
		if st.TestingModels[key] {
			return
		}
		st.TestingModels[key] = true
	}

	snap := *p
	a.attachManagedTokenSource(&snap, snap.ManagedBy)
	client := a.app.ProviderHTTPClient
	if client == nil {
		client = llm.DefaultStreamHTTPClient
	}
	// 因为应用退出时会取消 LifeCtx，所以探测上下文优先派生自 LifeCtx 以自动中止未完成请求与计时协程。
	rt := a.app.RT
	parentCtx := rt.LifeContext()
	probeCtx, cancel := context.WithCancel(parentCtx)
	target := probeTargetDisplayName(snap, targetModelID)
	store := a.testStore()
	store.nextSeq++
	seq := store.nextSeq
	store.runs[key] = &providerTestRun{seq: seq, cancel: cancel, startedAt: time.Now(), target: target}
	st.BumpPageRev()

	run := func(async bool) {
		defer cancel()
		res := ops.TestProviderConnection(probeCtx, snap, targetModelID, client)
		finish := func() {
			cur := a.activeTestRun(providerID, targetModelID)
			if cur == nil || cur.seq != seq {
				// 已被用户取消或已被新一轮探测替换，直接丢弃旧回调。
				return
			}
			delete(store.runs, key)
			if snap.ManagedBy != "" {
				a.syncPluginProvidersFromRegistry()
			}
			if targetModelID == "" {
				delete(st.TestingProviders, providerID)
				if st.ProviderTestResults == nil {
					st.ProviderTestResults = map[string]llm.ProviderTestResult{}
				}
				st.ProviderTestResults[providerID] = res
			} else {
				delete(st.TestingModels, key)
				if st.ModelTestResults == nil {
					st.ModelTestResults = map[string]llm.ProviderTestResult{}
				}
				st.ModelTestResults[key] = res
			}
			a.app.PushToast(formatProviderTestToast(snap.Name, target, res))
			st.BumpPageRev()
		}
		if async {
			// 应用生命周期已取消时不再向 UI 派发退出态取消结果。
			if parentCtx.Err() != nil {
				return
			}
			rt.Dispatch(finish)
			return
		}
		finish()
	}
	if rt == nil || !rt.HasDispatch() {
		run(false)
		return
	}
	if !rt.TrySpawn(func() { run(true) }) {
		cancel()
		delete(store.runs, key)
		if targetModelID == "" {
			delete(st.TestingProviders, providerID)
		} else {
			delete(st.TestingModels, key)
		}
		st.BumpPageRev()
		return
	}
	tickSig := st.EnsureTestElapsedTick()
	rt.TrySpawn(func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-probeCtx.Done():
				return
			case <-ticker.C:
				rt.Dispatch(func() { tickSig.Set(tickSig.Peek() + 1) })
			}
		}
	})
}

func (a *view) runProviderFetchModels(providerID string) {
	p := a.findDisplayProvider(providerID)
	if p == nil || p.ManagedBy != "" {
		return
	}
	st := a.modelsState()
	rt := a.app.RT
	if rt == nil || !rt.HasDispatch() {
		if st.FetchingProviders[providerID] {
			delete(st.FetchingProviders, providerID)
			st.BumpPageRev()
		}
		return
	}
	if st.FetchingProviders == nil {
		st.FetchingProviders = map[string]bool{}
	}
	if st.FetchingProviders[providerID] {
		return
	}
	st.FetchingProviders[providerID] = true
	st.FetchError = ""
	st.BumpPageRev()
	snap, client := *p, a.app.ProviderHTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	parentCtx := rt.LifeContext()
	if !rt.TrySpawn(func() {
		res := ops.FetchProviderModels(parentCtx, snap, client)
		if parentCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			delete(st.FetchingProviders, providerID)
			if !res.OK {
				if st.SelectedID == providerID {
					st.FetchError = res.Error
				}
				st.BumpPageRev()
				return
			}
			if a.app.Settings.IsOpen() && a.app.Settings.Section() == statenav.SecModels && st.SelectedID == providerID {
				st.OpenFetchModal(providerID, res.Models)
			}
			st.BumpPageRev()
		})
	}) {
		delete(st.FetchingProviders, providerID)
		st.BumpPageRev()
	}
}

func (a *view) exportProvidersFile() {
	rt := a.app.RT
	if rt == nil || !rt.HasDispatch() || a.app.Host.SaveFileDialog == nil || len(a.app.Providers) == 0 {
		return
	}
	body, containsSecrets, err := transfer.SerializeProviderBundle(a.app.Providers)
	if err != nil {
		a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	saveFn := a.app.Host.SaveFileDialog
	parentCtx := rt.LifeContext()
	count := len(a.app.Providers)
	rt.TrySpawn(func() {
		path, err := saveFn(mygo.SaveDialogOptions{
			Title: locales.ProviderTransferExportTitle(),
			// 文件夹里按眼睛排序的名字，所以用本地时间。
			DefaultPath: "plume-providers-" + time.Now().Format("20060102-1504") + ".json",
			Filters:     []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
		})
		if err != nil || path == "" || parentCtx.Err() != nil {
			return
		}
		writeErr := transfer.WriteProviderBundle(path, body)
		if parentCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			if writeErr != nil {
				a.app.PushToast(ui.Toast{Title: writeErr.Error(), Type: "error"})
				return
			}
			if containsSecrets {
				a.app.PushToast(ui.Toast{Title: locales.ProviderTransferExportedWithKeys(count), Type: "warning"})
				return
			}
			a.app.PushToast(ui.Toast{Title: locales.ProviderTransferExported(count), Type: "success"})
		})
	})
}

func (a *view) openProviderImportPicker() {
	rt := a.app.RT
	if rt == nil || !rt.HasDispatch() || a.app.Host.OpenFileDialog == nil {
		return
	}
	openFn := a.app.Host.OpenFileDialog
	parentCtx := rt.LifeContext()
	existing := append([]llm.ProviderConfig(nil), a.app.Providers...)
	rt.TrySpawn(func() {
		paths, err := openFn(mygo.OpenDialogOptions{
			Title:   locales.ProviderTransferImportTitle(),
			Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
		})
		if err != nil || len(paths) == 0 || parentCtx.Err() != nil {
			return
		}
		raw, readErr := os.ReadFile(paths[0])
		if parentCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			if readErr != nil {
				a.app.PushToast(ui.Toast{Title: readErr.Error(), Type: "error"})
				return
			}
			preview := transfer.PreviewProviderImport(string(raw), existing)
			if !preview.OK {
				a.app.PushToast(ui.Toast{Title: ProviderImportProblemText(preview.Problem), Type: "error"})
				return
			}
			if a.app.Settings.IsOpen() && a.app.Settings.Section() == statenav.SecModels {
				a.modelsState().OpenImportModal(preview)
			}
		})
	})
}

func (a *view) confirmProviderImport(chosen []llm.ProviderConfig) {
	if len(chosen) == 0 {
		return
	}
	providers := transfer.ApplyProviderImport(a.app.Providers, chosen)
	if err := a.persistProviders(providers); err != nil {
		a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.app.Providers = providers
	a.rebuildModels()
	st := a.modelsState()
	st.SetImportModal(nil)
	if cur := a.findDisplayProvider(st.SelectedID); cur != nil {
		st.SyncEditorDraft(cur)
	} else if len(a.app.Providers) > 0 {
		a.selectSettingsProvider(a.app.Providers[0].ID)
	}
	st.BumpPageRev()
	a.app.PushToast(ui.Toast{Title: locales.ProviderTransferImported(len(chosen)), Type: "success"})
}

// providerImportProblemText 把导入预览的问题类别翻成给人看的话（对齐 Electron PROBLEM_MESSAGE）。
func ProviderImportProblemText(problem string) string {
	switch problem {
	case "not-json":
		return locales.ProviderTransferErrorNotJson()
	case "too-new":
		return locales.ProviderTransferErrorTooNew()
	case "no-providers":
		return locales.ProviderTransferErrorNoProviders()
	default:
		return locales.ProviderTransferErrorNotBundle()
	}
}
