# Lanhalla

Everything for your LAN party in one program: matches, tournaments, a live ladder, a chat, a photo album, a big screen and much more. It runs on one PC of the organiser, with Windows or Linux, or on a Raspberry Pi. Every organisation runs its own, with its own name, logo and colours. Free for everyone, for noncommercial use.

**[See Lanhalla in pictures](docs/in-pictures/README.md)** ([Nederlands](docs/in-pictures/nl/README.md)): every screen, who can do what, and what you need for it.

[![The management page of Lanhalla with matches, an announcement and the ladder](docs/in-pictures/img/a-matches.webp)](docs/in-pictures/README.md)

## What it does

| | |
|---|---|
| **Play** | Matches 1 on 1 and in teams, tournaments with groups and a knock-out, time trials, and a live ladder. The loser confirms the result. A list of game servers shows everyone where to play. |
| **Signing up** | In advance through a link, with approval and a waiting list, or with a list from an online form. Invite codes with a QR code. |
| **Together** | Chat one-to-one and in groups, with photos, gifs, emoji and voice messages. Buddies, a status such as eating or sleeping, a profile with a photo and clan tag. |
| **Around it** | Ordering food together, sharing costs, a random wheel, asking for music, and an album with photos, videos and memes. |
| **Fun** | A quiz with your own questions, LAN Bingo, a vote on the next game, predictions on matches, awards that everyone votes for, a Wall of Shame, secret achievements, a Hall of Fame over all editions, and a recap of the weekend to share as a file. |
| **Game view** | Players show their game on the big screen and in your broadcast, one at a time or two next to each other. Lanhalla switches by itself. No OBS needed for players. |
| **On screen** | A big screen for a TV or projector, links for OBS Studio, and streams on YouTube and Twitch, several at once. |
| **Connected** | Results in a Discord channel, lamps that react to results, and joining from home. All off until you turn them on. |
| **For everyone** | Dutch, English, French, German and Spanish. Three styles, ten colour combinations and a night mode. A guided tour for players and organisers. |

What you do not use, you can turn off: it then disappears from every menu.

New in 1.3.0: a quiz, predictions, a vote on the next game, time trials, asking for music, a recap of the weekend, and one list of what still waits for you. See [CHANGELOG.md](CHANGELOG.md).

## Good to know

Players install nothing for this. They open the app in the browser of their phone or PC, on the same network as the organiser's PC. That works without internet. Players at home can join through an encrypted web address, if the organiser turns that on, with one button or with an own domain: see [FROM-HOME.txt](packaging/FROM-HOME.txt). Every organisation can also let people log in with Google or Discord, with its own keys and without changing any code: **Settings** shows the steps.

Through that address, players can also turn on notifications for a locked phone. On an iPhone, Lanhalla first has to be added to the Home Screen.

The main organiser can also let lamps react to results, under **Settings > Connections**. That works with a Philips Hue Bridge (with every lamp that joined it, also from IKEA, Innr and other Zigbee brands), an IKEA Dirigera hub (not officially supported by IKEA) and Home Assistant, which covers other brands and Matter. Lanhalla cannot talk to Matter lamps or Google Home directly. Lamps that you use in Google Home can still join in through the bridge or hub they are linked to; the page explains how.

People can sign up before the LAN party, under **Players > Signing up in advance**. With the `https` address, they do that through a link. Without it, use an online form such as Google Forms and load the answers as CSV. [README.txt](packaging/README.txt) has the steps.

Lanhalla can post results, tournament winners and announcements in a Discord channel. That is off until the main organiser enters the link of a webhook in **Settings**, and needs internet on the server PC.

