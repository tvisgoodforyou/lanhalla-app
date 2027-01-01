# What has been tested, and what has not

As of version 1.3.0.

## Tested

- All automatic tests, on Linux and Windows. On Windows and Linux the real program also starts and stops, and the package for the Microsoft Store is installed, used and removed.
- A whole LAN party in a real browser, with made-up players: from the wizard to a new edition, on phone size, PC and big screen, in five languages and three styles.
- Updating an old version (0.9) while keeping all data.
- Making a backup and putting it back, erasing a LAN party, starting all over, and turning every part on and off.
- For real, by the organiser of a LAN party: playing and joining on an Android phone, full screen there and typing in the chat with the keyboard open, the quiz, the other new parts of 1.3.0, and a second PC on the same network that does not start.

## Tested only with imitations

Try these yourself before you rely on them:

- The game view of players: sharing a window on a real Windows PC, with real games and their anti-cheat. Try each game before the LAN party.
- Broadcasting through OBS to Twitch and YouTube at once
- The version for Linux on the PC of an organiser, with its desktop, its firewall and phones that join
- A real Raspberry Pi. The 64-bit program was used on an ARM server of GitHub, the 32-bit program on an imitated processor of the first Pi. What each model can handle is an estimate.
- Staying awake. The automatic tests check that Windows and systemd got the request, and an imitation of the desktops of Linux too. No real PC was left alone until it would have gone to sleep.
- One Lanhalla per network, on other networks than the one it was tried on, and with version 1.2.0 as the first one. That was tested in an imitated network on Linux.
- iPhone and iPad
- Full screen on other phones and browsers than Chrome on Android
- OBS Studio
- A phone that joins the version from the Microsoft Store
- The quiz with many phones at once
- From home, through a real Cloudflare tunnel with your own domain
- A phone at somebody's home on a temporary address. A program did log in through a real one, on GitHub. In December 2026 Cloudflare often took many minutes to publish a new address.
- Logging in with Google or Discord
- Notifications on a locked phone
- Messages in Discord
- Lamps: Philips Hue, IKEA and Home Assistant
- The map and the search of OpenStreetMap
- Real live streams from YouTube and Twitch
- A list from Google Forms
