# AfkRelay

A small program for [IdleClient](https://afk.xfirebox.net). While it runs on your PC, your Minecraft accounts there join their servers from your home internet connection. Servers see your own IP address.

It does nothing else, and you can read here how.

## Start it

On IdleClient, press "Add connection", then "My own internet". You get a download and a code.

| Computer | File | Start |
|---|---|---|
| Windows | `afk-relay-windows.exe` | Open it. If Windows says "Windows protected your PC": "More info", then "Run anyway" |
| Mac (macOS 12 and newer) | `afk-relay-mac.zip` | Unpack it and open AfkRelay. If macOS refuses: System Settings, Privacy & Security, "Open Anyway" |
| Linux | `afk-relay-linux` | `chmod +x afk-relay-linux && ./afk-relay-linux` |
| Raspberry Pi | `afk-relay-pi`, or `afk-relay-pi-32bit` | `chmod +x afk-relay-pi && ./afk-relay-pi -headless -code AAAAA-AAAAA` |

The warnings come because the files are not signed; a certificate costs money every year. `SHA256SUMS` in each release has the checksums, and you can build it yourself.

## You decide when it runs

- **The window** shows whether you are connected, how many accounts use it, everything that is open right now, and what happened before.
- **Pause** closes everything at once, and nothing gets through until you resume. It stays paused after a restart.
- **Minimize to tray** (on a Mac: keep in the menu bar) closes the window and goes on working. The icon is there as long as the program runs; click it to open the window, right-click it to pause or quit. On Windows 11 it can be behind the small arrow next to the clock.
- **The X** never decides for you: it asks whether to minimize or to quit.
- **Start with this computer** is off until you turn it on.

On Linux it opens a page in your browser instead of a window. Closing that page does not stop the program, "Quit" does. Nobody but you can open the page. For a computer without a screen use `-headless`; `-pause` and `-resume` do the same there. `-help` lists the rest.

Every version is tried on real Windows and Mac desktops before it is released, see `tryout/`.

## What it lets through

The website asks for connections, and these rules in [rules.go](rules.go) decide. Nothing the website sends can change them.

- **Only Minecraft.** The first bytes of a connection must be those of the Minecraft protocol, Java or Bedrock. The one exception is `sessionserver.mojang.com`, which Java accounts ask whether they may join.
- **Only the internet.** Private and local addresses, this computer and your own public address are refused. It cannot reach your router, printer or other computers.
- **Only your accounts.** The website only asks for connections of the user who made the code. It connects to one website and shows a token that can do nothing else.
- **Only outwards.** It opens no port. Nothing on the internet can connect to your computer through it.

It writes one file, `config.json` in the settings folder of your user, readable only by you: the token, the name and whether it is paused. On Windows, WebView2, which draws the window, keeps its own files in `%LocalAppData%\afk-relay`. "Disconnect for good" removes the token here and on the website.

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
