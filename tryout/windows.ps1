# Tries the real program on a real Windows desktop and takes pictures: tryout\windows.ps1 <program> <older program>
# The website of tryout/site.go runs with a folder that holds version 9.9.9.
param($Program, $Old)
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
function Seen { [W]::IsWindowVisible([W]::FindWindow('IdleRelayWindow', 'IdleRelay')) }
# What the Task Manager shows as memory, in MB, of the program and everything it started.
function Memory($id) {
  $all = Get-CimInstance Win32_Process; $ids = @($id)
  do { $n = $ids.Count; $ids = @($ids + ($all | Where-Object { $ids -contains $_.ParentProcessId }).ProcessId | Sort-Object -Unique) } while ($ids.Count -ne $n)
  $sum = (Get-CimInstance Win32_PerfRawData_PerfProc_Process | Where-Object { $ids -contains $_.IDProcess } | Measure-Object WorkingSetPrivate -Sum).Sum
  [pscustomobject]@{ MB = [math]::Round($sum / 1MB, 1); Processes = $ids.Count }
}
function Cpu($id) { $all = Get-CimInstance Win32_Process; $ids = @($id) + ($all | Where-Object { $_.ParentProcessId -eq $id -or $_.Name -eq 'msedgewebview2.exe' }).ProcessId; (Get-Process -Id $ids -ErrorAction SilentlyContinue | Measure-Object CPU -Sum).Sum }
$arguments = @('-config', $folder, '-site', 'http://127.0.0.1:18811', '-portable')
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
Check 'local detection is off by default' (-not (Ask 'status').local.on)
Shot 2-connected
Ask 'local' '{"on":true,"delay":60}' | Out-Null
Start-Sleep 1
Check 'local detection turns on' ((Ask 'status').local.on -and (Ask 'status').local.delay -eq 60)
Shot 2-local
Ask 'local' '{"on":false}' | Out-Null
Start-Sleep 1
Check 'local detection turns off' (-not (Ask 'status').local.on)
Ask 'view' '{"view":"updates"}' | Out-Null
Start-Sleep 2
Shot 2-updates
Ask 'view' '{"view":"main"}' | Out-Null
Start-Sleep 1
Ask 'pair' '{"code":"BBBBB-BBBBB"}' | Out-Null
Start-Sleep 3
Check 'a second person' (((Ask 'status').connections | Where-Object state -eq 'on').Count -eq 2)
Shot 2-two
$open = Memory $p.Id; $before = Cpu $p.Id; Start-Sleep 20; $used = (Cpu $p.Id) - $before
"      window open: $($open.MB) MB in $($open.Processes) processes, $([math]::Round($used * 1000)) ms of processor time in 20 s"
[W]::PostMessage([W]::FindWindow('IdleRelayWindow', 'IdleRelay'), 0x10, 0, 0) | Out-Null
Start-Sleep 3
Check 'the X only asks' ((Seen) -and -not $p.HasExited)
Shot 3-close
Ask 'tray' '{}' | Out-Null
Start-Sleep 2
Check 'in the tray, still running' (-not (Seen) -and -not $p.HasExited -and (Ask 'status').state -eq 'on')
Shot 4-tray
[W]::PostMessage([W]::FindWindow('IdleRelayWindow', 'IdleRelay'), 0x8001, 0, 0x205) | Out-Null
Start-Sleep 2
Shot 4-menu
[System.Windows.Forms.SendKeys]::SendWait('{ESC}')
Start-Sleep 20
$tray = Memory $p.Id; $before = Cpu $p.Id; Start-Sleep 20; $used = (Cpu $p.Id) - $before
"      in the tray: $($tray.MB) MB in $($tray.Processes) processes, $([math]::Round($used * 1000)) ms of processor time in 20 s"
Check 'in the tray nothing but the program itself is left' ($tray.Processes -eq 1 -and $tray.MB -lt 40)
[W]::PostMessage([W]::FindWindow('IdleRelayWindow', 'IdleRelay'), 0x8001, 0, 0x202) | Out-Null
Start-Sleep 2
Check 'a click on the icon opens it' (Until { (Seen) -and (Memory $p.Id).Processes -gt 1 })
Start-Sleep 3
Shot 4-back
[W]::ShowWindow([W]::FindWindow('IdleRelayWindow', 'IdleRelay'), 6) | Out-Null
Start-Sleep 18
Check 'minimized to the taskbar it needs no page either' ((Memory $p.Id).Processes -eq 1 -and -not $p.HasExited)
[W]::ShowWindow([W]::FindWindow('IdleRelayWindow', 'IdleRelay'), 9) | Out-Null
Check 'and the page comes back' (Until { (Memory $p.Id).Processes -gt 1 })
Start-Sleep 3
Shot 4-restored
Ask 'tray' '{}' | Out-Null
Start-Sleep 1
$again = Start-Process $Program $arguments -PassThru
Check 'a second start only opens the window' (Until { (Seen) -and $again.HasExited })
Shot 5-again
Check 'starts with Windows' ((Ask 'startup' '{"on":true}').startup -and (Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run').IdleRelay -like '*-background')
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
# Install, update and remove, with a build that has a version of its own. The files go where they go for everybody.
$folder = Join-Path $env:TEMP ('relay' + (Get-Random))
$arguments = @('-config', $folder, '-site', 'http://127.0.0.1:18811', '-updates', 'http://127.0.0.1:18811/releases')
$installed = "$env:LOCALAPPDATA\Programs\IdleRelay\IdleRelay.exe"
$link = "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\IdleRelay.lnk"
$apps = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\IdleRelay'
$p = Start-Process $Old $arguments -PassThru
Check 'the older one starts' (Until { (Seen) -and (Test-Path "$folder\config.json") })
$secret = (Get-Content "$folder\config.json" | ConvertFrom-Json).page
Ask 'pair' '{"code":"AAAAA-AAAAA"}' | Out-Null
Start-Sleep 3
Check 'installs itself, and the installed one runs' (Until { (Ask 'status').installed })
Check 'its window is open' (Until { Seen })
Check 'an entry in the Start menu' ((Test-Path $link) -and (New-Object -ComObject WScript.Shell).CreateShortcut($link).TargetPath -eq $installed)
Check 'an entry under Apps' ((Get-ItemProperty $apps).DisplayVersion -eq '1.0.0')
Start-Sleep 3
Shot 8-installed
$again = Start-Process $Old $arguments -PassThru
Check 'the download opened again only opens the installed one' (Until { $again.HasExited -and (Ask 'status').installed })
Ask 'quit' '{}' | Out-Null
Start-Sleep 3
Start-Process $installed ($arguments + '-background')
$updated = $false
foreach ($i in 1..180) { try { if ((Ask 'status').version -eq '9.9.9') { $updated = $true; break } } catch {}; Start-Sleep 1 }
Check 'it updates by itself in the tray' $updated
Check 'still in the tray and connected' (Until { -not (Seen) -and (Ask 'status').state -eq 'on' })
Check 'Apps shows the new version' (Until { (Get-ItemProperty $apps).DisplayVersion -eq '9.9.9' })
Check 'nothing left over' (Until { @(Get-ChildItem -Force (Split-Path $installed)).Count -eq 1 })
Shot 9-updated
Ask 'uninstall' '{}' | Out-Null
Check 'removed, with its settings' (Until { -not (Test-Path (Split-Path $installed)) -and -not (Test-Path $link) -and -not (Test-Path $apps) -and -not (Test-Path "$folder\config.json") })
if ($failed) { exit 1 }
