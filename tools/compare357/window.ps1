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
    @{'version'=2;folders=@();hosts=@(@{id='fixture';name='Fixture357';addr=$guestIP;port=22;user='fsrepro';auth='key';keyPath=$key;noRememberPassword=$true})} | ConvertTo-Json -Depth 6 | Set-Content -Encoding ascii -Path "$cfg\hosts.json"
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
        $null = Find-TestElement 'test357.tar.gz' 100
        Start-Sleep -Milliseconds 300
        Select-TestElement 'test357.tar.gz'
        Start-Sleep -Milliseconds 300
        for ($i=1; $i -le $Rounds; $i++) {
            $watch = [System.Diagnostics.Stopwatch]::StartNew()
            Select-TestElement 'Download'
            $seen = $false
            while ($watch.Elapsed.TotalSeconds -lt 40) {
                $item = Get-Item -LiteralPath $file -ErrorAction SilentlyContinue
                if ($item) {
                    $seen = $true
                    if ($item.Length -eq $size) { break }
                } elseif ($seen) { throw 'The partial download disappeared' }
                if ($program.HasExited) { throw 'Test client exited during download' }
                Start-Sleep -Milliseconds 30
            }
            $watch.Stop()
            if (!$seen) { throw 'File creation was not observed' }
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
