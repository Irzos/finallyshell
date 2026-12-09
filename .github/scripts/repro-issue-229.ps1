# Compare GPU selection and window colors using the same portable Windows build.
param(
    [Parameter(Mandatory)] [string] $Executable,
    [string] $Evidence = 'issue-229-evidence',
    [switch] $MatchReportedDisplay,
    [switch] $OpenLocalTerminal,
    [switch] $CompareFullRedraw
)

$ErrorActionPreference = 'Stop'
$exe = Get-Item -LiteralPath $Executable
if (Get-Process -Name $exe.BaseName -ErrorAction SilentlyContinue) {
    throw 'Close any running Finallyshell instance before starting the comparison.'
}
$out = New-Item -ItemType Directory -Path $Evidence -Force

Add-Type -AssemblyName System.Drawing, System.Windows.Forms
if ($OpenLocalTerminal) { Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes }
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;

public static class Repro229 {
    [StructLayout(LayoutKind.Sequential)]
    public struct Rect { public int Left, Top, Right, Bottom; }

    [DllImport("user32.dll")]
    public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr context);
    [DllImport("user32.dll")]
    public static extern uint GetDpiForWindow(IntPtr hwnd);
    [DllImport("user32.dll")]
    public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")]
    public static extern bool SetForegroundWindow(IntPtr hwnd);
    [DllImport("user32.dll")]
    public static extern bool GetWindowRect(IntPtr hwnd, out Rect rect);
    [DllImport("user32.dll")]
    public static extern bool PrintWindow(IntPtr hwnd, IntPtr dc, uint flags);
    [DllImport("kernel32.dll")]
    public static extern uint WTSGetActiveConsoleSessionId();
    [DllImport("user32.dll")]
    public static extern bool MoveWindow(IntPtr hwnd, int x, int y, int width, int height, bool repaint);
    [DllImport("dwmapi.dll")]
    public static extern int DwmGetWindowAttribute(IntPtr hwnd, int attribute, out Rect rect, int size);
    [DllImport("user32.dll")]
    static extern bool EnumDisplaySettingsW(IntPtr device, int mode, IntPtr settings);
    [DllImport("user32.dll")]
    static extern int ChangeDisplaySettingsW(IntPtr settings, int flags);
    [DllImport("user32.dll")]
    static extern int GetDisplayConfigBufferSizes(int flags, out int paths, out int modes);
    [DllImport("user32.dll")]
    static extern int QueryDisplayConfig(int flags, ref int paths, IntPtr pathInfo, ref int modes, IntPtr modeInfo, IntPtr topology);
    [DllImport("user32.dll")]
    static extern int DisplayConfigGetDeviceInfo(IntPtr data);
    [DllImport("user32.dll")]
    static extern int DisplayConfigSetDeviceInfo(IntPtr data);

    public static void SetResolution() {
        var mode = Marshal.AllocHGlobal(220); // DEVMODEW without extra driver bytes
        try {
            Marshal.Copy(new byte[220], 0, mode, 220);
            Marshal.WriteInt16(mode, 68, 220); // dmSize
            if (!EnumDisplaySettingsW(IntPtr.Zero, -1, mode)) throw new Exception("Cannot read current display mode.");
            Marshal.WriteInt32(mode, 72, 0x180000); // DM_PELSWIDTH | DM_PELSHEIGHT
            Marshal.WriteInt32(mode, 172, 2560);
            Marshal.WriteInt32(mode, 176, 1440);
            int status = ChangeDisplaySettingsW(mode, 0);
            if (status != 0) throw new Exception($"ChangeDisplaySettingsW returned {status}.");
        } finally { Marshal.FreeHGlobal(mode); }
    }

    public static void SetScale125() {
        const int activePaths = 2; // QDC_ONLY_ACTIVE_PATHS
        int paths, modes;
        int status = GetDisplayConfigBufferSizes(activePaths, out paths, out modes);
        if (status != 0 || paths != 1) throw new Exception($"Expected one active display, got {paths} (status {status}).");
        var path = Marshal.AllocHGlobal(72);
        var mode = Marshal.AllocHGlobal(Math.Max(modes, 1) * 64);
        var data = Marshal.AllocHGlobal(32);
        try {
            status = QueryDisplayConfig(activePaths, ref paths, path, ref modes, mode, IntPtr.Zero);
            if (status != 0 || paths != 1) throw new Exception($"QueryDisplayConfig returned {status} for {paths} displays.");
            Marshal.WriteInt32(data, 0, -3); // GET_DPI_SCALE
            Marshal.WriteInt32(data, 4, 32);
            Marshal.WriteInt64(data, 8, Marshal.ReadInt64(path)); // Source adapter LUID
            Marshal.WriteInt32(data, 16, Marshal.ReadInt32(path, 8)); // Source ID
            status = DisplayConfigGetDeviceInfo(data);
            if (status != 0) throw new Exception($"GET_DPI_SCALE returned {status}.");
            int relative = Marshal.ReadInt32(data, 20) + 1; // One scale step above 100%
            if (relative > Marshal.ReadInt32(data, 28)) throw new Exception("125% scaling is unavailable.");
            Marshal.WriteInt32(data, 0, -4); // SET_DPI_SCALE
            Marshal.WriteInt32(data, 4, 24);
            Marshal.WriteInt32(data, 20, relative);
            status = DisplayConfigSetDeviceInfo(data);
            if (status != 0) throw new Exception($"SET_DPI_SCALE returned {status}.");
        } finally {
            Marshal.FreeHGlobal(data);
            Marshal.FreeHGlobal(mode);
            Marshal.FreeHGlobal(path);
        }
    }
}
'@

