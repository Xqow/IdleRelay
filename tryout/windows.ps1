# Tries the real program on a real Windows desktop and takes pictures: tryout\windows.ps1 <program>
param($Program)
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force shots | Out-Null
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type 'using System; using System.Runtime.InteropServices; using System.Text;
public class W { [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string t); [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h); [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l); }'
$folder = Join-Path $env:TEMP ('relay' + (Get-Random))
$failed = $false
function Shot($name) { $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds; $i = New-Object System.Drawing.Bitmap $b.Width, $b.Height; [System.Drawing.Graphics]::FromImage($i).CopyFromScreen(0, 0, 0, 0, $i.Size); $i.Save("$pwd\shots\$name.png") }
function Until($test) { foreach ($i in 1..60) { try { if (& $test) { return $true } } catch {}; Start-Sleep -Milliseconds 500 }; $false }
function Check($what, $ok) { if ($ok) { "ok    $what" } else { "FAIL  $what"; $script:failed = $true } }
function Seen { [W]::IsWindowVisible([W]::FindWindow('AfkRelayWindow', 'AfkRelay')) }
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
Start-Sleep 1
[W]::PostMessage([W]::FindWindow('AfkRelayWindow', 'AfkRelay'), 0x8001, 0, 0x202) | Out-Null
Start-Sleep 2
Check 'a click on the icon opens it' (Seen)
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
if ($failed) { exit 1 }
