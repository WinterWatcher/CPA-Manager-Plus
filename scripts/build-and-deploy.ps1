# PowerShell script to build CPA-Manager-Plus Docker image locally and deploy to server
[CmdletBinding()]
param (
    [switch]$Deploy = $false,
    [string]$ServerHost = "111.229.196.126",
    [string]$ServerKey = ""
)

if ([string]::IsNullOrWhiteSpace($ServerKey)) {
    $PreferredKey = Join-Path $env:USERPROFILE ".ssh\bt.940817.xyz_id_ed25519"
    $DefaultKey = Join-Path $env:USERPROFILE ".ssh\id_ed25519_111_229_196_126"
    if (Test-Path $PreferredKey) {
        $ServerKey = $PreferredKey
    } elseif (Test-Path $DefaultKey) {
        $ServerKey = $DefaultKey
    } else {
        $ServerKey = "C:\Users\Administrator\.ssh\111.229.196.126_id_ed25519"
    }
}

$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path -Parent $PSScriptRoot

Write-Host "===> 1. Local Building CPA-Manager-Plus Docker image via local Docker Desktop..." -ForegroundColor Cyan

$Commit = (git -C $RepoRoot rev-parse --short HEAD).Trim()
$Version = (git -C $RepoRoot describe --tags --abbrev=0 --match "v*" 2>$null).Trim()
if ([string]::IsNullOrWhiteSpace($Version)) {
    $Version = "v1.14.14"
}
$Tag = "cpa-manager-plus:deploy-$Commit"

# Local Docker build
docker build `
    -f (Join-Path $RepoRoot "Dockerfile.manager-server") `
    --build-arg VERSION="$Version" `
    --build-arg SOURCE_COMMIT="$Commit" `
    -t $Tag `
    -t "cpa-manager-plus:latest" `
    $RepoRoot

if ($LASTEXITCODE -ne 0) {
    Write-Error "Local Docker build failed!"
    exit 1
}

Write-Host "===> Local Build Success: $Tag ($Version)" -ForegroundColor Green

if ($Deploy) {
    Write-Host "===> 2. Saving and deploying image to $ServerHost..." -ForegroundColor Cyan
    $LocalTar = Join-Path ([System.IO.Path]::GetTempPath()) "cpamp-$Commit.tar"
    $RemoteTar = "/tmp/cpamp-$Commit.tar"

    try {
        Write-Host "Saving local image $Tag to temp tar..." -ForegroundColor Cyan
        docker save $Tag -o $LocalTar
        if ($LASTEXITCODE -ne 0) {
            throw "docker save failed"
        }

        Write-Host "Transferring to $ServerHost via scp..." -ForegroundColor Cyan
        scp -i $ServerKey $LocalTar "root@${ServerHost}:${RemoteTar}"
        if ($LASTEXITCODE -ne 0) {
            throw "scp failed"
        }

        Write-Host "Loading image and updating container via compose..." -ForegroundColor Cyan
        $DeployImage = "cpa-manager-plus:controlplane-$Version-$Commit"
        $RemoteCmd = @"
set -euo pipefail
docker load -i "$RemoteTar"
rm -f "$RemoteTar"
docker tag "$Tag" "$DeployImage"
cp -a /opt/cpa-manager-plus/compose.yaml "/opt/cpa-manager-plus/compose.yaml.bak-`$(date +%Y%m%d%H%M%S)"
sed -i -E '\|/usr/local/bin/cpa-manager-plus:ro|d' /opt/cpa-manager-plus/compose.yaml
sed -i -E 's|image: cpa-manager-plus:.*|image: $DeployImage|' /opt/cpa-manager-plus/compose.yaml
cd /opt/cpa-manager-plus && docker compose up -d
for i in `$(seq 1 30); do
  if curl -fsS http://127.0.0.1:18317/health >/dev/null 2>&1; then
    echo "CPAMP_HEALTH_OK"
    break
  fi
  sleep 1
done
curl -fsS http://127.0.0.1:18317/health
echo ""
docker image prune -f >/dev/null 2>&1 || true
"@
        $RemoteCmdUnix = $RemoteCmd -replace "`r`n", "`n"
        $RemoteCmdUnix | ssh -i $ServerKey "root@${ServerHost}" "bash -s"
        if ($LASTEXITCODE -ne 0) {
            throw "remote deploy failed"
        }
    } finally {
        if (Test-Path $LocalTar) {
            Remove-Item $LocalTar -Force -ErrorAction SilentlyContinue
        }
    }
    Write-Host "===> CPA-Manager-Plus Deployment Completed Successfully!" -ForegroundColor Green
} else {
    Write-Host "Build complete. Pass -Deploy switch to automatically stream image to server and run." -ForegroundColor Yellow
}
