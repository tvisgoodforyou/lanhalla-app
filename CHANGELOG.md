# Changes

## 1.3.0

**Before you update:** make a backup in Settings and download it. Version 1.2.0 cannot open the data any more once 1.3.0 has started with it.

- **One Lanhalla per network**: when another Lanhalla already runs on the network, a second one says where and does not start, before it touches any data. It finds older versions too. It is a help against a mistake, so the organiser can still start anyway. It looks only when Lanhalla starts.
- **For you**: the page *Now* has one short list of what still waits for you: a vote, an order for food, a match to predict or money to pay. Results of the Random Wheel are there too, until you had a look. Nothing to do means no list. The number on the tab *Now* shows on every page how much there is.
- **Full screen on the phone**: on Android the address bar of the browser goes away with the first tap, also on the local network. It stays on a page with a text field, such as a conversation, because the keyboard would cover the text otherwise. On Android the page also shrinks to the room above the keyboard, so a conversation stays in view while you type. Turn it off in Profile. On an iPhone or iPad this only works from the Home Screen, so Lanhalla shows how to put it there.
- **Clearer menus**: with all the new parts, *More* on the phone, *Extras* and the list of parts are in groups: Play, Together, For fun and Looking back. The tour goes by group, so it stays short. The big screen shows at most two lines of news at a time next to the announcement.
- **The place moved to *Schedule***: the address and the link to the map are at the top there, so *Now* is only about what goes on.
- **Vote on the next game**: an admin starts a vote in *Extras > Next game* with games from the list, everyone chooses on their phone, and the big screen shows the result. Which game is ahead stays a secret until the vote stops. When games tie, chance decides or everyone votes again on just those games. You can turn it off, like the other parts.
- **Predictions**: players predict who wins a match, until it starts. Every right one is a point in a ranking of its own, apart from the ladder, with a page on the big screen. It is only for fun: nothing can be put in, won or lost. What others chose stays secret until the match starts, and nobody predicts a match they play in. Points follow a corrected or deleted result by themselves. You can turn it off in Settings.
- **Asking for music**: players ask for songs and vote on their phone. The organiser sees what comes first, opens it in their own music app with one click and puts it on the big screen. With a **Spotify Jam** there is nothing to copy per song: the organiser adds the invitation once, players tap one button or scan the big screen, and their songs go straight into the queue. Works without internet and without an account with a music service, and can be turned off like every other part.
- **Time trials**: everyone plays the same course and the fastest time counts, for example in Trackmania. Players send in their time on their phone, with a photo if they like or if the organiser asks for it. A time counts once an admin has approved it. The standing is on the phone and the big screen, and the winner is in the Hall of Fame. Points for the ladder are a choice per time trial, and off by default.
- **Quiz**: questions on the big screen, answers on the phone, with a standing. Make your own questions or start with twenty ready-made ones. Phones get the right answer only once a question is closed. You can turn it off like every other part.
- **Recap**: a look back on the LAN party with the results, awards, photos and blunders, in Extras > Recap. The organiser chooses which names, photos and blunders go along, shows it to the players or on the big screen, and can save it as one file to send to others. Nothing goes online by itself. Players can keep themselves out of it. Like every part, it can be turned off.
- With Lanhalla open in six or more tabs of one browser, pictures such as the logo on *About Lanhalla* stayed away and a new tab did not open. A tab in the background now leaves room for the others.
- **The PC stays awake** while Lanhalla runs, on Windows, Linux and the Raspberry Pi, so phones stay connected when it is locked. The screen can still go off, no setting changes, and it ends with Lanhalla. Closing the lid or choosing Sleep still works. Some laptops still go to sleep on battery.

## 1.2.0

- **Linux**: a download for a PC with a 64-bit Intel or AMD processor. It has everything of the Windows version, also the game view. Players share their game from Windows, like before.
- **Raspberry Pi**: one download for every model, with a 32-bit or 64-bit system. Lanhalla recognises the model. On an older one it shows what is too much, such as the game view, and turns that off if you agree. You can turn it on again.
- **Start all over**: a button in Settings > General that erases everything, also the organisation, the password, the other admins and the links with other services. Lanhalla then starts like the first time. Only for the main organiser, who first gets the offer to download a backup and has to type the name of the organisation.
- The tour, the guides and Lanhalla in pictures now also show what is new here.
- The addresses for players no longer include the inner networks of Docker and virtual machines.
- **Join from home without a domain**: one button in Settings > From home makes a temporary web address through Cloudflare. No account, no port in the router. Cloudflare sometimes needs some minutes for it; the address appears once it works. It is off until you press the button and stops with Lanhalla. Your own domain stays the way for a fixed address. The download is about 19 MB larger, because the program of Cloudflare comes along.
- Lanhalla is [in the Microsoft Store](https://apps.microsoft.com/detail/9PB8N7RMPRRM). The version from the zip now also shows players the button for the Store, so they can show their game without the warning of Windows.
- **Game servers**: fill in where you play, per game or for one tournament, with the address, a password and extra info. Players see it with their match. A server of a tournament is only visible to the people who play in it, and nothing of it is ever on the big screen, in OBS or in Discord.

## 1.1.0

- Lanhalla can be made into an app for the Microsoft Store, without the warning of Windows at the start. See [docs/store.md](docs/store.md). It takes over the data of the version from the zip.
- Players can then open the program for the game view with a link, without a download.
- House rules in the app, in five languages, with how to report something.
- A [privacy policy](PRIVACY.md) in English and Dutch.

## 1.0.1

- **Licence**: [PolyForm Noncommercial 1.0.0](LICENSE). Lanhalla is free for everyone, but commercial use is not allowed.
- The page *About Lanhalla* says so too.
- The guides are in English, with Dutch next to them: `README.txt` and `LEESMIJ.txt`, `FROM-HOME.txt` and `VAN-THUIS-UIT.txt`, and Lanhalla in pictures.
- `Wachtwoord vergeten.cmd` is now called `Forgot password.cmd`.
- In English, all times are shown as 24-hour times, like the times of matches already were.

## 1.0.0

The first full release. Your data from an earlier test version stays: stop Lanhalla, unzip the new version and start it.

New since the last test version:

- **The game view of players**: players share the window of their game with a small program that needs no installation. Lanhalla shows one player, or two next to each other, on the big screen and in OBS, and switches by itself. One broadcast from OBS can go to Twitch and YouTube at the same time.
- **Signing up in advance**: through a link with approval and a waiting list, or with a list from an online form.
- **Streams on Twitch**, next to YouTube, and several at once. Up to four together on the big screen.
- **Light show with Google Home**: the page explains how lamps from Google Home can join in.
- **Lanhalla in pictures**: an overview of every screen, also in the download.

Already in there: matches, tournaments, a live ladder, chat, buddies, statuses, an album, a random wheel, food orders, sharing costs, LAN Bingo, awards, a Wall of Shame, a Hall of Fame over all editions, a big screen, links for OBS Studio, joining from home, logging in with Google or Discord, results in Discord, notifications, backups, and five languages.

Good to know:

- `lanhalla.exe` has no digital signature yet, so Windows shows a warning at the first start.
- What could only be tested with imitations so far is in [docs/tested.md](docs/tested.md).
