param(
  [string]$EnvFile = (Join-Path $PSScriptRoot "..\.env"),
  [ValidateRange(1,65535)][int]$ConsolePort = 8088,
  [ValidateRange(1,65535)][int]$GrafanaPort = 3000
)
$ErrorActionPreference = "Stop"

function New-HexToken([int]$Bytes = 24) {
  $buf = New-Object byte[] $Bytes
  $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
  try { $rng.GetBytes($buf) } finally { $rng.Dispose() }
  return -join ($buf | ForEach-Object { $_.ToString("x2") })
}

$target = $EnvFile
if (Test-Path $target) {
  Write-Error "deploy/compose/.env already exists. Remove it explicitly before regenerating."
}

$content = @"
AGENTSCOPE_DEPLOYMENT_ENV=compose-demo
CONSOLE_PORT=$ConsolePort
GRAFANA_PORT=$GrafanaPort

MYSQL_ROOT_PASSWORD=$(New-HexToken 16)
MYSQL_MIGRATOR_PASSWORD=$(New-HexToken 16)
MYSQL_RUNTIME_PASSWORD=$(New-HexToken 16)
MYSQL_WORKER_PASSWORD=$(New-HexToken 16)
MYSQL_REC_READ_PASSWORD=$(New-HexToken 16)

OWNER_TOKEN_A=$(New-HexToken 24)
OWNER_TOKEN_B=$(New-HexToken 24)
WORKER_TOKEN_A=$(New-HexToken 24)
WORKER_TOKEN_B=$(New-HexToken 24)
OPERATOR_OBS_TOKEN=$(New-HexToken 24)
OPERATOR_ADMIN_TOKEN=$(New-HexToken 24)

AGENTSCOPE_EXECUTION_PREVIEW_ENABLED=false

GRAFANA_ADMIN_USER=admin
GRAFANA_ADMIN_PASSWORD=$(New-HexToken 12)

# Optional for Full Demo Mode (compose.full-demo.yaml): passed to Worker A/B only
DEEPSEEK_API_KEY=
DEEPSEEK_BASE_URL=
RESEARCH_MODEL=deepseek-chat

VITE_TRACE_VIEWER_URL_TEMPLATE=http://127.0.0.1:$GrafanaPort/explore?orgId=1&left=%7B%22datasource%22:%22agentscope-tempo%22,%22queries%22:%5B%7B%22query%22:%22{trace_id}%22,%22queryType%22:%22traceql%22%7D%5D%7D
"@

$content | Out-File -LiteralPath $target -Encoding ascii -NoClobber
Write-Output "Generated isolated demo credentials (not logged)."
