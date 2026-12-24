param(
    [string]$WorkerPath,
    # 'yes' 要求带许可门禁（授权发行包）；'no' 要求自用（不带许可门禁）；空字符串按能力自动识别。
    [ValidateSet('yes', 'no', '')][string]$ExpectedLicense = ''
)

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

$expectedVersion = 8

# 1) Credential-free capability probe: proves the bundle speaks protocol v8 and
#    that the release Worker carries the embedded desktop license trust.
$worker = Start-BundleWorker $WorkerPath
try {
    $worker.StandardInput.WriteLine('{"version":8,"session":"bundle-check","type":"capabilities_probe"}')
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
    $hasLicense = $reply.capabilities -contains 'desktop_license_v1'
    $selfUse = if ($ExpectedLicense -ne '') { $ExpectedLicense -eq 'no' } else { -not $hasLicense }
    if ($reply.version -ne $expectedVersion -or $reply.session -ne 'bundle-check' -or $reply.type -ne 'capabilities' -or
        $reply.capabilities -notcontains 'worker_v8' -or $selfUse -eq $hasLicense) {
        throw "Worker capability reply mismatch (expected license=$ExpectedLicense): $line"
    }
} finally {
    $worker.Dispose()
}

if ($selfUse) {
    # 自用 Worker：不带许可能力，license_begin 直接以 exit 1 拒绝且无应答帧；
    # 非法 start 配置在进入网络前本地返回 error 帧并以 exit 1 退出。
    $worker = Start-BundleWorker $WorkerPath
    try {
        $worker.StandardInput.WriteLine('{"version":8,"session":"bundle-check","type":"license_begin"}')
        $worker.StandardInput.Close()
        $discarded = $worker.StandardError.ReadToEndAsync()
        $line = Read-WorkerLine $worker
        if (-not $worker.WaitForExit(5000)) {
            $worker.Kill()
            throw 'Self-use worker did not exit on license_begin.'
        }
        if ($worker.ExitCode -ne 1 -or $line) {
            throw "Self-use worker must refuse license_begin silently with exit 1: exit=$($worker.ExitCode) line=$line"
        }
    } finally {
        $worker.Dispose()
    }

    $worker = Start-BundleWorker $WorkerPath
    try {
        $worker.StandardInput.WriteLine('{"version":8,"session":"bundle-check","type":"start","config":{}}')
        $worker.StandardInput.Close()
        $discarded = $worker.StandardError.ReadToEndAsync()
        $line = Read-WorkerLine $worker
        if (-not $worker.WaitForExit(5000)) {
            $worker.Kill()
            throw 'Self-use worker invalid config self-test timed out.'
        }
        $reply = if ($line) { $line | ConvertFrom-Json } else { $null }
        if ($worker.ExitCode -ne 1 -or -not $reply -or $reply.version -ne 8 -or $reply.type -ne 'error' -or -not $reply.error) {
            throw "Self-use worker invalid config rejection mismatch: exit=$($worker.ExitCode) line=$line"
        }
        Write-Host "Worker protocol v$expectedVersion self-use mode verified: no license gate, license_begin refused, invalid config rejected locally."
    } finally {
        $worker.Dispose()
    }
    return
}

# 2) License gate: a licensed release Worker must issue a challenge and must
#    refuse any session that has no signed grant. No credentials, DNS lookup or
#    VPN connection is involved.
$worker = Start-BundleWorker $WorkerPath
try {
    $worker.StandardInput.WriteLine('{"version":8,"session":"bundle-check","type":"license_begin"}')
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
