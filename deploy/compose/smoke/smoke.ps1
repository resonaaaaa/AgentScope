param(
  [switch]$WithObservability,
  [switch]$FullDemo
)

$ErrorActionPreference = "Stop"

$envFile = Join-Path $PSScriptRoot "..\.env"
if (-not (Test-Path $envFile)) {
  Write-Error "Missing deploy/compose/.env. Run deploy/compose/smoke/init-env.ps1 first."
}

$vars = @{}
Get-Content $envFile | ForEach-Object {
  if ($_ -match '^([^#=\s]+)=(.*)$') {
    $vars[$Matches[1]] = $Matches[2]
  }
}

$base = "http://127.0.0.1:$($vars['CONSOLE_PORT'])"
$grafanaBase = "http://127.0.0.1:$($vars['GRAFANA_PORT'])"
$ownerHeaders = @{ Authorization = "Bearer $($vars['OWNER_TOKEN_A'])" }
$adminHeaders = @{ Authorization = "Bearer $($vars['OPERATOR_ADMIN_TOKEN'])" }
$obsHeaders = @{ Authorization = "Bearer $($vars['OPERATOR_OBS_TOKEN'])" }

Write-Output "[1/8] Checking /health/live and /health/ready via Nginx Console proxy..."
if ((Invoke-WebRequest -Uri "$base/health/live" -UseBasicParsing).StatusCode -ne 200) { throw "Live probe failed" }
if ((Invoke-WebRequest -Uri "$base/health/ready" -UseBasicParsing).StatusCode -ne 200) { throw "Ready probe failed" }

Write-Output "[2/8] Verifying two registered active workers and admin permission isolation..."
$summary = Invoke-RestMethod -Uri "$base/v1/admin/worker-summary" -Headers $adminHeaders
if ($summary.active -lt 2) { throw "Expected at least 2 active workers, got $($summary.active)" }
Write-Output "Workers total=$($summary.total) active=$($summary.active)"

# Verify observability-only operator cannot read worker-summary (403)
try {
  Invoke-WebRequest -Uri "$base/v1/admin/worker-summary" -Headers $obsHeaders -UseBasicParsing | Out-Null
  throw "Expected 403 for observability-only operator on worker-summary"
} catch {
  if ($_.Exception.Response.StatusCode.value__ -ne 403) { throw }
}

Write-Output "[3/8] Creating Echo task and verifying SSE streaming & Last-Event-ID resume through Nginx..."
$echoBody = '{"agent_type":"echo","agent_version":"1","schema_version":"1","input":{"topic":"compose-smoke"},"config":{"delay_ms":800,"checkpoint":true}}'
$task = Invoke-RestMethod -Uri "$base/v1/tasks" -Method Post -Headers $ownerHeaders -ContentType "application/json" -Body $echoBody
$taskId = $task.task_id

for ($i = 0; $i -lt 30; $i++) {
  $state = Invoke-RestMethod -Uri "$base/v1/tasks/$taskId" -Headers $ownerHeaders
  if ($state.status -in @("succeeded", "failed", "cancelled")) { break }
  Start-Sleep -Seconds 1
}
if ($state.status -ne "succeeded") { throw "Echo smoke task did not succeed: $($state.status)" }

# Verify SSE replay via Last-Event-ID=1 through Nginx returns remaining events cleanly
$sseHeaders = @{ Authorization = "Bearer $($vars['OWNER_TOKEN_A'])"; Accept = "text/event-stream"; "Last-Event-ID" = "1" }
$sseResp = Invoke-WebRequest -Uri "$base/v1/tasks/$taskId/events/stream" -Headers $sseHeaders -UseBasicParsing -TimeoutSec 15
if ($sseResp.StatusCode -ne 200 -or $sseResp.Content -notmatch "event: TaskSucceeded") {
  throw "SSE stream replay via Nginx did not deliver TaskSucceeded"
}

Write-Output "[4/8] Verifying Execution Explorer projection & trace ID..."
$exec = Invoke-RestMethod -Uri "$base/v1/tasks/$taskId/execution" -Headers $ownerHeaders
if ($exec.attempts.Count -lt 1) { throw "No attempts found in execution summary" }
$attemptId = $exec.attempts[0].attempt_id
$attemptTraceId = $exec.attempts[0].trace_id
$runSummary = Invoke-RestMethod -Uri "$base/v1/tasks/$taskId/attempts/$attemptId/run" -Headers $ownerHeaders
if ($runSummary.recording_state -ne "complete") { throw "Expected recording_state=complete, got $($runSummary.recording_state)" }
Write-Output "Echo task=$taskId attempt=$attemptId recording=$($runSummary.recording_state) trace_id=$attemptTraceId"

Write-Output "[5/8] Verifying Observability health and snapshot..."
$obsHealth = Invoke-RestMethod -Uri "$base/v1/admin/observability/health" -Headers $obsHeaders
$obsSnap = Invoke-RestMethod -Uri "$base/v1/admin/observability/snapshot" -Headers $obsHeaders
Write-Output "MySQL=$($obsHealth.components.mysql.status) Dispatcher=$($obsHealth.dispatcher.status) Metrics=$($obsHealth.components.metrics.status) OutboxUndelivered=$($obsSnap.outbox.undelivered_total)"