if ($MatchReportedDisplay) {
    try { [Repro229]::SetResolution() }
    catch { Write-Warning "Could not set 2560x1440. $($_.Exception.Message)" }
    try { [Repro229]::SetScale125() }
    catch { Write-Warning "Could not set 125% scaling. $($_.Exception.Message)" }
    Start-Sleep -Seconds 2
}

function Start-LocalTerminal([IntPtr] $Window) {
    $root = [Windows.Automation.AutomationElement]::FromHandle($Window)
    $name = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, 'Local terminal')
    $type = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ControlTypeProperty, [Windows.Automation.ControlType]::Button)
    $button = $root.FindFirst([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.AndCondition]::new($name, $type))
    if (!$button) { throw 'The Local terminal button was not found in the window.' }
    $button.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
}

function Get-WindowBounds([IntPtr] $Window) {
    $bounds = [Repro229+Rect]::new()
    $status = [Repro229]::DwmGetWindowAttribute($Window, 9, [ref] $bounds, 16)
    if ($status -ne 0) { throw "Cannot read window bounds (HRESULT $status)." }
    $bounds
}

function Save-WindowCapture([IntPtr] $Window, [string] $Path) {
    if ($env:GITHUB_ACTIONS -eq 'true' -and [Repro229]::GetForegroundWindow() -ne $Window) {
        $null = [Repro229]::SetForegroundWindow($Window)
        Start-Sleep -Milliseconds 200
    }
    if ([Repro229]::GetForegroundWindow() -eq $Window) {
        $bounds = Get-WindowBounds $Window
        $windowRect = [Drawing.Rectangle]::FromLTRB($bounds.Left, $bounds.Top, $bounds.Right, $bounds.Bottom)
        $rect = [Drawing.Rectangle]::Intersect($windowRect, [Windows.Forms.SystemInformation]::VirtualScreen)
        try {
            $bitmap = [Drawing.Bitmap]::new($rect.Width, $rect.Height)
            try {
                $graphics = [Drawing.Graphics]::FromImage($bitmap)
                try { $graphics.CopyFromScreen($rect.Location, [Drawing.Point]::Empty, $rect.Size) }
                finally { $graphics.Dispose() }
                $bitmap.Save($Path, [Drawing.Imaging.ImageFormat]::Png)
                return 'desktop'
            } finally { $bitmap.Dispose() }
        } catch {
            Write-Warning "Desktop capture failed for $Path. $($_.Exception.Message)"
        }
    }

    # Capture the window itself on a runner where the desktop cannot give it focus.
    $bounds = [Repro229+Rect]::new()
    if (![Repro229]::GetWindowRect($Window, [ref] $bounds)) { throw 'Cannot read the window rectangle.' }
    $rect = [Drawing.Rectangle]::FromLTRB($bounds.Left, $bounds.Top, $bounds.Right, $bounds.Bottom)
    $bitmap = [Drawing.Bitmap]::new($rect.Width, $rect.Height)
    try {
        $graphics = [Drawing.Graphics]::FromImage($bitmap)
        try {
            $dc = $graphics.GetHdc()
            try { $captured = [Repro229]::PrintWindow($Window, $dc, 2) } # PW_RENDERFULLCONTENT
            finally { $graphics.ReleaseHdc($dc) }
        } finally { $graphics.Dispose() }
        if (!$captured) {
            Write-Warning "PrintWindow could not capture $Path."
            return
        }
        $bitmap.Save($Path, [Drawing.Imaging.ImageFormat]::Png)
    } finally { $bitmap.Dispose() }
    return 'PrintWindow'
}

