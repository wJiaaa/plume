// endpoints.go 实现按需跨平台零 cgo 进程树监听端口发现的共享编排逻辑：
// 单轮 OS 快照共享、子孙 PID 集匹配每任务最多 16 端点、优先对齐输出 URL 或 700ms HEAD 探测，OS 失败回落日志 URL。
package bgjobs

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"
)

const (
	MaxEndpointsPerJob = 16
	httpProbeTimeout   = 700 * time.Millisecond
)

// ServiceEndpoint 表示一个后台任务进程树监听中的本机 TCP/HTTP 端口。
type ServiceEndpoint struct {
	Host   string
	Port   int
	URL    string
	IsHTTP bool
}

type tcpListener struct {
	PID  int
	Host string
	Port int
}

// DiscoverEndpoints 对一组运行中后台任务执行单轮按需监听端口发现（零 cgo，仅在任务面板或环境卡片打开时调用）。
func DiscoverEndpoints(ctx context.Context, jobs []JobSnapshot) map[string][]ServiceEndpoint {
	out := make(map[string][]ServiceEndpoint, len(jobs))
	var active []JobSnapshot
	for _, j := range jobs {
		if j.FinishedAt == nil && j.PID > 0 {
			active = append(active, j)
		}
	}
	if len(active) == 0 {
		return out
	}

	parentMap, listeners, osErr := snapshotOSListeners(ctx)
	childrenMap := map[int][]int{}
	if osErr == nil {
		for pid, ppid := range parentMap {
			childrenMap[ppid] = append(childrenMap[ppid], pid)
		}
	}

	for _, job := range active {
		advByPort := map[int]AdvertisedURL{}
		for _, a := range job.Advertised {
			if _, exists := advByPort[a.Port]; !exists {
				advByPort[a.Port] = a
			}
		}
		seen := map[string]bool{}
		var eps []ServiceEndpoint

		if osErr == nil {
			desc := collectDescendants(job.PID, childrenMap)
			for _, l := range listeners {
				if !desc[l.PID] || l.Port <= 0 {
					continue
				}
				host := normalizeLocalHost(l.Host)
				key := fmt.Sprintf("%s:%d", host, l.Port)
				if seen[key] {
					continue
				}
				seen[key] = true
				ep := ServiceEndpoint{Host: host, Port: l.Port}
				if adv, ok := advByPort[l.Port]; ok {
					ep.URL = adv.URL
					ep.IsHTTP = true
				} else if probeLocalHTTP(ctx, host, l.Port) {
					ep.URL = fmt.Sprintf("http://%s:%d/", host, l.Port)
					ep.IsHTTP = true
				}
				eps = append(eps, ep)
				if len(eps) >= MaxEndpointsPerJob {
					break
				}
			}
		}

		// OS 采集失败或日志另行声明了端口时补齐日志中的本机服务 URL。
		if osErr != nil || len(eps) == 0 {
			for _, adv := range job.Advertised {
				host := normalizeLocalHost(adv.Host)
				key := fmt.Sprintf("%s:%d", host, adv.Port)
				if seen[key] {
					continue
				}
				seen[key] = true
				eps = append(eps, ServiceEndpoint{
					Host:   host,
					Port:   adv.Port,
					URL:    adv.URL,
					IsHTTP: true,
				})
				if len(eps) >= MaxEndpointsPerJob {
					break
				}
			}
		}

		sort.Slice(eps, func(i, j int) bool { return eps[i].Port < eps[j].Port })
		if len(eps) > 0 {
			out[job.ID] = eps
		}
	}
	return out
}

func collectDescendants(rootPID int, children map[int][]int) map[int]bool {
	res := map[int]bool{rootPID: true}
	queue := []int{rootPID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if !res[ch] {
				res[ch] = true
				queue = append(queue, ch)
			}
		}
	}
	return res
}

func probeLocalHTTP(ctx context.Context, host string, port int) bool {
	pctx, cancel := context.WithTimeout(ctx, httpProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodHead, fmt.Sprintf("http://%s:%d/", host, port), nil)
	if err != nil {
		return false
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close() // HEAD 探测体关闭错误无害。
	return resp.StatusCode > 0
}
