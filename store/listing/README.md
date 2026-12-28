# What to fill in at Partner Center

The texts per language are in the files next to this one, and each one ends with the captions of six screenshots (1920 x 1080, with made-up players). The screenshots are not in the repository. Nothing is sent before a person has read it.

| Field | Value |
| --- | --- |
| Price | Free |
| Category | Entertainment |
| Privacy policy | `https://github.com/tvisgoodforyou/lanhalla-app/blob/main/PRIVACY.md` (the repository has to be public) |
| Website | `https://github.com/tvisgoodforyou/lanhalla-app` |
| Support contact | `https://github.com/tvisgoodforyou/lanhalla-app/issues` |
| Phone and address | leave empty |
| Copyright | Copyright (c) 2026 tvisgood4you |
| Additional license terms | `https://github.com/tvisgoodforyou/lanhalla-app/blob/main/LICENSE` |

## Age rating

Fill in the questionnaire truthfully. What matters here: people can send each other text, photos, videos and voice messages; the app has a way to block and report; players can see the place of the LAN party when the organiser fills it in; there are no purchases, gambling or advertising. The Random Wheel draws names and uses no money.

## Why runFullTrust

> Lanhalla is a desktop program (Win32) that runs a small web server on the PC of the organiser of a LAN party, so that phones and PCs on the same private network can join in a browser. It also starts MediaMTX, which is in the package, for the game view, and cloudflared, also in the package, when the organiser makes a temporary web address for players at home. It installs no driver or service and never asks for administrator rights.

## Notes for certification

> Lanhalla needs no account and no internet. Start it: a console window opens and the default browser shows the management page at http://localhost:8420/beheer. Choose a password and follow the wizard. The console window has to stay open; closing it stops the app.
>
> To see what players see, add a player, copy the code and open http://localhost:8420 in another browser window.
>
> Content from players stays on the PC of the organiser. The developer runs no server and cannot see it. Players can report messages, photos and videos to the organiser, who can delete them, and can block each other in the chat. The house rules are under More > House rules, and in Settings > General for the organiser.
>
> The package also has a small program for players, the game view (spelbeeld.exe). A link (lanhalla-game:) on the page for players opens it. It shares only a window that the player picks, and sends only to an address on the local network.
>
> The link "Buy me a coffee" opens the default browser. It is a voluntary donation through a third party, and the user gets nothing for it.
>
> A forgotten password: press Windows key + R and type: lanhalla -reset-password
