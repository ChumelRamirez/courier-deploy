# Deploy Courier to a local kind cluster from Windows PowerShell.
#
#   .\scripts\kind-up.ps1                    # pull published images from ghcr.io
#   .\scripts\kind-up.ps1 -Source local      # build from ..\courier-<service> checkouts
#   .\scripts\kind-up.ps1 -Cluster dev       # use your existing "dev" cluster
param(
  [string]$Cluster = "courier",
  [ValidateSet("ghcr", "local")][string]$Source = "ghcr",
  [string]$Release = "courier"
)
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")

$Registry = "ghcr.io/chumelramirez"
$Services = "user", "chat", "notifications", "gateway", "web"

function Invoke-Native { & $args[0] $args[1..($args.Count - 1)]; if ($LASTEXITCODE) { throw "$($args -join ' ') failed" } }

if (-not ((kind get clusters) -contains $Cluster)) {
  Write-Host "==> creating kind cluster $Cluster (web on http://localhost:3000, API on :8080)"
  Invoke-Native kind create cluster --name $Cluster --config kind-config.yaml
}

foreach ($svc in $Services) {
  $img = "$Registry/courier-$svc"
  if ($Source -eq "local") {
    Write-Host "==> building $svc from ..\courier-$svc"
    Invoke-Native docker build -q -t "${img}:dev" "..\courier-$svc"
  } else {
    Write-Host "==> pulling $svc"
    Invoke-Native docker pull -q "${img}:latest"
    Invoke-Native docker tag "${img}:latest" "${img}:dev"
  }
  Invoke-Native kind load docker-image --name $Cluster "${img}:dev"
}

# Reuse the existing JWT secret on upgrades so tokens stay valid.
$secret = ""
$encoded = kubectl --context "kind-$Cluster" get secret "$Release-secrets" -o jsonpath='{.data.JWT_SECRET}' 2>$null
if ($LASTEXITCODE -eq 0 -and $encoded) { $secret = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded)) }
if (-not $secret) { $secret = -join ((1..32) | ForEach-Object { '{0:x2}' -f (Get-Random -Maximum 256) }) }

Write-Host "==> helm upgrade --install $Release"
Invoke-Native helm upgrade --install $Release charts/courier `
  --kube-context "kind-$Cluster" `
  -f charts/courier/values-kind.yaml `
  --set jwtSecret=$secret `
  --set-string podRestartToken=$([DateTimeOffset]::Now.ToUnixTimeSeconds()) `
  --wait --timeout 5m

kubectl --context "kind-$Cluster" get pods -l app.kubernetes.io/instance=$Release
Write-Host ""
Write-Host "Courier is up. If this cluster was created from kind-config.yaml, open http://localhost:3000"
Write-Host "Otherwise: kubectl port-forward svc/$Release-web 3000:8080"