Players can show their game, under **More > My game view**. They open Lanhalla from the Microsoft Store there, or download a small program that needs no installation, and pick the window of their game. The organiser turns it on under **Stream and screen**, where Lanhalla shows who is on screen, switches between players and can pass one OBS broadcast on to both Twitch and YouTube. [MediaMTX](https://github.com/bluenviron/mediamtx) (MIT licence) handles the pictures and comes along in the folder `spelbeeld`.

What happens with personal data is in [PRIVACY.md](PRIVACY.md).

Ideas for later that are not built yet are in [docs/ideas.md](docs/ideas.md).

## Use it on Windows

**[Install Lanhalla from the Microsoft Store](https://apps.microsoft.com/detail/9PB8N7RMPRRM)**. It is free, and Windows gives no warning. Open it, choose a password and follow the wizard. Removing the app also erases its data, so make a backup first.

Or use it without installing:

1. Download `lanhalla-windows.zip` from [Releases](https://github.com/tvisgoodforyou/lanhalla-app/releases/latest), unzip it and double-click `lanhalla.exe`. Your browser opens by itself. Windows gives a warning at the first start, because the zip has no digital signature.
2. Allow access on **private networks** when Windows Firewall asks. Without it, phones cannot connect.
3. Choose a password and follow the wizard.

The guide in the download is [README.txt](packaging/README.txt), and in Dutch [LEESMIJ.txt](packaging/LEESMIJ.txt).

Keep the black window open during the LAN party. Lanhalla keeps the PC awake for as long as it runs, also when the PC is locked. It cannot stop the sleep of a closed lid, and on battery many laptops still go to sleep: plug it in. The data is in `%LOCALAPPDATA%\Lanhalla`. Forgot the password? Close Lanhalla and double-click `Forgot password.cmd`. In the version from the Store, [both are different](docs/store.md).

To stop, use *Stop Lanhalla* in the settings or close the black window; closing the browser does not stop it. To update, stop Lanhalla and unzip the new version. Your data stays. An older version cannot open it any more after that, so make a backup first.

## Use it on Linux

For a PC with a 64-bit Intel or AMD processor, or any Raspberry Pi. On an older Pi, Lanhalla shows what is too much for that model and offers to turn it off. There is nothing to install.

1. Download `lanhalla-linux.tar.gz`, or `lanhalla-raspberry-pi.tar.gz` for a Raspberry Pi, from [Releases](https://github.com/tvisgoodforyou/lanhalla-app/releases/latest) and unpack it.
2. Open a terminal in the folder `lanhalla` and type `./lanhalla`, without `sudo`. Your browser opens by itself.
3. If this PC has a firewall, open TCP port 8420 for your own network. The guide in the download, [README.txt](linux/README.txt) ([LEESMIJ.txt](linux/LEESMIJ.txt) in Dutch), has the commands, and explains how to run Lanhalla on a server without a screen.

Stop it with *Stop Lanhalla* in the settings or Ctrl+C in the terminal. The data is in `~/.config/Lanhalla`. Forgot the password? Stop Lanhalla and type `./lanhalla -reset-password`.

Players can join from Linux in their browser. The program to show their game is only for Windows.

## The map, erasing and backups

For the place you can type anything, search for a town or address, or tap on a map. Searching and the map need internet and use [OpenStreetMap](https://www.openstreetmap.org/copyright), which is free and needs no key. To use another server, or to switch this off, put a file `map.json` in the data folder and start Lanhalla again. An empty address switches that part off:

```
{"search": "https://nominatim.openstreetmap.org", "tiles": "https://tile.openstreetmap.org/{z}/{x}/{y}.png"}
```

The rules of these services: [searching](https://operations.osmfoundation.org/policies/nominatim/) and [the map](https://operations.osmfoundation.org/policies/tiles/).

To erase a whole LAN party, with all players, chats and photos, open **Settings** in the management page. This cannot be undone. Your organisation, password and other admins stay.

To erase those too, use **Settings > General > Start all over**. Lanhalla then starts like the first time. Only the main organiser can do this. The version from the Store does not erase data that is still there from the version from the zip.

Lanhalla makes a backup every half hour when something has changed, in the folder `backups` of the data. In **Settings** you can also choose a USB stick for it, make one yourself, and put one back.

## Build and test

You need [Go](https://go.dev/dl/) 1.27.5 or newer. There are no other tools to install.

```
go test ./...
go run .
GOOS=windows GOARCH=amd64 go build -trimpath -o lanhalla.exe .
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui" -o spelbeeld/spelbeeld.exe ./cmd/spelbeeld
```

`linux/build.sh 1.3.0 dist/lanhalla-linux.tar.gz` makes the whole download for Linux. With `pi` behind it, it is the one for a Raspberry Pi.

For the game view, put `mediamtx.exe` of MediaMTX v1.23.0 in the folder `spelbeeld` too; [test.yml](.github/workflows/test.yml) has the address and the checksum. With `LANHALLA_MEDIAMTX` set to its path, the tests start it for real.

For a temporary address, put `cloudflared.exe` (on Linux `cloudflared`) in the folder `tunnel` next to Lanhalla; [test.yml](.github/workflows/test.yml) has the address and the checksum. With `LANHALLA_CLOUDFLARED` set to its path, the tests make a real address.

The server is in `internal/server`, the pages are in `web/static`. All texts are in `web/static/i18n.json`, one line per text with the five languages next to each other.

How to add a part is in [docs/building.md](docs/building.md). What changed in each version is in [CHANGELOG.md](CHANGELOG.md).

## Safety

See [SECURITY.md](SECURITY.md) for what is protected, what is not yet, and how to report a problem.

## Licence

[PolyForm Noncommercial 1.0.0](LICENSE). In short: you may use, change and share Lanhalla for free, as long as it is not for a commercial purpose. The code is public to read, but this is not an open source licence. The text of the licence itself is what counts.

The software and fonts inside Lanhalla have their own licences: see [LICENCES.txt](packaging/LICENCES.txt).
