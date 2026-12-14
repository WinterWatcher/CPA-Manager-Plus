package agyproxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/config"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/managerconfig"
)

func TestParseHardeningAuditFromYAML(t *testing.T) {
	t.Run("fully hardened config passes all checks", func(t *testing.T) {
		rawYAML := `
port: 8090
routing:
  strategy: round-robin
plugins:
  enabled: true
  configs:
    cliproxy-antigravity:
      binary_path: /usr/local/bin/agy
      mode: acp
      acp_max_workers: 4
      dangerously_skip_permissions: false
      sandbox: true
      limits_refresh_interval: 15m
      enforce_limits: true
      auto_disable_tos: true
      model_api_max_retries: 0
`
		audit := ParseHardeningAuditFromYAML(rawYAML)
		if !audit.Available {
			t.Fatal("expected audit.Available = true")
		}
		if len(audit.Checks) != 8 {
			t.Fatalf("len(Checks) = %d, want 8", len(audit.Checks))
		}
		for _, chk := range audit.Checks {
			if !chk.Passed {
				t.Errorf("check %s unexpectedly failed: actual=%q expected=%q", chk.Key, chk.Actual, chk.Expected)
			}
		}
	})

	t.Run("weak config reports failing checks", func(t *testing.T) {
		rawYAML := `
routing:
  strategy: fill-first
plugins:
  configs:
    cliproxy-antigravity:
      binary_path: /root/.local/bin/custom-wrapper
      mode: cli
      dangerously_skip_permissions: true
      sandbox: false
      enforce_limits: false
      auto_disable_tos: false
      model_api_max_retries: 2
`
		audit := ParseHardeningAuditFromYAML(rawYAML)
		if !audit.Available {
			t.Fatal("expected audit.Available = true")
		}
		for _, chk := range audit.Checks {
			if chk.Passed {
				t.Errorf("expected check %s to fail on weak config", chk.Key)
			}
		}
	})
}

func TestListCandidateNodesExcludesXrayAndSecrets(t *testing.T) {
	dir := t.TempDir()
	muxPath := filepath.Join(dir, "config.json")
	subPath := filepath.Join(dir, "subscription.json")

	subPayload := map[string]any{
		"outbounds": []map[string]any{
			{
				"type":        "vless",
				"tag":         "SG-SGP-10.ALL.ALL.1X.WS § 270",
				"server":      "sg10.example.com",
				"server_port": 443,
				"uuid":        "secret-uuid-should-never-leak",
				"tls":         map[string]any{"enabled": true},
			},
			{
				"type":        "xray",
				"tag":         "US-XRAY-UNSUPPORTED",
				"server":      "xray.example.com",
				"server_port": 443,
				"uuid":        "xray-uuid",
			},
			{
				"type":        "vless",
				"tag":         "HK-HKG-01.ALL.ALL.1X.WS § 100",
				"server":      "hk01.example.com",
				"server_port": 443,
				"uuid":        "hk-uuid",
			},
			{
				"type":        "hysteria2",
				"tag":         "SG-SGP-10-ALT § 271",
				"server":      "sg10.example.com",
				"server_port": 8443,
				"password":    "secret-pass",
			},
		},
	}
	writeJSONTestFile(t, subPath, subPayload)
	writeJSONTestFile(t, muxPath, map[string]any{"inbounds": []any{}, "outbounds": []any{}, "route": map[string]any{"rules": []any{}}})

	svc := New(config.AgyProxyConfig{
		MuxConfigPath:    muxPath,
		MapFilePath:      filepath.Join(dir, "account-proxies.conf"),
		SubscriptionPath: subPath,
		StateFilePath:    filepath.Join(dir, "state.json"),
		PortStart:        2401,
		PortEnd:          2499,
	}, nil)

	resp, err := svc.ListCandidateNodes(context.Background(), true, true)
	if err != nil {
		t.Fatalf("ListCandidateNodes() error = %v", err)
	}
	if !resp.SubscriptionAvailable {
		t.Fatal("expected SubscriptionAvailable = true")
	}
	if resp.Total != 2 {
		t.Fatalf("Total = %d, want 2 (xray skipped + sg10 server deduped)", resp.Total)
	}

	rawResp, _ := json.Marshal(resp)
	if strings.Contains(string(rawResp), "secret-uuid-should-never-leak") || strings.Contains(string(rawResp), "secret-pass") || strings.Contains(string(rawResp), "US-XRAY-UNSUPPORTED") {
		t.Fatalf("response leaked secret or unsupported xray node: %s", rawResp)
	}

	var sawHKIncompatible bool
	for _, n := range resp.Items {
		if n.Country == "HK" && !n.GoogleCompatible {
			sawHKIncompatible = true
		}
	}
	if !sawHKIncompatible {
		t.Fatal("expected HK node to have GoogleCompatible = false")
	}
}

