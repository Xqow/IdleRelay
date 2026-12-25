# AfkRelay

A small program for [AfkConsole](https://afk.xfirebox.net). While it runs on your PC, your Minecraft accounts there join their servers from your home internet connection. Servers see your own IP address.

It does nothing else, and you can read here how.

## Start it

On AfkConsole, press "Add connection", then "My own internet". You get a download and a code.

| Computer | File | Start |
|---|---|---|
| Windows | `afk-relay-windows.exe` | Open it. If Windows says "Windows protected your PC": "More info", then "Run anyway" |
| Mac | `afk-relay-mac.zip` | Unpack it and open it. If macOS refuses: System Settings, Privacy & Security, "Open Anyway" |
| Linux | `afk-relay-linux` | `chmod +x afk-relay-linux && ./afk-relay-linux` |
| Raspberry Pi | `afk-relay-pi`, or `afk-relay-pi-32bit` | `chmod +x afk-relay-pi && ./afk-relay-pi -headless -code AAAAA-AAAAA` |

The warnings come because the files are not signed; a certificate costs money every year. `SHA256SUMS` in each release has the checksums, and you can build it yourself.

It opens a page in your browser with everything that is connected right now, a **pause** button that closes all of it at once, and a switch to start it together with the computer. Nobody but you can open that page. For a computer without a screen use `-headless`; `-pause` and `-resume` do the same there. `-help` lists the rest.

Tested on Linux. The Windows and Mac versions are built from the same code but have not been tried on many computers yet.

## What it lets through

The website asks for connections, and these rules in [rules.go](rules.go) decide. Nothing the website sends can change them.

- **Only Minecraft.** The first bytes of a connection must be those of the Minecraft protocol, Java or Bedrock. The one exception is `sessionserver.mojang.com`, which Java accounts ask whether they may join.
- **Only the internet.** Private and local addresses, this computer and your own public address are refused. It cannot reach your router, printer or other computers.
- **Only your accounts.** The website only asks for connections of the user who made the code. It connects to one website and shows a token that can do nothing else.
- **Only outwards.** It opens no port. Nothing on the internet can connect to your computer through it.

It writes one file, `config.json` in the settings folder of your user, readable only by you: the token, the name and whether it is paused. "Disconnect for good" removes the token here and on the website.

## Build it

Go 1.27, no other packages.

```
go test ./...
./build.sh 1.0.0    # all files of a release, into dist/
```

## License

[MIT](LICENSE). Not an official Minecraft product, not approved by or associated with Mojang or Microsoft.
