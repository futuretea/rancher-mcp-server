package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/futuretea/rancher-mcp-server/pkg/core/config"
	protocol "github.com/mark3labs/mcp-go/mcp"
	"github.com/rancher/norman/types"
)

func TestInitializeWithoutRancherDiscovery(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(upstream.Close)
	s, err := NewServer(Configuration{StaticConfig: &config.StaticConfig{RancherServerURL: upstream.URL, RancherToken: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	client := newServerInProcessClient(t, s)
	if _, err := client.ListTools(t.Context(), protocol.ListToolsRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("initialize and tools/list sent %d Rancher requests", got)
	}
}

func TestStaticRancherFailureAndRecovery(t *testing.T) {
	var online atomic.Bool
	var discoveries atomic.Int32
	upstream := switchableRancher(t, &online, &discoveries)
	s, err := NewServer(Configuration{StaticConfig: &config.StaticConfig{RancherServerURL: upstream.URL, RancherToken: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	client := newServerInProcessClient(t, s)
	call := func() *protocol.CallToolResult {
		t.Helper()
		result, err := client.CallTool(t.Context(), protocol.CallToolRequest{Params: protocol.CallToolParams{Name: "cluster_list"}})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := call()
	if !result.IsError || !strings.Contains(result.Content[0].(protocol.TextContent).Text, "503") {
		t.Fatalf("cluster_list should report the upstream 503: %+v", result)
	}
	health := s.GetHealthStatus()
	status := health.Capabilities["rancher"]
	if health.Status != "ok" || !status.Configured || status.Available || !strings.Contains(status.Reason, "503") || strings.Contains(status.Reason, "private backend diagnostic") {
		t.Fatalf("unexpected degraded health: %+v", health)
	}
	online.Store(true)
	for range 2 {
		result := call()
		if result.IsError || !strings.Contains(result.Content[0].(protocol.TextContent).Text, "recovered") {
			t.Fatalf("cluster_list after recovery: %+v", result)
		}
	}
	if !s.GetHealthStatus().Capabilities["rancher"].Available || discoveries.Load() != 1 {
		t.Fatal("expected one successful discovery shared by health and tool calls")
	}
	online.Store(false)
	if got := s.GetHealthStatus().Capabilities["rancher"]; got.Available || !strings.Contains(got.Reason, "503") {
		t.Fatalf("health after Rancher went offline: %+v", got)
	}
}

func switchableRancher(t *testing.T, online *atomic.Bool, discoveries *atomic.Int32) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			http.Error(w, "private backend diagnostic", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/v3":
			w.Header().Set("X-API-Schemas", "http://"+r.Host+"/v3/schemas")
		case "/v3/schemas":
			discoveries.Add(1)
			base := "http://" + r.Host
			_ = json.NewEncoder(w).Encode(types.SchemaCollection{Data: []types.Schema{{
				ID: "cluster", Links: map[string]string{"collection": base + "/v3/clusters"},
				CollectionMethods: []string{"GET"},
			}}})
		case "/v3/clusters":
			_, _ = w.Write([]byte(`{"data":[{"id":"c-local","name":"recovered"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

func TestHealthDuringPendingRancherDiscovery(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-time.After(10 * time.Second):
		}
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(func() { close(release) })

	s, err := NewServer(Configuration{StaticConfig: &config.StaticConfig{RancherServerURL: upstream.URL, RancherToken: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	health := make(chan HealthStatus, 1)
	go func() { health <- s.GetHealthStatus() }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("health did not start schema discovery")
	}
	client := newServerInProcessClient(t, s)
	if _, err := client.ListTools(t.Context(), protocol.ListToolsRequest{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.staticRancher.Resolve(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("concurrent resolver returned %v, want context.Canceled", err)
	}
	select {
	case h := <-health:
		if got := h.Capabilities["rancher"]; got.Available || got.Reason == "" {
			t.Fatalf("unexpected health while discovery is pending: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("health waited for the stalled upstream")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("concurrent requests started %d schema discoveries", got)
	}
}