func TestBindUnbindProbeAndCollisionDetection(t *testing.T) {
	dir := t.TempDir()
	muxPath := filepath.Join(dir, "config.json")
	mapPath := filepath.Join(dir, "account-proxies.conf")
	subPath := filepath.Join(dir, "subscription.json")
	statePath := filepath.Join(dir, "state.json")

	subPayload := map[string]any{
		"outbounds": []map[string]any{
			{
				"type":        "vless",
				"tag":         "JP-TOK-05.ALL.ALL.1X.WS § 182",
				"server":      "jp05.example.com",
				"server_port": 443,
				"uuid":        "u-jp-05",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "jp05.example.com",
					"tls_tricks":  map[string]any{"padding_size": "50-200"},
				},
			},
			{
				"type":        "vless",
				"tag":         "SG-SGP-14.ALL.ALL.1X.WS § 224",
				"server":      "sg14.example.com",
				"server_port": 443,
				"uuid":        "u-sg-14",
			},
		},
	}
	writeJSONTestFile(t, subPath, subPayload)
	writeJSONTestFile(t, muxPath, map[string]any{
		"log":       map[string]any{"level": "warn", "timestamp": true},
		"inbounds":  []any{},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
		"route":     map[string]any{"rules": []any{}, "final": "direct"},
	})

	// Mock HTTP proxy servers returning distinct/colliding exit IPs depending on config.
	var mu sync.Mutex
	patchedFields := []map[string]any{}

	cpaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v0/management/auth-files":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"files":[
				{"id":"agy-alice.json","name":"agy-alice.json","provider":"agy","type":"agy","email":"alice@gmail.com","disabled":false,"status":"active","proxy_url":"http://127.0.0.1:2401"},
				{"id":"agy-bob.json","name":"agy-bob.json","provider":"agy","type":"agy","email":"bob@gmail.com","disabled":false,"status":"active","proxy_url":""},
				{"id":"codex-other.json","name":"codex-other.json","provider":"codex","email":"c@example.com","disabled":false}
			]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v0/management/config.yaml":
			_, _ = w.Write([]byte("routing:\n  strategy: round-robin\nplugins:\n  configs:\n    cliproxy-antigravity:\n      binary_path: /usr/local/bin/agy\n      mode: acp\n      sandbox: true\n      dangerously_skip_permissions: false\n      auto_disable_tos: true\n      enforce_limits: true\n      model_api_max_retries: 0\n"))
		case r.Method == http.MethodPatch && r.URL.Path == "/v0/management/auth-files/fields":
			body, _ := io.ReadAll(r.Body)
			var payload map[string]any
			_ = json.Unmarshal(body, &payload)
			mu.Lock()
			patchedFields = append(patchedFields, payload)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cpaServer.Close()

	// Spin up two mock local HTTP proxies simulating sing-box listeners.
	proxyA := startMockHTTPProxy(t, "18.142.120.224", http.StatusOK)
	defer proxyA.Close()
	proxyB := startMockHTTPProxy(t, "18.142.120.224", http.StatusOK) // intentional collision with proxyA
	defer proxyB.Close()

	portA := extractURLPort(t, proxyA.URL)
	portB := extractURLPort(t, proxyB.URL)
	minPort, maxPort := portA, portB
	if portB < minPort {
		minPort, maxPort = portB, portA
	}

	mgrCfg := managerconfig.New(config.Config{
		CPAUpstreamURL: cpaServer.URL,
		ManagementKey:  "test-mgmt-key",
	}, nil, nil)

	svc := New(config.AgyProxyConfig{
		MuxConfigPath:    muxPath,
		MapFilePath:      mapPath,
		SubscriptionPath: subPath,
		StateFilePath:    statePath,
		PortStart:        minPort,
		PortEnd:          maxPort,
	}, mgrCfg)
	svc.portWaitTimeout = 20 * time.Millisecond
	svc.reloadGraceDelay = 0
	svc.ipCheckURL = "http://ip-probe.test/ip"
	svc.googleCheckURL = "http://google-probe.test/health"

	ctx := context.Background()
	probeTrue := true
	syncTrue := true

	aliceBound, err := svc.BindAccount(ctx, "alice", model.AgyBindRequest{
		NodeTag:        "JP-TOK-05.ALL.ALL.1X.WS § 182",
		Port:           portA,
		ProbeAfterBind: &probeTrue,
		SyncAuthFile:   &syncTrue,
	})
	if err != nil {
		t.Fatalf("BindAccount(alice) error = %v", err)
	}
	if !aliceBound.Bound || aliceBound.Port != portA || aliceBound.ExitIP != "18.142.120.224" || aliceBound.Health != "healthy" {
		t.Fatalf("unexpected alice binding: %#v", aliceBound)
	}
	muxWritten, errReadMux := os.ReadFile(muxPath)
	if errReadMux != nil {
		t.Fatalf("read mux config: %v", errReadMux)
	}
	if strings.Contains(string(muxWritten), "tls_tricks") {
		t.Fatalf("expected non-standard tls_tricks to be stripped from mux config, got:\n%s", muxWritten)
	}

	// Bind bob to another port returning the SAME exit IP -> should report IP collision!
	bobBound, err := svc.BindAccount(ctx, "bob", model.AgyBindRequest{
		NodeTag:        "SG-SGP-14.ALL.ALL.1X.WS § 224",
		Port:           portB,
		ProbeAfterBind: &probeTrue,
		SyncAuthFile:   &syncTrue,
	})
	if err != nil {
		t.Fatalf("BindAccount(bob) error = %v", err)
	}
	if !bobBound.IPCollision || bobBound.Health != "degraded" || len(bobBound.CollisionWith) != 1 || bobBound.CollisionWith[0] != "alice" {
		t.Fatalf("expected IP collision with alice, got %#v", bobBound)
	}

	ov, err := svc.Overview(ctx)
	if err != nil {
		t.Fatalf("Overview() error = %v", err)
	}
	if ov.Summary.TotalAccounts != 2 || ov.Summary.CollisionCount != 2 || ov.Summary.UniqueExitIPs != 1 {
		t.Fatalf("unexpected summary: %#v", ov.Summary)
	}
	if !ov.Hardening.Available {
		t.Fatal("expected hardening audit available")
	}

	// Verify map file preserves spaces in node_tag.
	mapBytes, err := os.ReadFile(mapPath)
	if err != nil {
		t.Fatalf("read map file: %v", err)
	}
	if !strings.Contains(string(mapBytes), "alice http://127.0.0.1:"+strconv.Itoa(portA)+" 18.142.120.224 JP-TOK-05.ALL.ALL.1X.WS § 182") {
		t.Fatalf("unexpected map file contents:\n%s", mapBytes)
	}

	// Verify PATCH auth-files/fields called for alice and bob without touching disabled.
	mu.Lock()
	patchCount := len(patchedFields)
	mu.Unlock()
	if patchCount < 2 {
		t.Fatalf("expected >= 2 auth-files/fields patches, got %d", patchCount)
	}

	// Unbind bob and verify cleanup.
	if err := svc.UnbindAccount(ctx, "bob"); err != nil {
		t.Fatalf("UnbindAccount(bob) error = %v", err)
	}
	ovAfter, err := svc.Overview(ctx)
	if err != nil {
		t.Fatalf("Overview() after unbind error = %v", err)
	}
	if ovAfter.Summary.BoundAccounts != 1 || ovAfter.Summary.CollisionCount != 0 {
		t.Fatalf("unexpected summary after unbind: %#v", ovAfter.Summary)
	}
}

func startMockHTTPProxy(t *testing.T, exitIP string, googleStatus int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.RequestURI, "ip-probe.test") || strings.Contains(r.Host, "ip-probe.test") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(exitIP))
			return
		}
		if strings.Contains(r.RequestURI, "google-probe.test") || strings.Contains(r.Host, "google-probe.test") {
			w.WriteHeader(googleStatus)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
}

func extractURLPort(t *testing.T, rawURL string) int {
	t.Helper()
	parts := strings.Split(rawURL, ":")
	port, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		t.Fatalf("extract port from %q: %v", rawURL, err)
	}
	return port
}

func writeJSONTestFile(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
