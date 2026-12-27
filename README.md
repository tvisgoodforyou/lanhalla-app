# lanhalla
Easy to use tool for organizing lanparties with many options like streaming, ladders, chat, notifications,etc

---

## Status

Work in progress. Version 0.15 runs one LAN party from one Windows PC: a setup wizard with your own logo and colours, invite codes with a QR code, signing up in advance (with a link, approval and a waiting list, or with a list from an online form), player profiles with a clan tag, photo and a status such as eating or sleeping, 1 on 1 and team matches, tournaments with groups and a knock-out, a live ladder, announcements, a chat (one-to-one and in groups, with photos, gifs, emoji, reactions and replies, and voice messages through the `https` address), buddies, an album with photos, short videos and memes, a guided tour, an about page, a random wheel (pick someone, make teams, draw secret names), ordering food and drinks together, sharing costs (who paid what, and who still owes whom), LAN Bingo with your own tasks, secret achievements, awards that everyone votes for, a Wall of Shame with funny blunders, a new edition every weekend or year with a Hall of Fame, several admins, joining from home, the game of one or two players on the big screen and in a broadcast to Twitch and YouTube, switching by itself, a big screen, links for OBS Studio and streams on YouTube and Twitch, several at once. In Dutch, English, French, German and Spanish, with a night mode. Everyone picks one of three styles on their own device: Soft (the default), Clean or Arena, and can swap the colours of the organisation for one of ten ready-made combinations.

Players install nothing for this. They open the app in the browser of their phone or PC, on the same network as the organiser's PC. That works without internet. Players at home can join through an encrypted web address, if the organiser sets that up: see [VAN-THUIS-UIT.txt](packaging/VAN-THUIS-UIT.txt) (Dutch and English). Every organisation can also let people log in with Google or Discord, with its own keys and without changing any code: **Settings** shows the steps.

Through that address, players can also turn on notifications for a locked phone. On an iPhone, Lanhalla first has to be added to the Home Screen.

The main organiser can also let lamps react to results, under **Settings > Connections**. That works with a Philips Hue Bridge (with every lamp that joined it, also from IKEA, Innr and other Zigbee brands), an IKEA Dirigera hub (not officially supported by IKEA) and Home Assistant, which covers other brands and Matter. Lanhalla cannot talk to Matter lamps or Google Home directly.

People can sign up before the LAN party, under **Players > Signing up in advance**. With the `https` address, they do that through a link. Without it, use an online form such as Google Forms and load the answers as CSV. [LEESMIJ.txt](packaging/LEESMIJ.txt) has the steps (Dutch and English).

Lanhalla can post results, tournament winners and announcements in a Discord channel. That is off until the main organiser enters the link of a webhook in **Settings**, and needs internet on the server PC.

Players can show their game, under **More > My game view**. They download a small program there, open it and pick the window of their game; nothing is installed. The organiser turns it on under **Stream and screen**, where Lanhalla shows who is on screen, switches between players and can pass one OBS broadcast on to both Twitch and YouTube. [MediaMTX](https://github.com/bluenviron/mediamtx) (MIT licence) handles the pictures and comes along in the folder `spelbeeld`.

Ideas for later that are not built yet are in [docs/wensen.md](docs/wensen.md) (Dutch).

## Use it on Windows

1. Unzip `lanhalla-windows.zip` and double-click `lanhalla.exe`. Your browser opens by itself.
2. Allow access on **private networks** when Windows Firewall asks. Without it, phones cannot connect.
3. Choose a password and follow the wizard.

Keep the black window open during the LAN party. The data is in `%LOCALAPPDATA%\Lanhalla`. Forgot the password? Close Lanhalla and double-click `Wachtwoord vergeten.cmd`.

To stop, use *Stop Lanhalla* in the settings or close the black window; closing the browser does not stop it. To update, stop Lanhalla and unzip the new version. Your data stays.

For the place you can type anything, search for a town or address, or tap on a map. Searching and the map need internet and use [OpenStreetMap](https://www.openstreetmap.org/copyright), which is free and needs no key. To use another server, or to switch this off, put a file `map.json` in the data folder and start Lanhalla again. An empty address switches that part off:

```
{"search": "https://nominatim.openstreetmap.org", "tiles": "https://tile.openstreetmap.org/{z}/{x}/{y}.png"}
```

The rules of these services: [searching](https://operations.osmfoundation.org/policies/nominatim/) and [the map](https://operations.osmfoundation.org/policies/tiles/).

To erase a whole LAN party, with all players, chats and photos, open **Settings** in the management page. This cannot be undone.

Lanhalla makes a backup every half hour when something has changed, in `%LOCALAPPDATA%\Lanhalla\backups`. In **Settings** you can also choose a USB stick for it, make one yourself, and put one back.

## Build and test

You need [Go](https://go.dev/dl/) 1.27.5 or newer. There are no other tools to install.

```
go test ./...
go run .
GOOS=windows GOARCH=amd64 go build -trimpath -o lanhalla.exe .
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui" -o spelbeeld/spelbeeld.exe ./cmd/spelbeeld
```

For the game view, put `mediamtx.exe` of MediaMTX v1.23.0 in the folder `spelbeeld` too; [test.yml](.github/workflows/test.yml) has the address and the checksum. With `LANHALLA_MEDIAMTX` set to its path, the tests start it for real.

The server is in `internal/server`, the pages are in `web/static`. All texts are in `web/static/i18n.json`, one line per text with the five languages next to each other.

## Safety

See [SECURITY.md](SECURITY.md) for what is protected, what is not yet, and how to report a problem.
