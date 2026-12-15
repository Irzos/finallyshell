$ErrorActionPreference = 'Stop'
$base = "$env:RUNNER_TEMP\compare357"
$dest = "$base\downloads"
New-Item -ItemType Directory -Path $dest | Out-Null
$guestIP = (wsl -d guest357 -u root -- cat /root/addr).Trim()
$expected = (wsl -d guest357 -u root -- cat /root/hash).Trim()
$size = [long](wsl -d guest357 -u root -- cat /root/size)
$known = (wsl -d guest357 -u root -- cat /root/known_hosts).Trim()
$pw = (wsl -d guest357 -u root -- cat /root/pw).Trim()
Write-Host "::add-mask::$pw"
$pub = [Convert]::FromBase64String($known.Split(" ")[2])
$fp = [Convert]::ToBase64String([System.Security.Cryptography.SHA256]::HashData($pub))
$key = "$base\fixture"
$file = "$dest\test357.tar.gz"
$remote = "/srv/test357/test357.tar.gz"
$knownFile = "$base\known_hosts"
Set-Content -Encoding ascii -Path $knownFile -Value $known
$log = "$base\sshd.log"

function Confirm-FixtureFile {
    param([string]$Name, [int]$Round, [double]$Seconds)
    $got = Get-Item -LiteralPath $file
    if ($got.Length -ne $size -or (Get-FileHash -LiteralPath $file).Hash -ne $expected) { throw "$Name download failed verification" }
    Write-Host ('{0} round={1} elapsed={2:F3} bytes={3} rate={4:F2} MB/s SHA256=ok' -f $Name,$Round,$Seconds,$size,($size / $Seconds / 1000000))
    # Only files just verified against the generated fixture in this run.
    Remove-Item -LiteralPath $file
}

function Invoke-ScpTrial {
    param([string]$Cipher)
    $flags = @('-v','-B','-i',$key,'-o','IdentitiesOnly=yes','-o','StrictHostKeyChecking=yes','-o',('UserKnownHostsFile='+$knownFile.Replace('\','/')))
    if ($Cipher) { $flags += @('-c',$Cipher) }
    $label = if ($Cipher) { "scp $Cipher" } else { 'scp default' }
    Push-Location $dest
    try {
        for ($i=1;$i -le 3;$i++) {
            $watch = [System.Diagnostics.Stopwatch]::StartNew()
            & scp.exe @flags ('fsrepro@'+$guestIP+':'+$remote) . 2> "$base\scp.log"
            $watch.Stop()
            if ($LASTEXITCODE) { Get-Content "$base\scp.log" -Tail 12; throw 'scp failed' }
            Get-Content "$base\scp.log" | Select-String 'server->client cipher:|Sending subsystem:|Transferred:'
            Confirm-FixtureFile $label $i $watch.Elapsed.TotalSeconds
        }
    } finally { Pop-Location }
}

function Invoke-WinScpTrial {
    Add-Type -Path "$base\winscp\lib\netstandard2.0\WinSCPnet.dll"
    $opt = [WinSCP.SessionOptions]::new()
    $opt.Protocol = [WinSCP.Protocol]::Sftp
    $opt.HostName = $guestIP
    $opt.UserName = 'fsrepro'
    $opt.Password = $pw
    $opt.SshHostKeyFingerprint = "ssh-ed25519 255 $fp"
    $s = [WinSCP.Session]::new()
    $s.ExecutablePath = "$base\winscp\tools\WinSCP.exe"
    $s.SessionLogPath = "$base\winscp.log"
    $tx = [WinSCP.TransferOptions]::new()
    $tx.TransferMode = [WinSCP.TransferMode]::Binary
    $tx.ResumeSupport.State = [WinSCP.TransferResumeSupportState]::Off
    try {
        $s.Open($opt)
        for ($i=1;$i -le 3;$i++) {
            $watch = [System.Diagnostics.Stopwatch]::StartNew()
            $r = $s.GetFiles($remote,$file,$false,$tx)
            $watch.Stop()
            $r.Check()
            Confirm-FixtureFile 'WinSCP 6.7.2' $i $watch.Elapsed.TotalSeconds
        }
    } finally {
        $s.Dispose()
        if (Test-Path "$base\winscp.log") {
            $lines = Get-Content "$base\winscp.log"
            $lines | Select-String 'Initialised .*encryption|Initialised .*decryption|Reconnecting to|Session started|Session reopened|Transfer done'
        }
    }
}

. "$PSScriptRoot\window.ps1"
$failed = @()
$daemon = Start-Process wsl.exe -ArgumentList '-d guest357 -u root -- /usr/sbin/sshd -D -e -f /root/sshd_config' -RedirectStandardError $log -PassThru
try {
    Start-Sleep -Seconds 2
    if ($daemon.HasExited) { throw 'Guest SSH failed to start' }
    Write-Host "Same guest, bytes=$size SHA256=$expected"
    ssh.exe -V
    foreach ($trial in @('Timing','scp','scp-aes','WinSCP','Diagnostic')) {
        Write-Host "=== $trial"
        try {
            if (Test-Path -LiteralPath $file) { Move-Item -LiteralPath $file -Destination "$dest\before-$trial.partial" }
            switch ($trial) {
                'Timing' { Invoke-WindowTrial 'Timing' "$base\release\Finallyshell.exe" 5 }
                'Official' { Invoke-WindowTrial 'Official' "$base\release\Finallyshell.exe" 5 }
                'scp' { Invoke-ScpTrial '' }
                'scp-aes' { Invoke-ScpTrial 'aes128-gcm@openssh.com' }
                'WinSCP' { Invoke-WinScpTrial }
                'Diagnostic' { Invoke-WindowTrial 'Diagnostic' "$base\diagnostic\Finallyshell357.exe" 2 }
            }
        } catch {
            $failed += $trial
            Write-Warning ("Trial $trial failed. " + $_.Exception.Message)
        }
    }
} finally {
    Write-Host "Monitoring channel count on guest"
    (Get-Content $log | Select-String 'Starting session: command').Count
    Get-Content $log | Select-String 'kex: server->client cipher:|rekey out after|Accepted |Connection closed by|Disconnected from |Connection reset|Broken pipe|fatal:'
    wsl -d guest357 -u root -- tc -s qdisc show dev eth0
    wsl --terminate guest357
}
if ($failed.Count -gt 0) { throw ('Failed trials: '+($failed -join ', ')) }
