param([string]$WorkerPath)

$ErrorActionPreference = 'Stop'
if (-not $WorkerPath) {
    # 新包把 worker 放在 core/；开发目录仍是平铺的，旧文件名留给改名前的包。
    foreach ($candidate in 'core\connect-hub-worker.exe', 'connect-hub-worker.exe', 'core\easyconnect-worker.exe', 'easyconnect-worker.exe') {
        $candidatePath = Join-Path $PSScriptRoot $candidate
        if (Test-Path -LiteralPath $candidatePath -PathType Leaf) {
            $WorkerPath = $candidatePath
            break
        }
    }
    if (-not $WorkerPath) {
        $WorkerPath = Join-Path $PSScriptRoot 'core\connect-hub-worker.exe'
    }
}
if (-not (Test-Path -LiteralPath $WorkerPath -PathType Leaf)) {
    throw "Worker binary not found: $WorkerPath (use the complete bundle, worker lives in core\\)."
}
function Start-BundleWorker([string]$path) {
    $info = [Diagnostics.ProcessStartInfo]::new()
    $info.FileName = (Resolve-Path -LiteralPath $path).Path
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardInput = $true
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $info.StandardOutputEncoding = [Text.UTF8Encoding]::new($false)
    return [Diagnostics.Process]::Start($info)
}

function Read-WorkerLine([Diagnostics.Process]$worker, [int]$timeoutMs = 5000) {
    $pending = $worker.StandardOutput.ReadLineAsync()
    if (-not $pending.Wait($timeoutMs)) { return $null }
    return $pending.Result
}

function Assert-WorkerRefused([Diagnostics.Process]$worker) {
    if (-not $worker.WaitForExit(5000)) {
        $worker.Kill()
        throw 'Worker kept running without a signed license grant.'
    }
    if ($worker.ExitCode -ne 1) {
        throw "Worker exit code $($worker.ExitCode), expected 1."
    }
}

$expectedVersion = 7

# 1) Credential-free capability probe: proves the bundle speaks protocol v7 and
#    that the release Worker carries the embedded desktop license trust.
$worker = Start-BundleWorker $WorkerPath
try {
    $worker.StandardInput.WriteLine('{"version":7,"session":"bundle-check","type":"capabilities_probe"}')
    $worker.StandardInput.Close()
    $discarded = $worker.StandardError.ReadToEndAsync()
    $line = Read-WorkerLine $worker
    if (-not $worker.WaitForExit(5000)) {
        $worker.Kill()
        throw 'Worker IPC self-test timed out.'
    }
    if ($worker.ExitCode -ne 0 -or -not $line) {
        throw 'Worker protocol mismatch: rebuild the standalone worker with GOWORK=off and replace the complete bundle.'
    }
    $reply = $line | ConvertFrom-Json
    if ($reply.version -ne $expectedVersion -or $reply.session -ne 'bundle-check' -or $reply.type -ne 'capabilities' -or
        $reply.capabilities -notcontains 'worker_v7' -or $reply.capabilities -notcontains 'desktop_license_v1') {
        throw "Worker capability reply mismatch: $line"
    }
} finally {
    $worker.Dispose()
}

# 2) License gate: a licensed release Worker must issue a challenge and must
#    refuse any session that has no signed grant. No credentials, DNS lookup or
#    VPN connection is involved.
$worker = Start-BundleWorker $WorkerPath
try {
    $worker.StandardInput.WriteLine('{"version":7,"session":"bundle-check","type":"license_begin"}')
    $discarded = $worker.StandardError.ReadToEndAsync()
    $line = Read-WorkerLine $worker
    if (-not $line) {
        $worker.Kill()
        throw 'Worker license handshake produced no challenge.'
    }
    $challenge = $line | ConvertFrom-Json
    if ($challenge.version -ne $expectedVersion -or $challenge.session -ne 'bundle-check' -or
        $challenge.type -ne 'license_challenge' -or -not $challenge.challengeId) {
        throw "Worker license challenge mismatch: $line"
    }
    $worker.StandardInput.Close()
    Assert-WorkerRefused $worker
    Write-Host "Worker protocol v$expectedVersion with desktop license guard verified; challenge $($challenge.challengeId) issued and ungranted sessions refused."
} finally {
    $worker.Dispose()
}
