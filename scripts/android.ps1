$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$taskPython = if ($env:PYTHON) { $env:PYTHON } else { 'python' }
& $taskPython (Join-Path $PSScriptRoot 'android.py') @args
exit $LASTEXITCODE
