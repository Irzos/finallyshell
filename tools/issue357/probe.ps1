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
    if ($LASTEXITCODE -ne 0) {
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
    Invoke-DownloadTrial "stock" 5 "0"
    Invoke-DownloadTrial "fresh" 6 "1" "yes"
    Invoke-DownloadTrial "continued" 6
    Invoke-DownloadTrial "no-monitor" 3 "1" "no" "off"
    foreach ($rate in @('950mbit','530mbit')) {
        wsl -d guest357 -u root -- tc qdisc replace dev $dev root netem delay 1ms 0.2ms rate $rate limit 8000
        if ($LASTEXITCODE -ne 0) {Write-Warning 'netem unavailable in this WSL kernel'; break}
        wsl -d guest357 -u root -- tc qdisc show dev $dev
        Invoke-DownloadTrial "paced-$rate" 4
        wsl -d guest357 -u root -- tc -s qdisc show dev $dev
    }
    if ($script:Failures -gt 0) { throw "$script:Failures trials failed" }
} finally {
    wsl -d guest357 -u root -- ip -s link show dev $dev
    wsl -d guest357 -u root -- nstat -az TcpRetransSegs TcpOutSegs TcpInSegs TcpEstabResets
    Get-Content $log | Select-String 'Accepted password|session opened|Disconnected|closed by|Connection closed|fatal:|error:|reset by|Broken pipe|Timeout' | Select-Object -Last 90
    Get-Content $log -Tail 12
    wsl --terminate guest357
}