$metadata = [ordered]@{
    os = (Get-CimInstance Win32_OperatingSystem | Select-Object Caption, Version, BuildNumber, OSArchitecture)
    displayAdapters = @(Get-CimInstance Win32_VideoController | Select-Object Name, DriverVersion, PNPDeviceID, CurrentHorizontalResolution, CurrentVerticalResolution, CurrentBitsPerPixel)
    session = $env:SESSIONNAME
    processSessionId = (Get-Process -Id $PID).SessionId
    consoleSessionId = [Repro229]::WTSGetActiveConsoleSessionId()
    executableBytes = $exe.Length
    executableSha256 = (Get-FileHash -LiteralPath $exe.FullName).Hash
    ghosttySha256 = (Get-FileHash -LiteralPath (Join-Path $exe.DirectoryName 'ghostty-vt.dll')).Hash
    samples = [ordered]@{}
}
$modules = 'd3d11.dll', 'dxgi.dll', 'dcomp.dll', 'd3d10warp.dll'
$oldDpiContext = [Repro229]::SetThreadDpiAwarenessContext([IntPtr] (-4))
if ($oldDpiContext -eq [IntPtr]::Zero) { throw 'Cannot switch to per-monitor DPI awareness for window capture.' }
$previousGpu = $env:MYGO_GPU
$previousPartial = $env:MYGO_PARTIAL
try {
    $metadata.desktop = [Windows.Forms.SystemInformation]::VirtualScreen.ToString()
    $modes = if ($CompareFullRedraw) { 'default', 'full-redraw', 'cpu' } else { 'default', 'cpu' }
    foreach ($mode in $modes) {
        $env:MYGO_GPU = if ($mode -eq 'cpu') { '0' } else { $null }
        if ($CompareFullRedraw) {
            $env:MYGO_PARTIAL = if ($mode -eq 'full-redraw') { '0' } else { $null }
        }
        $stderr = Join-Path $out.FullName "$mode-stderr.log"
        $app = Start-Process -FilePath $exe.FullName -WorkingDirectory $exe.DirectoryName -RedirectStandardError $stderr -PassThru
        $launch = [Diagnostics.Stopwatch]::StartNew()
        try {
            do {
                Start-Sleep -Milliseconds 100
                $app.Refresh()
                if ($app.HasExited) { throw "Finallyshell exited during $mode startup with status $($app.ExitCode)." }
                $handle = $app.MainWindowHandle
            } until ($handle -ne [IntPtr]::Zero -or $launch.Elapsed.TotalSeconds -ge 20)
            if ($handle -eq [IntPtr]::Zero) { throw "No main window appeared during $mode startup." }

            $sample = [ordered]@{
                mygoGpu = $env:MYGO_GPU
                mygoPartial = $env:MYGO_PARTIAL
                dpi = [Repro229]::GetDpiForWindow($handle)
                windowVisibleAtSeconds = [Math]::Round($launch.Elapsed.TotalSeconds, 2)
                frames = [ordered]@{}
            }
            $metadata.samples[$mode] = $sample
            $frames = if ($OpenLocalTerminal) { 'startup', 'settled', 'terminal', 'resized' } else { 'startup', 'settled', 'resized' }
            foreach ($frame in $frames) {
                if ($frame -eq 'settled') {
                    Start-Sleep -Seconds 10
                } elseif ($frame -eq 'terminal') {
                    Start-LocalTerminal $handle
                    Start-Sleep -Seconds 10
                } elseif ($frame -eq 'resized') {
                    $bounds = Get-WindowBounds $handle
                    $width = $bounds.Right - $bounds.Left
                    $height = $bounds.Bottom - $bounds.Top
                    if (![Repro229]::MoveWindow($handle, $bounds.Left + 20, $bounds.Top + 20, $width - 40, $height - 40, $true)) {
                        throw "Could not move and resize the $mode window."
                    }
                    Start-Sleep -Seconds 1
                }
                $path = Join-Path $out.FullName "$mode-$frame.png"
                $captureMethod = Save-WindowCapture $handle $path
                $app.Refresh()
                $loaded = $app.Modules.ModuleName
                if (!$loaded) { throw "Could not enumerate the modules loaded by the $mode process." }
                $sample.frames[$frame] = [ordered]@{
                    elapsedSeconds = [Math]::Round($launch.Elapsed.TotalSeconds, 2)
                    loadedGpuDlls = @($modules | Where-Object { $_ -in $loaded })
                    screenshot = if ($captureMethod) { Split-Path -Leaf $path }
                    captureMethod = $captureMethod
                }
            }
        } finally {
            if (!$app.HasExited) {
                Stop-Process -Id $app.Id
                $app.WaitForExit()
            }
            $app.Dispose()
        }
    }
} finally {
    $env:MYGO_GPU = $previousGpu
    $env:MYGO_PARTIAL = $previousPartial
    $null = [Repro229]::SetThreadDpiAwarenessContext($oldDpiContext)
    $json = $metadata | ConvertTo-Json -Depth 8
    $json | Set-Content -LiteralPath (Join-Path $out.FullName 'comparison.json')
    Write-Output $json
}
