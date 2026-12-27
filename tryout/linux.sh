#!/bin/bash
# Installs, updates and removes the real program in an empty home folder: tryout/linux.sh <older program>
# The website of tryout/site.go runs with a folder that holds version 9.9.9.
home=$(mktemp -d) failed=0; export HOME=$home XDG_CONFIG_HOME=$home/.config XDG_DATA_HOME=$home/.local/share DISPLAY=
old=$(realpath "$1"); installed=$home/.local/bin/idle-relay
args=(-site http://127.0.0.1:18811 -updates http://127.0.0.1:18811/releases)
ask() { curl -s -m 20 -H "X-Secret: $secret" ${2:+-d "$2"} "http://127.0.0.1:47826/api/$1"; }
check() { if eval "$2"; then echo "ok    $1"; else echo "FAIL  $1"; failed=1; fi; }
until_() { for _ in $(seq ${2:-40}); do eval "$1" && return; sleep 0.5; done; return 1; }
"$old" "${args[@]}" 2>> "$home/log" & sleep 1
secret=$(python3 -I -c 'import json,sys;print(json.load(open(sys.argv[1]))["page"])' "$home/.config/idle-relay/config.json")
check 'runs, not installed' '[[ $(ask status) == *\"installed\":false* ]]'
ask pair '{"code":"AAAAA-AAAAA"}' > /dev/null
ask install '{}' > /dev/null
check 'installed, and the installed one runs' 'until_ "[[ \$(ask status) == *\\\"installed\\\":true* ]]"'
check 'an entry in the menu' '[ -f $home/.local/share/applications/idle-relay.desktop ] && [ -x $installed ]'
check 'the connection stays' 'until_ "[[ \$(ask status) == *\\\"state\\\":\\\"on\\\"* ]]"'
check 'it updates by itself' 'until_ "[[ \$(ask status) == *\\\"version\\\":\\\"9.9.9\\\"* ]]" 200'
check 'still connected after it' 'until_ "[[ \$(ask status) == *\\\"state\\\":\\\"on\\\"* ]]"'
check 'the new program is installed, nothing left over' '[ "$($installed -version)" = 9.9.9 ] && [ "$(ls -A $home/.local/bin)" = idle-relay ]'
ask uninstall '{}' > /dev/null
check 'removed with its settings' 'until_ "[ ! -e \$installed ] && [ ! -e \$home/.config/idle-relay ] && [ ! -e \$home/.local/share/applications/idle-relay.desktop ]"'
check 'and not running' 'until_ "! curl -s -m 2 http://127.0.0.1:47826/ > /dev/null"'
[ $failed = 0 ] || cat "$home/log"; exit $failed
