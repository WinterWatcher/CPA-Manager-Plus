package agyproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
)

var agyDirectDefaultTargetHosts = []string{
	"agy-sync.local",
	"daily-cloudcode-pa.googleapis.com",
	"daily-cloudcode-pa.sandbox.googleapis.com",
	"cloudcode-pa.googleapis.com",
	"generativelanguage.googleapis.com",
	"aiplatform.googleapis.com",
	"aicode.googleapis.com",
	"businessaicode.googleapis.com",
	"clientaicode.googleapis.com",
	"oauth2.googleapis.com",
	"openidconnect.googleapis.com",
	"www.googleapis.com",
	"cloud.googleapis.com",
	"storage.googleapis.com",
	"play.googleapis.com",
	"feedback-pa.googleapis.com",
	"firebaselogging-pa.googleapis.com",
}

// DirectStatus fetches zero-proxy client gateway pool status from CPA and inspects local CA cert availability.
func (s *Service) DirectStatus(ctx context.Context, cpaUpstreamURL string) (model.AgyDirectStatusResponse, error) {
	caPath := strings.TrimSpace(s.cfg.DirectCACertPath)
	caAvailable := false
	if caPath != "" {
		if st, err := os.Stat(caPath); err == nil && !st.IsDir() && st.Size() > 0 {
			caAvailable = true
		}
	}

	res := model.AgyDirectStatusResponse{
		Enabled:          true,
		ServerHost:       strings.TrimSpace(s.cfg.DirectServerHost),
		ServerPort:       443,
		SyncDomain:       strings.TrimSpace(s.cfg.DirectSyncDomain),
		CACertAvailable:  caAvailable,
		GatewayReachable: false,
		TargetHosts:      append([]string(nil), agyDirectDefaultTargetHosts...),
		CheckedAt:        time.Now().UTC().Format(time.RFC3339),
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cpaUpstreamURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8090"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/agy-sync/health", nil)
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		res.Error = fmt.Sprintf("cpa agy-sync/health returned %d", resp.StatusCode)
		return res, nil
	}

	var health struct {
		Status string                    `json:"status"`
		Pool   model.AgyDirectPoolSummary `json:"pool"`
	}
	if err := json.Unmarshal(body, &health); err != nil {
		res.Error = err.Error()
		return res, nil
	}

	res.GatewayReachable = true
	res.Pool = &health.Pool
	return res, nil
}

// DirectCACert reads the configured private root CA certificate bytes for client download.
func (s *Service) DirectCACert(_ context.Context) ([]byte, error) {
	caPath := strings.TrimSpace(s.cfg.DirectCACertPath)
	if caPath == "" {
		return nil, fmt.Errorf("agy direct CA cert path is not configured")
	}
	data, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("read CA cert %s: %w", caPath, err)
	}
	return data, nil
}

// DirectClientBundle builds a client onboarding bundle without exposing any upstream account credentials.
func (s *Service) DirectClientBundle(ctx context.Context, cpaUpstreamURL string) (model.AgyDirectClientBundle, error) {
	status, err := s.DirectStatus(ctx, cpaUpstreamURL)
	if err != nil {
		return model.AgyDirectClientBundle{}, err
	}
	caPEM := ""
	if raw, errCA := s.DirectCACert(ctx); errCA == nil {
		caPEM = string(raw)
	}
	return model.AgyDirectClientBundle{
		ServerHost:  status.ServerHost,
		ServerPort:  status.ServerPort,
		SyncDomain:  status.SyncDomain,
		SyncPath:    "/agy-sync/login",
		CAPEM:       caPEM,
		TargetHosts: status.TargetHosts,
		Pool:        status.Pool,
	}, nil
}

func callAgyDirectControl(ctx context.Context, cpaUpstreamURL, path string, payload any) (model.AgyDirectControlResponse, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cpaUpstreamURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8090"
	}
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return model.AgyDirectControlResponse{}, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, bodyReader)
	if err != nil {
		return model.AgyDirectControlResponse{}, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return model.AgyDirectControlResponse{}, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return model.AgyDirectControlResponse{}, fmt.Errorf("cpa %s returned %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out model.AgyDirectControlResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return model.AgyDirectControlResponse{}, err
	}
	return out, nil
}

// DirectReloadSlots triggers an immediate rescan of server AGY slot credentials in CLIProxyAPI.
func (s *Service) DirectReloadSlots(ctx context.Context, cpaUpstreamURL string) (model.AgyDirectControlResponse, error) {
	return callAgyDirectControl(ctx, cpaUpstreamURL, "/agy-sync/slots/reload", nil)
}

