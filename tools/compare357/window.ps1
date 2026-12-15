# Only the window of the disposable test process is addressed.
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class FixtureUI {
    [StructLayout(LayoutKind.Sequential)]
    public struct Point {public int X,Y;}
    [DllImport("user32.dll")] public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr x);
    [DllImport("user32.dll",CharSet=CharSet.Unicode)] static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string cls,string title);
    [DllImport("user32.dll")] static extern bool ScreenToClient(IntPtr window, ref Point pt);
    [DllImport("user32.dll",CharSet=CharSet.Unicode)] static extern IntPtr SendMessageTimeout(IntPtr window, uint msg, UIntPtr wp, IntPtr lp, uint flags, uint timeout, out UIntPtr result);
    static void Message(IntPtr handle,uint msg,uint wp,IntPtr lp) {
        UIntPtr result;
        if(SendMessageTimeout(handle,msg,(UIntPtr)wp,lp,2,5000,out result)==IntPtr.Zero) throw new Exception("Unresponsive test window");
    }
    public static void FillFixturePrompt(IntPtr top, string text) {
        var surface=FindWindowEx(top,IntPtr.Zero,"MyGoSurface",null);
        if (surface==IntPtr.Zero) throw new Exception("Missing application surface");
        foreach (var ch in text) Message(surface,0x102,ch,(IntPtr)1);
    }
    public static void Click(IntPtr top, int x,int y) {
        var surface=FindWindowEx(top,IntPtr.Zero,"MyGoSurface",null);
        var pt=new Point{X=x,Y=y};
        if(surface==IntPtr.Zero || !ScreenToClient(surface,ref pt) || pt.X<0 || pt.Y<0) throw new Exception("Invalid UI coordinates");
        var p=(IntPtr)((pt.Y << 16) | pt.X);
        Message(surface,0x200,0,p);
        Message(surface,0x201,1,p);
        Message(surface,0x202,0,p);
    }
}
'@
[void][FixtureUI]::SetThreadDpiAwarenessContext([IntPtr](-4))
function Find-TestElement {
    param([string]$Label, [int]$Attempts=50)
    $cond = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty,$Label)
    for ($i=0; $i -lt $Attempts; $i++) {
        $el = $root.FindFirst([Windows.Automation.TreeScope]::Descendants, $cond)
        if ($el -and $el.Current.BoundingRectangle.Width -gt 0) { return $el }
        Start-Sleep -Milliseconds 200
    }
    if ($Attempts -gt 1) {
        $all = $root.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.Condition]::TrueCondition)
        Write-Host 'Visible test controls'
        $all | Select-Object -First 50 | ForEach-Object { Write-Host $_.Current.ControlType.ProgrammaticName $_.Current.Name }
        throw "Test window does not expose '$Label'"
    }
}
function Select-TestElement {
    param([string]$Label)
    $el = Find-TestElement $Label
    $rect = $el.Current.BoundingRectangle
    [FixtureUI]::Click($program.MainWindowHandle,[int]($rect.X+$rect.Width/2),[int]($rect.Y+$rect.Height/2))
}
function Invoke-WindowTrial {
    param([string]$Name, [string]$Exe, [int]$Rounds)
    $env:APPDATA = "$base\data-$Name"
    $env:FINALLYSHELL_DIR = "$env:APPDATA\finallyshell-357"
    $cfg = $env:FINALLYSHELL_DIR
    New-Item -Path $cfg -ItemType Directory | Out-Null
    $login = if ($Name -eq 'Timing') { 'password' } else { 'key' }
    @{'version'=2;folders=@();hosts=@(@{id='fixture';name='Fixture357';addr=$guestIP;port=22;user='fsrepro';auth=$login;keyPath=$key;noRememberPassword=$true})} | ConvertTo-Json -Depth 6 | Set-Content -Encoding ascii -Path "$cfg\hosts.json"
    @{language='en';keepAliveSeconds=-1;downloadDir=$dest;noConfirmClose=$true} | ConvertTo-Json | Set-Content -Encoding ascii -Path "$cfg\settings.json"
    Set-Content -Encoding ascii -Path "$cfg\known_hosts" -Value $known
    $program = Start-Process -FilePath $Exe -WorkingDirectory (Split-Path $Exe) -PassThru
    try {
        for ($i=0; $i -lt 100; $i++) {
            Start-Sleep -Milliseconds 150
            $program.Refresh()
            if ($program.HasExited) { throw "Application exited during startup" }
            if ($program.MainWindowTitle -match 'Finallyshell') { break }
        }
        Write-Host "Testing $Name title=$($program.MainWindowTitle)"
        $root = [Windows.Automation.AutomationElement]::FromHandle($program.MainWindowHandle)
        Start-Sleep -Milliseconds 700
        Select-TestElement 'Fixture357'
        if ($login -eq 'password') {
            $null = Find-TestElement 'Connect'
            Start-Sleep -Milliseconds 300
            [FixtureUI]::FillFixturePrompt($program.MainWindowHandle,$pw)
            Start-Sleep -Milliseconds 300
            Select-TestElement 'Connect'
        }
        $null = Find-TestElement 'test357.tar.gz' 100
        Start-Sleep -Milliseconds 300
        Select-TestElement 'test357.tar.gz'
        Start-Sleep -Milliseconds 300
        for ($i=1; $i -le $Rounds; $i++) {
            if ($Name -eq 'Timing') {
                $rate = if ($i -eq 2) { "100mbit" } else { "950mbit" }
                Write-Host "Round $i guest egress $rate"
                wsl -d guest357 -u root -- tc qdisc replace dev eth0 root netem delay 1ms rate $rate limit 8000
                if ($LASTEXITCODE) { throw "Cannot set test rate" }
            }
            $watch = [System.Diagnostics.Stopwatch]::StartNew()
            Select-TestElement 'Download'
            $seen = $false
            $paused = $false
            while ($watch.Elapsed.TotalSeconds -lt 85) {
                $item = Get-Item -LiteralPath $file -ErrorAction SilentlyContinue
                if ($item) {
                    $seen = $true
                    if ($Name -eq 'Timing' -and $i -eq 4 -and -not $paused -and $item.Length -gt 32MB -and $item.Length -lt $size) {
                        $paused = $true
                        Write-Host "SYNTHETIC 20s SFTP-only pause, written before request=$($item.Length)"
                        $hold = Start-Process wsl.exe -ArgumentList '-d guest357 -u root -- bash /root/pause-sftp' -PassThru -RedirectStandardOutput "$base\pause.log"
                        Start-Sleep -Seconds 4
                        $a = (Get-Item -LiteralPath $file).Length
                        Start-Sleep -Seconds 12
                        $b = (Get-Item -LiteralPath $file).Length
                        Write-Host "At 4s and 16s, file length=$a,$b"
                        if (!$hold.WaitForExit(12000) -or $hold.ExitCode -ne 0 -or $a -ne $b) { throw 'No verified pause' }
                        Get-Content "$base\pause.log"
                        if (Find-TestElement 'Reconnect' 1) { throw 'Terminal was lost during the pause' }
                    }
                    if ($item.Length -eq $size) { break }
                } elseif ($seen) { throw 'The partial download disappeared' }
                if ($program.HasExited) { throw 'Test client exited during download' }
                Start-Sleep -Milliseconds 30
            }
            $watch.Stop()
            if (!$seen) { throw 'File creation was not observed' }
            if ($Name -eq 'Timing' -and $i -eq 4 -and !$paused) { throw 'No pause was attempted' }
            Start-Sleep -Milliseconds 250
            Confirm-FixtureFile $Name $i $watch.Elapsed.TotalSeconds
            if (Find-TestElement 'Reconnect' 1) { throw 'Terminal disconnected' }
        }
        Write-Host "$Name remained connected"
        if ($Name -eq 'Diagnostic') {
            # Explicit teardown of the disposable guest, only after natural trials.
            Write-Host 'SYNTHETIC shutdown to check the report from the packaged app'
            Select-TestElement 'Download'
            for ($i=0; $i -lt 100; $i++) {
                $part = Get-Item -LiteralPath $file -ErrorAction SilentlyContinue
                if ($part -and $part.Length -gt 32MB -and $part.Length -lt $size) { break }
                Start-Sleep -Milliseconds 30
            }
            if (!$part -or $part.Length -ge $size) { throw 'No transfer in progress' }
            wsl -d guest357 -u root -- bash /root/stop-test-session
            if ($LASTEXITCODE) { throw 'Fixture session did not stop' }
            $null = Find-TestElement 'Reconnect' 100
            Start-Sleep -Seconds 1
            if (-not (Find-TestElement 'Copy diagnostics' 1)) { Select-TestElement 'Transfers' }
            Start-Sleep -Milliseconds 350
            Select-TestElement 'Copy diagnostics'
            Start-Sleep -Milliseconds 500
            $summary = Get-Clipboard -Raw
            if (!$summary.StartsWith('finallyshell=0.6.0-diag.357.2') -or $summary -notmatch 'ssh.Wait' -or $summary -notmatch 'terminal.lost' -or $summary -notmatch 'download.end') { throw 'Missing connection evidence' }
            if ($summary.Contains($guestIP) -or $summary.Contains($key) -or $summary.Contains($dest) -or $summary.Contains('fsrepro') -or $summary.Contains('test357.tar.gz')) { throw 'Unexpected data in diagnostic report' }
            Write-Host $summary
        }
    } finally {
        if (!$program.HasExited) {
            [void]$program.CloseMainWindow()
            if (!$program.WaitForExit(5000)) { $program.Kill() }
        }
    }
}
