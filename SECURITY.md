# Security

## Report a problem

Please do not open a public issue for a security problem. Use **Security > Report a vulnerability** on GitHub. That button is available once the repository is public and private reporting is switched on.

## What is protected

- **Management** has one main organiser, who works on the server PC itself, through `localhost`, with a password. There is no default password. It is stored as an Argon2id hash and is never accepted from anywhere else.
- **Other admins** log in with their own code of 60 random bits, stored as a hash. They can do that on the server PC or through the `https` address, never over `http` on the local network. Only the main organiser can delete the LAN party, erase a game that has matches, make or put back backups, delete players, make a new code for a player (with which you could read that player's chats), and manage admins and the access from outside. Removing an admin ends their access at once. Admins stay when a LAN party is deleted.
- **Access from outside** is off until the main organiser turns it on. It opens no port in the router: a tunnel program delivers visitors on a separate port that only the server PC itself can reach. Everything on that port counts as outside, whatever the request claims, and must use `https` and the organiser's own address. The normal port refuses requests from a tunnel. Guesses are counted per visitor. Someone without a code sees only the name, logo and public streams of the party, not where or when it is.
- **Logging in with Google or Discord** is off until the main organiser enters the organisation's own keys, and works only through the `https` address. Only someone who is logged in with a code can link an account, and an account that is not linked never gets in. Lanhalla stores a hash of the account number, no name or e-mail address, and does not keep the tokens. Each attempt works once, within 10 minutes, and only in the browser that started it (state, PKCE and, for Google, a nonce). A new code, or removing the player or admin, also ends the link. The main organiser always uses the password on the server PC.
- **The keys for Google and Discord** are in `sso.json` in the data folder. They are not in the database or a backup, and the management page never shows the secret again.
- **Players** log in with a personal code of 60 random bits. Codes and sessions are stored as hashes. A code can be replaced, which logs that player out everywhere.
- **Guessing** is blocked for 10 minutes after 10 wrong attempts, per device for players.
- **Rights** are checked on the server for every action. Players can only touch their own matches and can never confirm their own result.
- **Network:** requests from public internet addresses are refused, and so are host names other than `localhost` and local IP addresses (DNS rebinding).
- **Other websites** cannot act for you: cookies are `SameSite=Strict` and `HttpOnly`, and the origin of each request is checked.
- **Pages** load nothing from other servers, with one exception: the YouTube player, and only after someone presses the button to watch. YouTube then sees that person's IP address and the address of the server. A strict content policy blocks scripts from anywhere else, and typed text is never treated as HTML.
- **The map for the place** comes from OpenStreetMap, but the server asks for it, not the browser. Nothing is sent before an admin presses the search button or opens the map; typing alone sends nothing. OpenStreetMap then sees the text of the search or the part of the map, and the internet address of the server, and no name, cookie or address of a visitor. Only admins can use it. Pictures of the map are checked to be PNG, and answers are shown as plain text. The search text is not written to the log.
- **The pin on the map** can be somebody's home. Only logged-in players and admins get it: not someone without a code, and not the big screen or OBS. A player who opens the link to the map goes to the website of OpenStreetMap.
- **Streams:** only the ID of a YouTube video is stored, so a stream link can never lead to another website. A stream that is “only with the link” is shown to logged-in players only. Who can watch on YouTube itself is set in YouTube.
- **The link for the big screen and OBS** can only read, and the organiser can replace it.
- **Logos** are decoded and drawn again as a new picture, without metadata.
- **Profile photos** are cut to a small square and drawn again, without location or other metadata. Only logged-in players and the organiser can open them, so they are not on the big screen. The organiser can erase a photo and clan tag.
- **Status:** a player chooses it; Lanhalla does not keep track of who is online or asleep. Logged-in players and the organiser can see it, but not the login page, the big screen or OBS. It can end by itself, and the organiser can clear it.
- **Chat:** the server checks for every chat, message, picture and quote that the player is in that chat. Someone who joins a group later cannot see what was said before. Nobody else is told that there is a new message.
- **Pictures and gifs in the chat** are decoded and drawn again, without location or other metadata. There are limits on size, number of frames, storage and how fast someone can send.
- **Album:** only logged-in players and the organiser can see it. Photos and gifs are decoded and drawn again. For a video the server makes a new file with only one image track and one sound track, so notes, the location and hidden GPS tracks are left out. While a video is being checked, the upload is in a temporary file, which is deleted right after, or at the next start.
- **Limits for the album:** the organiser sets the largest video and the space for the whole album. An upload is refused when less than 2 GB would be left on the disk.
- **The album on the big screen** can be switched off. Something that a player reports leaves the screen until the organiser has looked at it. Each photo has its own key, made from the secret screen link, and a new link makes all keys useless.
- **Blocking and reporting:** two players cannot message each other once one of them blocks the other. The management page shows only messages that a player has reported, never other chats.
- **Buddies:** someone becomes a buddy only after saying yes, and only the two of them see it in the app. Blocking someone ends it, and new requests from that player stay out of sight.
- **Random wheel:** the server draws, not the phone, and only the organiser can delete a result. Players see only the name they drew themselves in a secret draw, and the management page shows none.
- **Food orders:** players can only change their own choices. Everyone at the LAN party can see who ordered what. Only the person who started an order, or the organiser, can close or delete it.
- **Privacy:** the server stores a player's name, clan tag, photo, status, their buddies, what they send in the chat and the album, and what they order. Deleting an account erases the name, the clan tag, the photo, the status, the code, their buddies, their messages, their one-to-one chats, their photos, videos and comments in the album, their food choices, and the spins and teams they made from the database in use. Finished matches stay, without the name. A reported message stays until the organiser has handled it.
- **Deleting a LAN party** erases all players, codes, matches, streams, chats and pictures from the database and shrinks the file, so that nothing stays behind in it. The links for the big screen and OBS stop working. The organiser has to type the name of the party first. The backups that Lanhalla made go too, also in the second folder when it can be reached. Backups that you downloaded or copied yourself are not touched.
- **Backups** are for the organiser only. A backup that is put back is checked first: it may only hold the files Lanhalla makes, and a database with exactly the same tables. Nothing is replaced when the check fails, and the current state is saved before it is replaced. Organisers have to log in again afterwards, with the password from that backup.

## What is not protected yet

- What is visible or audible in a photo or video stays in it, such as a street sign. Everyone at the LAN party can download the album, and a copy that someone has downloaded cannot be taken back.
- With access from outside, the tunnel service (Cloudflare) decrypts the traffic and could technically read it, including chat messages and codes.
- Google or Discord can see who logs in to your LAN party with them, and when. Someone who takes over a linked account there can also log in here. The hash of an account number is not anonymous: someone with the database and a known account number can check whether they match.
- `sso.json` is not encrypted. Anyone who can log in to the server PC with your account can read the keys. Replace them at Google or Discord if that happens.
- A mistake in the settings of your tunnel or domain is outside the control of Lanhalla. Turn access from outside off when you do not need it.
- The connection on the local network is `http`, not `https`. Someone who can listen in on the same network could copy a player's session. They could then read and send that player's chat messages, and could also read messages as they pass by. They could not manage the LAN party with it. Use a Wi-Fi network with a password, and do not open the port in your router. Players can also use the `https` address on the local network, when that is on.
- `lanhalla.exe` has no digital signature yet, so Windows shows a warning.
- The database and the backups are not encrypted. Anyone who can log in to the server PC with your account can read them, including all chat messages and secret draws, and can reset the password. The app tells players this. An organiser could also make a new code for a player and log in with it.
- Nobody outside the project has reviewed the code yet.
