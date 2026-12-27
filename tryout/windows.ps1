# Tries the real program on a real Windows desktop and takes pictures: tryout\windows.ps1 <program>
param($Program)
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force shots | Out-Null
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type 'using System; using System.Runtime.InteropServices; using System.Text;
public class W { [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string t); [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h); [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int how); [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l); }'
$folder = Join-Path $env:TEMP ('relay' + (Get-Random))
$failed = $false
function Shot($name) { $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds; $i = New-Object System.Drawing.Bitmap $b.Width, $b.Height; [System.Drawing.Graphics]::FromImage($i).CopyFromScreen(0, 0, 0, 0, $i.Size); $i.Save("$pwd\shots\$name.png") }
function Until($test) { foreach ($i in 1..60) { try { if (& $test) { return $true } } catch {}; Start-Sleep -Milliseconds 500 }; $false }
function Check($what, $ok) { if ($ok) { "ok    $what" } else { "FAIL  $what"; $script:failed = $true } }
function Seen { [W]::IsWindowVisible([W]::FindWindow('AfkRelayWindow', 'AfkRelay')) }
# What the Task Manager shows as memory, in MB, of the program and everything it started.
function Memory($id) {
  $all = Get-CimInstance Win32_Process; $ids = @($id)
  do { $n = $ids.Count; $ids = @($ids + ($all | Where-Object { $ids -contains $_.ParentProcessId }).ProcessId | Sort-Object -Unique) } while ($ids.Count -ne $n)
  $sum = (Get-CimInstance Win32_PerfRawData_PerfProc_Process | Where-Object { $ids -contains $_.IDProcess } | Measure-Object WorkingSetPrivate -Sum).Sum
  [pscustomobject]@{ MB = [math]::Round($sum / 1MB, 1); Processes = $ids.Count }
}
function Cpu($id) { $all = Get-CimInstance Win32_Process; $ids = @($id) + ($all | Where-Object { $_.ParentProcessId -eq $id -or $_.Name -eq 'msedgewebview2.exe' }).ProcessId; (Get-Process -Id $ids -ErrorAction SilentlyContinue | Measure-Object CPU -Sum).Sum }
$arguments = @('-config', $folder, '-site', 'http://127.0.0.1:18811')
$p = Start-Process $Program $arguments -PassThru
Check 'the window comes up at once' (Until { Seen })
$secret = (Get-Content "$folder\config.json" | ConvertFrom-Json).page
function Ask($what, $body) { $h = @{ 'X-Secret' = $secret }; if ($body) { Invoke-RestMethod "http://127.0.0.1:47826/api/$what" -Method Post -Headers $h -Body $body } else { Invoke-RestMethod "http://127.0.0.1:47826/api/$what" -Headers $h } }
Check 'it runs' (-not $p.HasExited)
Check 'it is a window of its own, not the browser' (Until { (Ask 'status').window })
Start-Sleep 3
Shot 1-new
Ask 'pair' '{"code":"AAAAA-AAAAA"}' | Out-Null
Start-Sleep 3
Check 'connected' ((Ask 'status').state -eq 'on')
Shot 2-connected
Ask 'pair' '{"code":"BBBBB-BBBBB"}' | Out-Null
Start-Sleep 3
Check 'a second person' (((Ask 'status').connections | Where-Object state -eq 'on').Count -eq 2)
Shot 2-two
$open = Memory $p.Id; $before = Cpu $p.Id; Start-Sleep 20; $used = (Cpu $p.Id) - $before
"      window open: $($open.MB) MB in $($open.Processes) processes, $([math]::Round($used * 1000)) ms of processor time in 20 s"
[W]::PostMessage([W]::FindWindow('AfkRelayWindow', 'AfkRelay'), 0x10, 0, 0) | Out-Null
Start-Sleep 3
Check 'the X only asks' ((Seen) -and -not $p.HasExited)
Shot 3-close
Ask 'tray' '{}' | Out-Null
Start-Sleep 2
Check 'in the tray, still running' (-not (Seen) -and -not $p.HasExited -and (Ask 'status').state -eq 'on')
Shot 4-tray
[W]::PostMessage([W]::FindWindow('AfkRelayWindow', 'AfkRelay'), 0x8001, 0, 0x205) | Out-Null
Start-Sleep 2
Shot 4-menu
[System.Windows.Forms.SendKeys]::SendWait('{ESC}')
Start-Sleep 20
$tray = Memory $p.Id; $before = Cpu $p.Id; Start-Sleep 20; $used = (Cpu $p.Id) - $before
"      in the tray: $($tray.MB) MB in $($tray.Processes) processes, $([math]::Round($used * 1000)) ms of processor time in 20 s"
Check 'in the tray nothing but the program itself is left' ($tray.Processes -eq 1 -and $tray.MB -lt 40)
[W]::PostMessage([W]::FindWindow('AfkRelayWindow', 'AfkRelay'), 0x8001, 0, 0x202) | Out-Null
Start-Sleep 2
Check 'a click on the icon opens it' (Until { (Seen) -and (Memory $p.Id).Processes -gt 1 })
Start-Sleep 3
Shot 4-back
[W]::ShowWindow([W]::FindWindow('AfkRelayWindow', 'AfkRelay'), 6) | Out-Null
Start-Sleep 18
Check 'minimized to the taskbar it needs no page either' ((Memory $p.Id).Processes -eq 1 -and -not $p.HasExited)
[W]::ShowWindow([W]::FindWindow('AfkRelayWindow', 'AfkRelay'), 9) | Out-Null
Check 'and the page comes back' (Until { (Memory $p.Id).Processes -gt 1 })
Start-Sleep 3
Shot 4-restored
Ask 'tray' '{}' | Out-Null
Start-Sleep 1
$again = Start-Process $Program $arguments -PassThru
Check 'a second start only opens the window' (Until { (Seen) -and $again.HasExited })
Shot 5-again
Check 'starts with Windows' ((Ask 'startup' '{"on":true}').startup -and (Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run').AfkRelay -like '*-background')
Check 'and not any more' (-not (Ask 'startup' '{"on":false}').startup)
Ask 'quit' '{}' | Out-Null
Check 'quits' (Until { $p.HasExited })
$p = Start-Process $Program ($arguments + '-background') -PassThru
Start-Sleep 5
Check 'started in the tray' (-not (Seen) -and (Ask 'status').state -eq 'on')
Shot 6-background
Ask 'open' '{}' | Out-Null
Start-Sleep 4
Check 'opens from there' (Until { (Seen) -and (Ask 'status').window })
Shot 7-opened
Ask 'quit' '{}' | Out-Null
Check 'quits again' (Until { $p.HasExited })
if ($env:COMPARE) { foreach ($flags in '--x', '--disable-gpu', '--in-process-gpu', '--disable-gpu --in-process-gpu', '--disable-gpu --in-process-gpu --renderer-process-limit=1 --disable-features=Translate,SpareRendererForSitePerProcess') {
  # Not as an administrator, because WebView2 does not listen to these then.
  $run = "$env:TEMP\run.cmd"; "set WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS=$flags`r`nstart `"`" `"$Program`" -config C:\Users\Public\relay -site http://127.0.0.1:18811" | Set-Content $run
  runas /trustlevel:0x20000 "cmd /c $run" | Out-Null
  Start-Sleep 5; $secret = (Get-Content C:\Users\Public\relay\config.json | ConvertFrom-Json).page
  Until { (Ask 'status').window } | Out-Null; Start-Sleep 10
  $id = (Get-Process -Name 'afk-relay-windows').Id; $m = Memory $id; "      $($m.MB) MB in $($m.Processes) processes with $flags"
  Get-CimInstance Win32_Process | Where-Object Name -eq 'msedgewebview2.exe' | ForEach-Object { $t = if ($_.CommandLine -match '--type=(\S+)( --utility-sub-type=(\S+))?') { $Matches[1] + ' ' + $Matches[3] } else { 'browser' + $(if ($_.CommandLine -match [regex]::Escape($flags.Split(' ')[0])) { ' has the flags' }) }; $i = $_.ProcessId; "         $t $([math]::Round((Get-CimInstance Win32_PerfRawData_PerfProc_Process -Filter "IDProcess=$i").WorkingSetPrivate / 1MB, 1))" }
  Shot "8-$($flags.Length)"
  Ask 'quit' '{}' | Out-Null; Start-Sleep 5
} }
if ($failed) { exit 1 }