// DirectResetCooldown clears cooldown timers for all slots or a specific slot alias.
func (s *Service) DirectResetCooldown(ctx context.Context, cpaUpstreamURL, slot string) (model.AgyDirectControlResponse, error) {
	return callAgyDirectControl(ctx, cpaUpstreamURL, "/agy-sync/slots/reset-cooldown", map[string]string{"slot": strings.TrimSpace(slot)})
}

// DirectBootstrapScript generates a self-contained Windows PowerShell onboarding script without embedding any SK secret.
func (s *Service) DirectBootstrapScript(ctx context.Context, cpaUpstreamURL string) ([]byte, error) {
	status, err := s.DirectStatus(ctx, cpaUpstreamURL)
	if err != nil {
		return nil, err
	}
	caPEM := ""
	if raw, errCA := s.DirectCACert(ctx); errCA == nil {
		caPEM = strings.TrimSpace(string(raw))
	}
	host := status.ServerHost
	if host == "" {
		host = "111.229.196.126"
	}
	port := status.ServerPort
	if port <= 0 {
		port = 443
	}
	domain := status.SyncDomain
	if domain == "" {
		domain = "agy-sync.local"
	}
	var hostsList strings.Builder
	for _, h := range status.TargetHosts {
		if h == "" || h == domain {
			continue
		}
		hostsList.WriteString(fmt.Sprintf("    %q,\n", h))
	}

	script := fmt.Sprintf(`param(
    [Parameter(Mandatory = $true)]
    [string]$SK,
    [string]$ServerHost = %q,
    [int]$ServerPort = %d,
    [string]$SyncDomain = %q,
    [switch]$ApplyHosts
)

$ErrorActionPreference = "Stop"
$SyncDir = Join-Path $env:USERPROFILE ".agy-server-sync"
if (-not (Test-Path $SyncDir)) {
    New-Item -ItemType Directory -Path $SyncDir -Force | Out-Null
}

# 1. Save client config
$cfg = @{
    enabled            = $true
    serverHost         = $ServerHost
    serverPort         = $ServerPort
    syncDomain         = $SyncDomain
    sk                 = $SK.Trim()
    autoManageLoopback = $true
    autoSyncCredential = $true
    showBadge          = $true
} | ConvertTo-Json -Depth 4
[System.IO.File]::WriteAllText((Join-Path $SyncDir "app-sync.json"), $cfg, (New-Object System.Text.UTF8Encoding($false)))

# 2. Save & trust private root CA
$caPem = @'
%s
'@
if (-not [string]::IsNullOrWhiteSpace($caPem)) {
    $caPath = Join-Path $SyncDir "ca.crt"
    [System.IO.File]::WriteAllText($caPath, ($caPem.Trim() + [Environment]::NewLine), (New-Object System.Text.UTF8Encoding($false)))
    certutil -user -addstore Root $caPath | Out-Null
    [Environment]::SetEnvironmentVariable("NODE_EXTRA_CA_CERTS", $caPath, "User")
    $env:NODE_EXTRA_CA_CERTS = $caPath
    Write-Host "[OK] Installed AGY-Private-Root-CA and set NODE_EXTRA_CA_CERTS"
}

# 3. Optionally write hosts file
if ($ApplyHosts) {
    $hostsPath = "$env:SystemRoot\System32\drivers\etc\hosts"
    $markerStart = "# >>> ANTIGRAVITY SERVER DIRECT START >>>"
    $markerEnd = "# <<< ANTIGRAVITY SERVER DIRECT END <<<"
    $domains = @(
%s    )
    $existing = if (Test-Path $hostsPath) { Get-Content $hostsPath -Encoding UTF8 } else { @() }
    $cleaned = New-Object System.Collections.Generic.List[string]
    $skip = $false
    foreach ($line in $existing) {
        if ($line.Trim() -eq $markerStart) { $skip = $true; continue }
        if ($line.Trim() -eq $markerEnd) { $skip = $false; continue }
        if (-not $skip) { $cleaned.Add($line) }
    }
    $cleaned.Add($markerStart)
    $cleaned.Add("$ServerHost $SyncDomain")
    foreach ($d in $domains) { $cleaned.Add("127.0.0.1 $d") }
    $cleaned.Add($markerEnd)
    [System.IO.File]::WriteAllLines($hostsPath, $cleaned, (New-Object System.Text.UTF8Encoding($false)))
    ipconfig /flushdns | Out-Null
    Write-Host "[OK] Applied direct hosts routing -> $ServerHost"
}

# 4. Run full local setup if present
$setupScript = Join-Path $SyncDir "setup-direct.ps1"
if (Test-Path $setupScript) {
    & $setupScript -ServerHost $ServerHost -ServerPort $ServerPort -SyncDomain $SyncDomain -SK $SK.Trim()
}
Write-Host "[DONE] AGY client onboarding config written to $SyncDir"
`, host, port, domain, caPEM, hostsList.String())
	return []byte(script), nil
}
