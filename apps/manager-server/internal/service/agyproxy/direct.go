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

// DirectIssueLaunchTicket requests a short-lived one-time agy-direct:// URI from CLIProxyAPI.
func (s *Service) DirectIssueLaunchTicket(ctx context.Context, cpaUpstreamURL, slot, clientName string) (model.AgyDirectLaunchTicketResponse, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cpaUpstreamURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8090"
	}
	host := strings.TrimSpace(s.cfg.DirectServerHost)
	port := 443
	domain := strings.TrimSpace(s.cfg.DirectSyncDomain)
	if domain == "" {
		domain = "agy-sync.local"
	}
	payload := map[string]any{
		"slot":        strings.TrimSpace(slot),
		"client":      strings.TrimSpace(clientName),
		"server_host": host,
		"server_port": port,
		"sync_domain": domain,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return model.AgyDirectLaunchTicketResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/agy-sync/launch-ticket", bytes.NewReader(raw))
	if err != nil {
		return model.AgyDirectLaunchTicketResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return model.AgyDirectLaunchTicketResponse{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return model.AgyDirectLaunchTicketResponse{}, fmt.Errorf("cpa /agy-sync/launch-ticket returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out model.AgyDirectLaunchTicketResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return model.AgyDirectLaunchTicketResponse{}, err
	}
	out.ServerHost = host
	out.ServerPort = port
	out.SyncDomain = domain
	return out, nil
}

// DirectLauncherScript generates a per-user (no-admin) Windows protocol handler installer for agy-direct://.
func (s *Service) DirectLauncherScript(ctx context.Context, cpaUpstreamURL string) ([]byte, error) {
	status, err := s.DirectStatus(ctx, cpaUpstreamURL)
	if err != nil {
		return nil, err
	}
	caPEM := ""
	if raw, errCA := s.DirectCACert(ctx); errCA == nil {
		caPEM = strings.TrimSpace(string(raw))
	}
	host := strings.TrimSpace(status.ServerHost)
	port := status.ServerPort
	if port <= 0 {
		port = 443
	}
	domain := strings.TrimSpace(status.SyncDomain)
	if domain == "" {
		domain = "agy-sync.local"
	}

	script := fmt.Sprintf(`$ErrorActionPreference = "Stop"
$SyncDir = Join-Path $env:USERPROFILE ".agy-server-sync"
if (-not (Test-Path $SyncDir)) {
    New-Item -ItemType Directory -Path $SyncDir -Force | Out-Null
}

# 1. Install private Root CA in CurrentUser store (no admin required)
$caPem = @'
%s
'@
$caPath = Join-Path $SyncDir "ca.crt"
if (-not [string]::IsNullOrWhiteSpace($caPem)) {
    [System.IO.File]::WriteAllText($caPath, ($caPem.Trim() + [Environment]::NewLine), (New-Object System.Text.UTF8Encoding($false)))
    certutil -user -addstore Root $caPath | Out-Null
    [Environment]::SetEnvironmentVariable("NODE_EXTRA_CA_CERTS", $caPath, "User")
    $env:NODE_EXTRA_CA_CERTS = $caPath
    # SSL_CERT_FILE would replace the system trust store for Go/OpenSSL/Python
    # and break unrelated HTTPS clients. The CA is already in CurrentUser\Root.
    Write-Host "[OK] Installed private Root CA to CurrentUser\Root"
}

# 2. Write zero-dependency agy-direct:// protocol handler (Node.js)
$launcherJs = @'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { Agent as HttpsAgent, request as httpsRequest } from "node:https";
import { spawn, spawnSync } from "node:child_process";
import { homedir } from "node:os";
import { join } from "node:path";

const DEFAULT_HOST = %q;
const DEFAULT_PORT = %d;
const DEFAULT_DOMAIN = %q;
const SYNC_DIR = join(homedir(), ".agy-server-sync");
const CA_FILE = join(SYNC_DIR, "ca.crt");
const APP_SYNC_FILE = join(SYNC_DIR, "app-sync.json");

function readJson(p) {
  try { return existsSync(p) ? JSON.parse(readFileSync(p, "utf8").replace(/^\uFEFF/, "")) : null; } catch { return null; }
}

function exchangeTicket({ host, port, domain, ticket }) {
  const ca = existsSync(CA_FILE) ? readFileSync(CA_FILE) : undefined;
  const body = JSON.stringify({ ticket });
  return new Promise((resolve, reject) => {
    const req = httpsRequest({
      host, port, path: "/agy-sync/exchange-ticket", method: "POST",
      servername: domain,
      ...(ca ? { ca } : {}),
      agent: new HttpsAgent({ keepAlive: false }),
      headers: {
        Host: domain,
        "Content-Type": "application/json",
        "Content-Length": Buffer.byteLength(body),
      },
      timeout: 15000,
    }, (res) => {
      const chunks = [];
      res.on("data", (c) => chunks.push(c));
      res.on("end", () => {
        const raw = Buffer.concat(chunks).toString("utf8");
        try {
          const parsed = JSON.parse(raw);
          if (res.statusCode >= 200 && res.statusCode < 300) return resolve(parsed);
          return reject(new Error(parsed.error || "HTTP " + res.statusCode));
        } catch {
          return reject(new Error("HTTP " + res.statusCode + ": " + raw.slice(0, 200)));
        }
      });
    });
    req.on("timeout", () => req.destroy(new Error("exchange-ticket timeout")));
    req.on("error", reject);
    req.write(body);
    req.end();
  });
}

function writeCliCredential(vp) {
  if (!vp || !vp.access_token) return;
  const cliDir = join(homedir(), ".gemini", "antigravity-cli");
  const tokPath = join(cliDir, "antigravity-oauth-token");
  const backupPath = join(SYNC_DIR, "backup-agy-cli-token.json");
  mkdirSync(cliDir, { recursive: true });
  if (existsSync(tokPath) && !existsSync(backupPath)) {
    const old = readFileSync(tokPath, "utf8");
    if (!old.includes("srv_managed_")) writeFileSync(backupPath, old, "utf8");
  }
  const expirySec = Number(vp.expiry_date_seconds || Math.floor(Date.now() / 1000) + 86400 * 30);
  const payload = {
    token: {
      access_token: vp.access_token,
      token_type: vp.token_type || "Bearer",
      refresh_token: vp.refresh_token,
      expiry: new Date(expirySec * 1000).toISOString().replace(/\.\d{3}Z$/, "Z"),
    },
    auth_method: "consumer",
    id_token: vp.id_token || "",
  };
  writeFileSync(tokPath, JSON.stringify(payload), "utf8");
}

function readText(p) {
  try { return existsSync(p) ? readFileSync(p, "utf8").trim() : ""; } catch { return ""; }
}

function findKitRoot() {
  const candidates = [
    process.env.AGY_KIT_ROOT || "",
    readText(join(SYNC_DIR, "kit-root.txt")),
    join(homedir(), "文档", "OpenCodeProjects", "服务器", "Antigravity-jailbreak"),
    "C:\\Software\\无限N代反重力破甲",
  ].filter(Boolean);
  for (const dir of candidates) {
    if (existsSync(join(dir, "bin", "agarmor.mjs")) && existsSync(join(dir, "agarmor.config.json"))) {
      return dir;
    }
  }
  return "";
}

function updateAgarmorConfig({ host, port, domain, sk, slot, kitRoot }) {
  const candidates = [
    ...(kitRoot ? [join(kitRoot, "agarmor.config.json")] : []),
    join(homedir(), "文档", "OpenCodeProjects", "服务器", "Antigravity-jailbreak", "agarmor.config.json"),
    "C:\\Software\\无限N代反重力破甲\\agarmor.config.json",
  ];
  for (const cfgPath of candidates) {
    if (!existsSync(cfgPath)) continue;
    const cfg = readJson(cfgPath);
    if (!cfg || typeof cfg !== "object") continue;
    cfg.divert = cfg.divert || {};
    cfg.divert.serverDirect = {
      ...(cfg.divert.serverDirect || {}),
      enabled: true,
      serverHost: host,
      serverPort: port,
      syncDomain: domain,
      sk,
      caCertPath: CA_FILE,
      replaceAuth: true,
      pinnedSlot: slot || "",
    };
    writeFileSync(cfgPath, JSON.stringify(cfg, null, 2), "utf8");
  }
}

function syncDesktop(vp, kitRoot) {
  const profilePath = join(SYNC_DIR, "virtual-profile.json");
  writeFileSync(profilePath, JSON.stringify(vp || {}, null, 2), "utf8");
  const syncPs1 = join(SYNC_DIR, "sync-app-auth.ps1");
  if (existsSync(syncPs1)) {
    const r = spawnSync("powershell.exe", ["-NoProfile", "-ExecutionPolicy", "Bypass", "-File", syncPs1, "-Action", "Sync"], {
      encoding: "utf8", timeout: 30000, windowsHide: true,
    });
    if (r.status !== 0) throw new Error("sync-app-auth failed: " + (r.stderr || r.stdout || r.status));
  } else {
    writeCliCredential(vp);
  }
  const syncIde = kitRoot ? join(kitRoot, "scripts", "agy-sync-ide.mjs") : "";
  if (syncIde && existsSync(syncIde)) {
    const r = spawnSync(process.execPath, [syncIde, profilePath], {
      encoding: "utf8", timeout: 30000, windowsHide: true,
    });
    if (r.status !== 0) throw new Error("agy-sync-ide failed: " + (r.stderr || r.stdout || r.status));
  }
}

function ensureTunnel(kitRoot) {
  if (!kitRoot) return;
  const tunnel = join(kitRoot, "scripts", "agy-tunnel.cjs");
  if (!existsSync(tunnel)) return;
  const pidPath = join(SYNC_DIR, "tunnel.pid");
  const pid = Number(readText(pidPath));
  if (pid) { try { process.kill(pid, 0); return; } catch {} }
  spawn(process.execPath, [tunnel, "--kit=" + kitRoot], {
    detached: true, stdio: "ignore", windowsHide: true, cwd: kitRoot,
  }).unref();
}

function wait(ms) { return new Promise((r) => setTimeout(r, ms)); }

function clientEnv() {
  const env = { ...process.env };
  // Electron's child processes inherit this flag from an Electron-hosted shell;
  // it turns Antigravity.exe into a headless Node process that exits at once.
  delete env.ELECTRON_RUN_AS_NODE;
  return env;
}

function launchClient(clientName) {
  const localApp = process.env.LOCALAPPDATA || "";
  if (clientName === "ide") {
    const candidates = [
      join(localApp, "Programs", "Antigravity IDE", "Antigravity IDE.exe"),
      join(localApp, "Programs", "Antigravity IDE", "Antigravity.exe"),
      join(localApp, "Programs", "antigravity-ide", "Antigravity IDE.exe"),
      join(localApp, "Programs", "antigravity-ide", "Antigravity.exe"),
    ];
    const target = candidates.find((p) => existsSync(p)) || "";
    if (target) spawn(target, [], { detached: true, stdio: "ignore", env: clientEnv() }).unref();
    return target;
  }
  if (clientName === "cli") {
    spawn("powershell.exe", ["-NoExit", "-Command", "agy"], { detached: true, stdio: "ignore", env: clientEnv() }).unref();
    return "agy";
  }
  const appExe = join(localApp, "Programs", "antigravity", "Antigravity.exe");
  if (existsSync(appExe)) spawn(appExe, ["--remote-debugging-port=0"], { detached: true, stdio: "ignore", env: clientEnv() }).unref();
  return appExe;
}

async function main() {
  const rawUri = process.argv[2] || "";
  if (!rawUri.startsWith("agy-direct://")) {
    throw new Error("Expected agy-direct:// URI");
  }
  const u = new URL(rawUri);
  const host = (u.searchParams.get("server") || DEFAULT_HOST).trim();
  const port = Number(u.searchParams.get("port") || DEFAULT_PORT);
  const domain = (u.searchParams.get("domain") || DEFAULT_DOMAIN).trim();
  const ticket = (u.searchParams.get("ticket") || "").trim();
  const clientName = (u.searchParams.get("client") || "app").trim().toLowerCase();
  if (!host || !ticket) throw new Error("Missing server or ticket");

  const data = await exchangeTicket({ host, port, domain, ticket });
  mkdirSync(SYNC_DIR, { recursive: true });
  const kitRoot = findKitRoot();
  if (kitRoot) writeFileSync(join(SYNC_DIR, "kit-root.txt"), kitRoot, "utf8");
  const prev = readJson(APP_SYNC_FILE) || {};
  // Use server pool auto-routing ("") unless the launch ticket explicitly
  // specifies a dedicated slot.
  const rawSlot = String(data.slot || "").trim().toLowerCase();
  const pinnedSlot = rawSlot === "auto" ? "" : rawSlot;
  writeFileSync(APP_SYNC_FILE, JSON.stringify({
    ...prev,
    enabled: true,
    serverHost: host,
    serverPort: port,
    syncDomain: domain,
    sk: data.sk,
    pinnedSlot,
    kitRoot,
    // The 443/47800 supervisor owns the listeners; do not let the Electron
    // hook start a second, direct-to-server tunnel that bypasses 47800.
    autoManageLoopback: false,
    autoSyncCredential: true,
    showBadge: true,
  }, null, 2), "utf8");

  writeCliCredential(data.virtual_profile);
  updateAgarmorConfig({ host, port, domain, sk: data.sk, slot: pinnedSlot, kitRoot });
  syncDesktop(data.virtual_profile, kitRoot);
  ensureTunnel(kitRoot);
  await wait(1200);
  const launched = launchClient(data.client || clientName);
  const logLine = "[" + new Date().toISOString() + "] OK slot=" + pinnedSlot + " client=" + (data.client || clientName) + " launched=" + launched + "\n";
  writeFileSync(join(SYNC_DIR, "launcher.log"), logLine, { flag: "a" });
}

main().catch((err) => {
  try {
    mkdirSync(SYNC_DIR, { recursive: true });
    writeFileSync(join(SYNC_DIR, "launcher.log"), "[" + new Date().toISOString() + "] ERR " + (err?.stack || err?.message || err) + "\n", { flag: "a" });
  } catch {}
  process.exit(1);
});
'@
$launcherPath = Join-Path $SyncDir "agy-direct-launcher.mjs"
[System.IO.File]::WriteAllText($launcherPath, $launcherJs, (New-Object System.Text.UTF8Encoding($false)))

# 3. Write cmd shim and register HKCU agy-direct:// protocol (no admin needed)
$nodeCmd = (Get-Command node -ErrorAction Stop).Source
$cmdPath = Join-Path $SyncDir "agy-direct-launcher.cmd"
$cmdBody = '@echo off' + [Environment]::NewLine + '"' + $nodeCmd + '" "' + $launcherPath + '" "%%~1"' + [Environment]::NewLine
[System.IO.File]::WriteAllText($cmdPath, $cmdBody, (New-Object System.Text.ASCIIEncoding))

$protoRoot = "HKCU:\Software\Classes\agy-direct"
New-Item -Path "$protoRoot\shell\open\command" -Force | Out-Null
Set-ItemProperty -Path $protoRoot -Name "(default)" -Value "URL:AGY Direct Launcher Protocol"
Set-ItemProperty -Path $protoRoot -Name "URL Protocol" -Value ""
Set-ItemProperty -Path "$protoRoot\shell\open\command" -Name "(default)" -Value ('"' + $cmdPath + '" "%%1"')

Write-Host "[OK] Registered agy-direct:// protocol handler -> $cmdPath"
Write-Host "[DONE] Now click '打开 Antigravity' on CPAMP to launch with zero proxy."
`, caPEM, host, port, domain)
	utf8BOM := []byte{0xEF, 0xBB, 0xBF}
	return append(utf8BOM, []byte(script)...), nil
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
	utf8BOM := []byte{0xEF, 0xBB, 0xBF}
	return append(utf8BOM, []byte(script)...), nil
}
