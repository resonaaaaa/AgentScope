param(
  [switch]$WithObservability,
  [switch]$FullDemo,
  [string]$EnvFile = (Join-Path $PSScriptRoot "..\.env"),
  [string]$ProjectName = "agentscope-demo"
)

$ErrorActionPreference = "Stop"

$envFile = (Resolve-Path -LiteralPath $EnvFile).Path

$vars = @{}
Get-Content -LiteralPath $envFile | ForEach-Object {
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
for ($i = 0; $i -lt 30; $i++) {
  $summary = Invoke-RestMethod -Uri "$base/v1/admin/worker-summary" -Headers $adminHeaders
  if ($summary.active -ge 2) { break }
  Start-Sleep -Seconds 1
}
if ($summary.active -lt 2) { throw "Expected at least 2 active workers, got $($summary.active)" }
Write-Output "Workers total=$($summary.total) active=$($summary.active)"

# Verify observability-only operator cannot read worker-summary (403)
try {
  Invoke-WebRequest -Uri "$base/v1/admin/worker-summary" -Headers $obsHeaders -UseBasicParsing | Out-Null
  throw "Expected 403 for observability-only operator on worker-summary"
} catch {
  if ($_.Exception.Response.StatusCode.value__ -ne 403) { throw }
}

if ($WithObservability) {
  # Ensure the first terminal event has a baseline for increase().
  for ($i = 0; $i -lt 45; $i++) {
    $health = Invoke-RestMethod "$base/v1/admin/observability/health" -Headers $obsHeaders
    if ($health.components.metrics.status -eq "healthy") { break }
    Start-Sleep -Seconds 2
  }
  if ($i -eq 45) { throw "Metrics not ready: $($health.components.metrics.reason_code)" }
}
Write-Output "[3/8] Creating Echo task and verifying both SSE cursors through Nginx..."
$echoBody = '{"agent_type":"echo","agent_version":"1","schema_version":"1","input":{"topic":"compose-smoke"},"config":{"delay_ms":800,"checkpoint":true}}'
$task = Invoke-RestMethod -Uri "$base/v1/tasks" -Method Post -Headers $ownerHeaders -ContentType "application/json" -Body $echoBody
$taskId = $task.task_id

for ($i = 0; $i -lt 30; $i++) {
  $state = Invoke-RestMethod -Uri "$base/v1/tasks/$taskId" -Headers $ownerHeaders
  if ($state.status -in @("succeeded", "failed", "cancelled")) { break }
  Start-Sleep -Seconds 1
}
if ($state.status -ne "succeeded") { throw "Echo smoke task did not succeed: $($state.status)" }

$history = (Invoke-RestMethod "$base/v1/tasks/$taskId/events?limit=100" -Headers $ownerHeaders).events
if ($history.Count -lt 2 -or $history[0].sequence -ne 1 -or $history[-1].event_type -ne "TaskSucceeded") {
  throw "Incomplete persisted Echo history"
}
foreach ($mode in @("header", "after")) {
  $uri = "$base/v1/tasks/$taskId/events/stream"
  $headers = @{ Authorization = $ownerHeaders.Authorization; Accept = "text/event-stream" }
  if ($mode -eq "header") { $headers["Last-Event-ID"] = "1" } else { $uri += "?after=1" }
  $body = (Invoke-WebRequest -Uri $uri -Headers $headers -UseBasicParsing -TimeoutSec 15).Content
  if ($body -is [byte[]]) { $body = [Text.Encoding]::UTF8.GetString($body) }
  $frames = [regex]::Matches($body, '(?m)^id: (\d+)\r?\nevent: (\w+)\r?\ndata: (.+)$')
  if ($frames.Count -ne ($history.Count - 1)) { throw "$mode replay count mismatch" }
  for ($j = 0; $j -lt $frames.Count; $j++) {
    $frame = $frames[$j].Groups
    $event = $frame[3].Value | ConvertFrom-Json
    $expected = $history[$j + 1]
    if ([long]$frame[1].Value -ne ($j + 2) -or $event.sequence -ne ($j + 2) -or
        $event.task_id -ne $taskId -or $event.event_id -ne $expected.event_id -or
        $frame[2].Value -ne $expected.event_type -or $event.event_type -ne $expected.event_type) {
      throw "$mode replay mismatch at frame $j"
    }
  }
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
  for ($i = 0; $i -lt 15; $i++) {
    Start-Sleep -Seconds 3
    $taskMetrics = Invoke-RestMethod "$base/v1/admin/observability/metrics?group=tasks&window=15m" -Headers $obsHeaders
    $tp = $taskMetrics.series | Where-Object { $_.name -eq "tasks.throughput" }
    $sr = $taskMetrics.series | Where-Object { $_.name -eq "tasks.success_rate" }
    if ($tp.status -eq "ok" -and $sr.status -eq "ok" -and
        ($tp.points | Where-Object { $_.value -gt 0 }) -and ($sr.points | Where-Object { $_.value -gt 0 })) { break }
  }
  if ($i -eq 15) { throw "No positive throughput and success samples after completed task" }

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
  function Assert-TempoTrace([string]$traceId) {
    if ($traceId -notmatch '^[a-f0-9]{32}$' -or $traceId -match '^0+$') { throw "Missing trace ID" }
    $tempoFound = $false
    for ($t = 0; $t -lt 10; $t++) {
      try {
        $tr = Invoke-RestMethod -Uri "$grafanaBase/api/datasources/proxy/uid/agentscope-tempo/api/traces/$traceId" -Headers $grafHeaders
        # Tempo 2.6 returns byte fields as base64 in its JSON response.
        foreach ($spanID in $tr.batches.scopeSpans.spans.traceId) {
          if ($spanID -notmatch '^[a-f0-9]{32}$') {
            $spanID = [BitConverter]::ToString([Convert]::FromBase64String($spanID)).Replace("-", "")
          }
          if ($spanID -eq $traceId) { $tempoFound = $true; break }
        }
        if ($tempoFound) { break }
      } catch { }
      Start-Sleep -Seconds 2
    }
    if (-not $tempoFound) { throw "Trace $traceId not found in Tempo via Grafana proxy" }
    Write-Output "Verified trace $traceId in Tempo via Grafana."
  }
  Assert-TempoTrace $exec.task.trace_id
  Assert-TempoTrace $attemptTraceId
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
  if ($ownerWorker -notin @("worker-a", "worker-b") -or $ex.attempts.Count -ne 1 -or
      $cps.checkpoints[0].attempt_id -ne $ex.attempts[0].attempt_id) { throw "Unexpected checkpoint owner" }
  $composeArgs = @("--env-file", $envFile, "-p", $ProjectName, "-f", (Join-Path $PSScriptRoot "..\compose.yaml"))
  $servicePort = docker compose @composeArgs port console 8080
  if ($LASTEXITCODE -ne 0 -or $servicePort -ne "127.0.0.1:$($vars['CONSOLE_PORT'])") { throw "Wrong Compose project" }
  docker compose @composeArgs kill $ownerWorker | Out-Null
  if ($LASTEXITCODE -ne 0) { throw "Worker kill failed" }
  try {
    for ($i = 0; $i -lt 120; $i++) {
      $rstate = Invoke-RestMethod -Uri "$base/v1/tasks/$rid" -Headers $ownerHeaders
      if ($rstate.status -in @("succeeded", "failed", "cancelled")) { break }
      Start-Sleep -Seconds 1
    }
    if ($rstate.status -ne "succeeded") { throw "Research takeover task did not succeed: $($rstate.status)" }
    $rexec = Invoke-RestMethod -Uri "$base/v1/tasks/$rid/execution" -Headers $ownerHeaders
    $first, $second = $rexec.attempts
    if ($rexec.attempts.Count -ne 2 -or $first.status -ne "lost" -or $second.status -ne "succeeded" -or
        $first.worker_id -ne $ownerWorker -or !$second.worker_id -or $second.worker_id -eq $ownerWorker -or
        !$second.resumed_at -or $second.resume_checkpoint_id -ne $cps.checkpoints[0].checkpoint_id) {
      throw "Research did not resume the saved checkpoint on a different Worker"
    }
    $effects = (Invoke-RestMethod "$base/v1/tasks/$rid/effects" -Headers $ownerHeaders).effects
    $accesses = (Invoke-RestMethod "$base/v1/tasks/$rid/effects/accesses" -Headers $ownerHeaders).accesses
    $hits = @($accesses | Where-Object { $_.attempt_id -eq $second.attempt_id -and $_.outcome -eq "hit" -and $_.effect_id -eq $effects[0].effect_id })
    if ($effects.Count -ne 1 -or $effects[0].attempt_id -ne $first.attempt_id -or $hits.Count -ne 1) {
      throw "Expected one durable effect and one recovery lookup hit"
    }
    $run = Invoke-RestMethod "$base/v1/tasks/$rid/attempts/$($second.attempt_id)/run" -Headers $ownerHeaders
    if ($run.recording_state -ne "complete" -or !$second.run_id -or $first.run_id -eq $second.run_id) { throw "Invalid recovery Recording" }
    Invoke-RestMethod "$base/v1/tasks/$rid/result" -Headers $ownerHeaders | Out-Null
    if ($WithObservability) {
      Assert-TempoTrace $rexec.task.trace_id
      Assert-TempoTrace $first.trace_id
      Assert-TempoTrace $second.trace_id
    }
    Write-Output "Research takeover succeeded: task=$rid attempts=2 resumed_at=$($second.resumed_at)"
  } finally {
    docker compose @composeArgs start $ownerWorker | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Failed to restore test Worker" }
  }
} else {
  Write-Output "[8/8] Skipped Research Agent takeover check (pass -FullDemo with compose.full-demo.yaml to verify)."
}

Write-Output "All selected smoke checks passed."
