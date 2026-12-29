#!/bin/bash
# Tries the real app on a real Mac and takes pictures: tryout/mac.sh <IdleRelay.app> <older app>
# The website of tryout/site.go runs with a folder that holds version 9.9.9.
folder=$(mktemp -d) failed=0; mkdir -p shots
start() { "$1/Contents/MacOS/IdleRelay" -portable -config "$folder" -site http://127.0.0.1:18811 "${@:2}" 2>> "$folder/log" & pid=$!; }
ask() { curl -s -m 20 -H "X-Secret: $secret" ${2:+-d "$2"} "http://127.0.0.1:47826/api/$1"; }
check() { if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; failed=1; fi; }
start "$1"; sleep 6; secret=$(python3 -c "import json;print(json.load(open('$folder/config.json'))['page'])")
check 'it runs' 'kill -0 $pid'; check 'a window of its own' '[[ $(ask status) == *\"window\":true* ]]'; screencapture -x shots/1-new.png
ask pair '{"code":"AAAAA-AAAAA"}' > /dev/null; sleep 3; check connected '[[ $(ask status) == *\"state\":\"on\"* ]]'; check 'local off by default' '[[ $(ask status) == *\"on\":false* ]]'; screencapture -x shots/2-connected.png
ask view '{"view":"updates"}' > /dev/null; sleep 2; screencapture -x shots/2-updates.png
ask view '{"view":"main"}' > /dev/null; sleep 1
ask pair '{"code":"BBBBB-BBBBB"}' > /dev/null; sleep 3; check 'a second person' '[[ $(ask status | grep -o "\"state\":\"on\"" | wc -l) -eq 3 ]]'; screencapture -x shots/2-two.png
memory() { footprint -p $pid 2>/dev/null | grep -o 'Footprint: [0-9]* [KM]B' | head -1; }
# The web processes of our window. Other programs on this Mac have some too, which come and go, so macOS is asked who each one belongs to.
views() { python3 - $pid $(pgrep -f com.apple.WebKit.WebContent) <<'END'
import ctypes, sys
owner = ctypes.CDLL(None).responsibility_get_pid_responsible_for_pid
app, *pages = map(int, sys.argv[1:])
print(sum(owner(page) == owner(app) for page in pages))
END
}
all() { pgrep -f com.apple.WebKit.WebContent | wc -l | tr -d ' '; }
open=$(views); echo "      window open: $(memory) and $open web processes, $(all) on this Mac"; check 'the page is a process of its own' '[ $open -ge 1 ]'
osascript -e 'tell application "System Events" to click button 1 of window 1 of process "IdleRelay"'; sleep 3; check 'the red button only asks' 'kill -0 $pid'; screencapture -x shots/2-close.png
ask tray '{}' > /dev/null; sleep 2; check 'only in the menu bar, still running' 'kill -0 $pid && [[ $(ask status) == *\"state\":\"on\"* ]]'; screencapture -x shots/3-menubar.png
sleep 18; echo "      in the menu bar: $(memory) and $(views) web processes, $(all) on this Mac"; check 'the page is gone from memory' '[ $(views) -eq 0 ]'
ask open '{}' > /dev/null; sleep 4; check 'and comes back' '[ $(views) -eq $open ]'; screencapture -x shots/4-again.png
ask quit '{}' > /dev/null; sleep 3; check quits '! kill -0 $pid 2>/dev/null'
start "$1" -background; sleep 4; check 'started in the menu bar' 'kill -0 $pid'; screencapture -x shots/5-background.png; ask quit '{}' > /dev/null; sleep 3; check 'quits again' '! kill -0 $pid 2>/dev/null'
# Install, update and remove, with a build that has a version of its own.
until_() { for _ in $(seq ${2:-40}); do eval "$1" && return; sleep 1; done; return 1; }
rm -rf "$folder"/*; installed=/Applications/IdleRelay.app
"$2/Contents/MacOS/IdleRelay" -config "$folder" -site http://127.0.0.1:18811 -updates http://127.0.0.1:18811/releases 2>> "$folder/log" & sleep 10; secret=$(python3 -c "import json;print(json.load(open('$folder/config.json'))['page'])")
ask pair '{"code":"AAAAA-AAAAA"}' > /dev/null; sleep 3
check 'installs itself, and the installed one runs' 'until_ "[[ \$(ask status) == *\\\"installed\\\":true* ]]"'
check 'in Applications' '[ -x $installed/Contents/MacOS/IdleRelay ]'; sleep 3; screencapture -x shots/7-installed.png
ask quit '{}' > /dev/null; sleep 3; /usr/bin/open -n $installed --args -config "$folder" -site http://127.0.0.1:18811 -updates http://127.0.0.1:18811/releases -background
check 'it updates by itself' 'until_ "[[ \$(ask status) == *\\\"version\\\":\\\"9.9.9\\\"* ]]" 180'
check 'still connected after it' 'until_ "[[ \$(ask status) == *\\\"state\\\":\\\"on\\\"* ]]"'
check 'nothing left over' 'until_ "[ \$(ls -A /Applications | grep -c IdleRelay) = 1 ]"'; screencapture -x shots/8-updated.png
ask uninstall '{}' > /dev/null
check 'removed, with its settings' 'until_ "[ ! -e $installed ] && [ ! -e \"$folder/config.json\" ]"'
cat "$folder/log"; exit $failed