if ($WithObservability) {
  Write-Output "[6/8] Verifying Collector -> Prometheus metrics & non-empty throughput/success rate..."
  Start-Sleep -Seconds 8
  $taskMetrics = Invoke-RestMethod -Uri "$base/v1/admin/observability/metrics?group=tasks&window=15m" -Headers $obsHeaders
  $tp = $taskMetrics.series | Where-Object { $_.name -eq "tasks.throughput" }
  $sr = $taskMetrics.series | Where-Object { $_.name -eq "tasks.success_rate" }
  Write-Output "Prometheus tasks.throughput=$($tp.status) tasks.success_rate=$($sr.status)"
  if ($tp.status -ne "ok" -or $sr.status -ne "ok") {
    throw "Expected ok status for tasks.throughput and tasks.success_rate after completed task"
  }

  Write-Output "[7/8] Verifying Grafana provisioned datasources, dashboard, and Tempo trace retrieval..."
  $grafAuth = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes("$($vars['GRAFANA_ADMIN_USER']):$($vars['GRAFANA_ADMIN_PASSWORD'])"))
  $grafHeaders = @{ Authorization = "Basic $grafAuth" }
  $ds = Invoke-RestMethod -Uri "$grafanaBase/api/datasources" -Headers $grafHeaders
  $dsUids = $ds | ForEach-Object { $_.uid }
  if (-not ($dsUids -contains "agentscope-prometheus") -or -not ($dsUids -contains "agentscope-tempo")) {
    throw "Provisioned Grafana datasources missing: $($dsUids -join ',')"
  }
  $dash = Invoke-RestMethod -Uri "$grafanaBase/api/dashboards/uid/agentscope-overview" -Headers $grafHeaders
  if (-not $dash.dashboard.title) { throw "Provisioned Grafana dashboard not loaded" }
  if ($attemptTraceId) {
    $tempoFound = $false
    for ($t = 0; $t -lt 10; $t++) {
      try {
        $tr = Invoke-RestMethod -Uri "$grafanaBase/api/datasources/proxy/uid/agentscope-tempo/api/traces/$attemptTraceId" -Headers $grafHeaders
        if ($tr) { $tempoFound = $true; break }
      } catch {
        Start-Sleep -Seconds 2
      }
    }
    if (-not $tempoFound) { throw "Trace $attemptTraceId not found in Tempo via Grafana proxy" }
    Write-Output "Verified real trace $attemptTraceId in Tempo via Grafana."
  }
} else {
  Write-Output "[6-7/8] Skipped Prometheus/Grafana/Tempo checks (pass -WithObservability to verify full stack)."
}

if ($FullDemo) {
  Write-Output "[8/8] Verifying Research Agent takeover across Worker A & B (compose.full-demo.yaml)..."
  $resBody = '{"agent_type":"research","agent_version":"1","schema_version":"1","input":{"topic":"agentscope","question":"How does AgentScope handle recovery?"},"config":{"delay_ms":25000}}'
  $rtask = Invoke-RestMethod -Uri "$base/v1/tasks" -Method Post -Headers $ownerHeaders -ContentType "application/json" -Body $resBody
  $rid = $rtask.task_id

  # Wait until Checkpoint 1 is persisted on first worker, then kill that exact worker container to force lease loss & takeover.
  $ownerWorker = ""
  for ($i = 0; $i -lt 30; $i++) {
    $cps = Invoke-RestMethod -Uri "$base/v1/tasks/$rid/checkpoints" -Headers $ownerHeaders
    if ($cps.checkpoints.Count -ge 1) {
      $ex = Invoke-RestMethod -Uri "$base/v1/tasks/$rid/execution" -Headers $ownerHeaders
      $ownerWorker = $ex.attempts[0].worker_id
      break
    }
    Start-Sleep -Seconds 1
  }
  if (-not $ownerWorker) { throw "Research task did not persist checkpoint in time (verify DEEPSEEK_API_KEY and compose.full-demo.yaml)" }
  Write-Output "Checkpoint persisted by $ownerWorker; killing container $ownerWorker to trigger takeover..."
  docker compose -f (Join-Path $PSScriptRoot "..\compose.yaml") -f (Join-Path $PSScriptRoot "..\compose.full-demo.yaml") kill $ownerWorker | Out-Null

  for ($i = 0; $i -lt 60; $i++) {
    $rstate = Invoke-RestMethod -Uri "$base/v1/tasks/$rid" -Headers $ownerHeaders
    if ($rstate.status -in @("succeeded", "failed", "cancelled")) { break }
    Start-Sleep -Seconds 1
  }
  if ($rstate.status -ne "succeeded") { throw "Research takeover task did not succeed: $($rstate.status)" }
  $rexec = Invoke-RestMethod -Uri "$base/v1/tasks/$rid/execution" -Headers $ownerHeaders
  if ($rexec.attempts.Count -lt 2) { throw "Expected >= 2 attempts after worker kill takeover, got $($rexec.attempts.Count)" }
  Write-Output "Research takeover succeeded: task=$rid attempts=$($rexec.attempts.Count) resumed_at=$($rexec.attempts[1].resumed_at)"
} else {
  Write-Output "[8/8] Skipped Research Agent takeover check (pass -FullDemo with compose.full-demo.yaml to verify)."
}

Write-Output "All selected smoke checks passed."
