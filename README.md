# IdleRelay

A small program for [IdleClient](https://idle.xfirebox.net). While it runs on your PC, your Minecraft accounts there join their servers from your home internet connection. Servers see your own IP address.

It does nothing else, and you can read here how.

## Start it

On IdleClient, press "Add connection", then "My own internet". You get a download and a code. Open the download; it installs itself.

| Computer | File | Start |
|---|---|---|
| Windows | `idle-relay-windows.exe` | Open it. If Windows says "Windows protected your PC": "More info", then "Run anyway" |
| Mac (macOS 12 and newer) | `idle-relay-mac.zip` | Unpack it and open IdleRelay. If macOS refuses: System Settings, Privacy & Security, "Open Anyway" |
| Linux | `idle-relay-linux` | `chmod +x idle-relay-linux && ./idle-relay-linux` |
| Raspberry Pi | `idle-relay-pi`, or `idle-relay-pi-32bit` | `chmod +x idle-relay-pi && ./idle-relay-pi -headless -code AAAAA-AAAAA` |

The warnings come because the files are not signed; a certificate costs money every year. `SHA256SUMS` in each release has the checksums, and you can build it yourself.

## Install, update, remove

**Install** happens by itself when you open the download: the program copies itself to where your programs are, without administrator rights, and opens from there. You can delete the download afterwards. `-portable` runs it without installing.

| Computer | Where it goes | You find it | Remove it |
|---|---|---|---|
| Windows | `%LocalAppData%\Programs\IdleRelay` | Start menu | Settings, Apps, or "Remove IdleRelay" in it |
| Mac | `/Applications`, or `~/Applications` | Launchpad, Spotlight | "Remove IdleRelay" in it |
| Linux | `~/.local/bin/idle-relay` | the menu of your desktop | "Remove IdleRelay" in it, or `idle-relay -uninstall` |

Without a screen, `-install` and `-uninstall` do the same as the buttons.

**Updates** come by themselves. Click Updates next to the version to open the Updates page: see your current version, check for updates by hand, install an update, or toggle automatic updates. With automatic updates on, it checks GitHub at startup, every 30 minutes and within 30 seconds of a release notice from IdleClient. It retries failed checks and downloads after 2, 4, 8, 16 and then 30 minutes. It checks the download against the release's checksums, and starts it once before taking the place of the old one. A restart happens when nothing is open and you are not looking at the window, or after a day at most; accounts that are on then join again. With automatic updates off, no automatic checks run at all, and you can still check and update by hand. The checksums come from the same release as the files: whoever can publish a release here can change what runs on your computer.

Versions up to 2.2.0 cannot update: get the newest download once.

## Share it

Several people can use one computer. Each opens their own IdleClient, makes a code there with "Add connection", "My own internet", and sends it to you. In IdleRelay, press "Add another person" and put it in; without a window, start it once with `-headless -code`. All their accounts then join from your IP address. You see who has what open and can disconnect each of them.

A server that bans your IP address bans everybody who uses it, so only add people you trust.

## You decide when it runs

If the control connection to IdleClient breaks, active games can keep running while it reconnects for up to a minute. A lost game connection or a server timeout still requires a rejoin.

- **The window** shows whether you are connected, how many accounts use it, everything that is open right now, and what happened before.
- **Pause** closes everything at once, and nothing gets through until you resume. It stays paused after a restart.
- **Minimize to tray** (on a Mac: keep in the menu bar) closes the window and goes on working. The icon is there as long as the program runs; click it to open the window, right-click it to pause or quit. On Windows 11 it can be behind the small arrow next to the clock.
- **The X** never decides for you: it asks whether to minimize or to quit.
- **Start with this computer** is off until you turn it on.
- **Switching off is fine.** When you quit, shut down or put the computer to sleep, IdleRelay tells IdleClient first, so you get no warning that the connection is broken. You get one when it disappears without a word, like when your internet goes down.

On Linux it opens a page in your browser instead of a window. Closing that page does not stop the program, "Quit" does. Nobody but you can open the page. For a computer without a screen use `-headless`; `-pause` and `-resume` do the same there. `-help` lists the rest.

Every version is tried on real Windows and Mac desktops before it is released, see `tryout/`.

## Local Minecraft detection (opt-in)

Off by default. While it is off, none of the detection code runs: no process checks, no timers, no goroutines, and no extra messages.

If you turn it on under **Local Minecraft**, IdleRelay checks only running Java processes owned by your user via native OS APIs (`NtQueryInformationProcess` with `PROCESS_QUERY_LIMITED_INFORMATION` on Windows, `libproc` and `sysctl` on macOS, `/proc` on Linux—no shell commands, no memory reading, no admin rights, no launcher token files). It extracts only the Minecraft Java player name (explicitly skipping `--accessToken` and zeroing buffers immediately) and sends only that player name to IdleClient so auto-reconnect pauses while you play locally, then waits your chosen delay (default 60 seconds) after you close the game. Works with the official launcher, Modrinth, CurseForge, Prism Launcher, MultiMC, and similar Java launchers. Bedrock Edition does not expose the signed-in account cleanly without reading protected system data, so IdleRelay does not detect it.

## What it lets through

The website asks for connections, and these rules in [rules.go](rules.go) decide. Nothing the website sends can change them.

- **Only Minecraft.** The first bytes of a connection must be those of the Minecraft protocol, Java or Bedrock; that includes the two web requests (`/v1/join`) with which newer Bedrock servers are asked and joined. Where a server wants those encrypted, IdleRelay does the encrypting, so it can still read what it sends. The one exception is `sessionserver.mojang.com`, which Java accounts ask whether they may join.
- **Only the internet.** Private and local addresses, this computer and your own public address are refused. It cannot reach your router, printer or other computers.
- **Only the people you connected.** The website only asks for connections of the users whose codes you put in. It connects to one website and shows one token for each of them, which can do nothing else.
- **Only outwards.** It opens no port. Nothing on the internet can connect to your computer through it.

Apart from the program itself (see above), it writes one file, `config.json` in the settings folder of your user, readable only by you: for each connection its token, its name and whose it is, and whether IdleRelay is paused and updates by itself. It talks to one more address than the website: GitHub, for updates. On Windows, WebView2, which draws the window, keeps its own files in `%LocalAppData%\idle-relay`. "Disconnect" removes the token here and on the website.

## What it needs

In the tray, or minimized, it is one small process. The window itself is drawn by the browser engine that comes with the system (WebView2, WebKit), which takes far more memory than the program. So that part ends 15 seconds after you put the window away, and comes back when you open it. Nothing is asked over and over: the window and the icon hear of changes when there are some.

## Build it

Go 1.27. The only packages from others are [go-webview2](https://github.com/jchv/go-webview2) and Go's own `x/sys`, both only for the window on Windows. The Mac app has to be built on a Mac.

```
go test ./...
./build.sh 2.0.0    # the files of a release, into dist/
```

A tag like `v2.0.0` builds, tries out and releases everything by itself. Write `NOTES.md` first. IdleClient always links to the newest release, so the names of the files have to stay.

## License

The fonts Fredoka and Nunito are under the SIL Open Font License, see `assets/`.

[MIT](LICENSE). Not an official Minecraft product, not approved by or associated with Mojang or Microsoft.
