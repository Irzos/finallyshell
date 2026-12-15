$ErrorActionPreference = "Stop"
$temp = $env:RUNNER_TEMP
$base = "$temp\probe357"
$log = "$base\sshd.log"
$env:FS357_PORT = '22'
$env:FS357_PASSWORD = (wsl -d guest357 -u root -- cat /root/pw).Trim()
Write-Output "::add-mask::$env:FS357_PASSWORD"
$env:FS357_IP = (wsl -d guest357 -u root -- cat /root/addr).Trim()
$env:FS357_HASH = (wsl -d guest357 -u root -- cat /root/hash).Trim()
$dev = (wsl -d guest357 -u root -- cat /root/dev).Trim()
$known = (wsl -d guest357 -u root -- cat /root/known_hosts).Trim()
(Get-Content "$env:GITHUB_WORKSPACE\tools\issue357\headers.py" -Raw) -replace "`r","" | wsl -d guest357 -u root -- tee /root/headers.py | Out-Null
if ($LASTEXITCODE) { throw "Cannot stage packet summary" }
$script:Failures = 0
function Invoke-DownloadTrial {
    param([string]$Name, [int]$Rounds, [string]$Trace = "1", [string]$Reconnect = "no", [string]$Monitor = "on")
    $env:FINALLYSHELL_DIR = "$base\$Name"
    New-Item -ItemType Directory -Path $env:FINALLYSHELL_DIR | Out-Null
    Set-Content -Encoding ascii -Path "$env:FINALLYSHELL_DIR\known_hosts" -Value $known
    $env:FS357_TRACE = $Trace
    $env:FS357_ROUNDS = "$Rounds"
    $env:FS357_RECONNECT = $Reconnect
    $env:FS357_MONITOR = $Monitor
    Write-Output "=== $Name, rounds=$Rounds trace=$Trace reconnect=$Reconnect monitor=$Monitor"
    & "$base\Finallyshell.exe"
    $expected = if ($env:FS357_CONTROL) { 3 } else { 0 }
    if ($LASTEXITCODE -ne $expected) {
        $script:Failures++
        Write-Warning "Trial $Name exited with $LASTEXITCODE"
    }
}
$sshd = Start-Process wsl.exe -ArgumentList '-d guest357 -u root -- /usr/sbin/sshd -D -e -f /root/sshd_config' -RedirectStandardError $log -PassThru
try {
    Start-Sleep -Seconds 2
    if ($sshd.HasExited) { throw 'sshd unavailable' }
    Get-NetAdapter | Format-Table Name,Status,LinkSpeed
    ping.exe -n 3 $env:FS357_IP
    $env:FS357_CONTROL = ''
    Invoke-DownloadTrial "stock" 2 "0"
    wsl -d guest357 -u root -- tc qdisc replace dev $dev root netem delay 1ms rate 950mbit limit 8000
    if ($LASTEXITCODE) { throw 'netem not available' }
    foreach ($case in @('healthy','integrity','deadline','session')) {
        $env:FS357_CONTROL = if ($case -eq 'healthy') { '' } else { $case }
        Write-Output "=== Control: $case"
        $capture = Start-Process wsl.exe -ArgumentList '-d guest357 -u root -- bash /root/observe start' -PassThru -RedirectStandardError "$base\capture-$case.log"
        try {
            Start-Sleep -Milliseconds 600
            if ($capture.HasExited) { throw 'capture failed' }
            Invoke-DownloadTrial $case 1
        } finally {
            # Allow the final packets to reach the guest before stopping capture.
            Start-Sleep -Milliseconds 1800
            if (-not $capture.HasExited) {
                wsl -d guest357 -u root -- bash /root/observe stop
                if (-not $capture.WaitForExit(4000)) { throw "Capture did not finish" }
            }
            Get-Content "$base\capture-$case.log"
            wsl -d guest357 -u root -- bash /root/observe show
            if ($LASTEXITCODE) { throw "No evidence of connection teardown" }
        }
    }
    $env:FS357_CONTROL = ''
    Write-Output '=== TCP recovery: synthetic random segment loss on the isolated guest'
    wsl -d guest357 -u root -- tc qdisc replace dev $dev root netem delay 1ms loss 0.005% rate 950mbit limit 8000
    if ($LASTEXITCODE) { throw "link setup failed" }
    Invoke-DownloadTrial "retransmit" 4
    wsl -d guest357 -u root -- tc -s qdisc show dev $dev
    Write-Output '=== TCP recovery: synthetic link corruption on the isolated guest'
    wsl -d guest357 -u root -- tc qdisc replace dev $dev root netem delay 1ms corrupt 0.02% rate 950mbit limit 8000
    if ($LASTEXITCODE) { throw "link setup failed" }
    Invoke-DownloadTrial "checksum" 4
    wsl -d guest357 -u root -- tc -s qdisc show dev $dev
    if ($script:Failures -gt 0) { throw "$script:Failures trials failed" }
} finally {
    wsl -d guest357 -u root -- ip -s link show dev $dev
    wsl -d guest357 -u root -- nstat -az TcpRetransSegs TcpOutSegs TcpInSegs TcpEstabResets
    Get-Content $log | Select-String 'Accepted password|session opened|Disconnected|closed by|Connection closed|fatal:|error:|reset by|Broken pipe|Timeout' | Select-Object -Last 90
    Get-Content $log -Tail 12
    wsl --terminate guest357
}
