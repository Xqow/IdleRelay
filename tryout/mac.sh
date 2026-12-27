#!/bin/bash
# Tries the real app on a real Mac and takes pictures: tryout/mac.sh <IdleRelay.app>
folder=$(mktemp -d) failed=0; mkdir -p shots
start() { "$1/Contents/MacOS/IdleRelay" -config "$folder" -site http://127.0.0.1:18811 "${@:2}" 2>> "$folder/log" & pid=$!; }
ask() { curl -s -m 20 -H "X-Secret: $secret" ${2:+-d "$2"} "http://127.0.0.1:47826/api/$1"; }
check() { if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; failed=1; fi; }
start "$1"; sleep 6; secret=$(python3 -c "import json;print(json.load(open('$folder/config.json'))['page'])")
check 'it runs' 'kill -0 $pid'; check 'a window of its own' '[[ $(ask status) == *\"window\":true* ]]'; screencapture -x shots/1-new.png
ask pair '{"code":"AAAAA-AAAAA"}' > /dev/null; sleep 3; check connected '[[ $(ask status) == *\"state\":\"on\"* ]]'; screencapture -x shots/2-connected.png
ask pair '{"code":"BBBBB-BBBBB"}' > /dev/null; sleep 3; check 'a second person' '[[ $(ask status | grep -o "\"state\":\"on\"" | wc -l) -eq 3 ]]'; screencapture -x shots/2-two.png
views() { pgrep -f com.apple.WebKit.WebContent | wc -l; }; memory() { footprint -p $pid 2>/dev/null | grep -o 'Footprint: [0-9]* [KM]B' | head -1; }
open=$(views); echo "      window open: $(memory) and $open web processes"
osascript -e 'tell application "System Events" to click button 1 of window 1 of process "IdleRelay"'; sleep 3; check 'the red button only asks' 'kill -0 $pid'; screencapture -x shots/2-close.png
ask tray '{}' > /dev/null; sleep 2; check 'only in the menu bar, still running' 'kill -0 $pid && [[ $(ask status) == *\"state\":\"on\"* ]]'; screencapture -x shots/3-menubar.png
sleep 18; echo "      in the menu bar: $(memory) and $(views) web processes"; check 'the page is gone from memory' '[ $(views) -lt $open ]'
ask open '{}' > /dev/null; sleep 4; check 'and comes back' '[ $(views) -eq $open ]'; screencapture -x shots/4-again.png
ask quit '{}' > /dev/null; sleep 3; check quits '! kill -0 $pid 2>/dev/null'
start "$1" -background; sleep 4; check 'started in the menu bar' 'kill -0 $pid'; screencapture -x shots/5-background.png; ask quit '{}' > /dev/null; sleep 3; check 'quits again' '! kill -0 $pid 2>/dev/null'
cat "$folder/log"; exit $failed
