# Security

## Report a problem

Please do not open a public issue for a security problem. Use **Security > Report a vulnerability** on GitHub. That button is available once the repository is public and private reporting is switched on.

## What is protected

- **Management** only works on the server PC itself, through `localhost`, and asks for a password. There is no default password. It is stored as an Argon2id hash.
- **Players** log in with a personal code of 60 random bits. Codes and sessions are stored as hashes. A code can be replaced, which logs that player out everywhere.
- **Guessing** is blocked for 10 minutes after 10 wrong attempts, per device for players.
- **Rights** are checked on the server for every action. Players can only touch their own matches and can never confirm their own result.
- **Network:** requests from public internet addresses are refused, and so are host names other than `localhost` and local IP addresses (DNS rebinding).
- **Other websites** cannot act for you: cookies are `SameSite=Strict` and `HttpOnly`, and the origin of each request is checked.
- **Pages** load nothing from other servers, with one exception: the YouTube player, and only after someone presses the button to watch. YouTube then sees that person's IP address and the address of the server. A strict content policy blocks scripts from anywhere else, and typed text is never treated as HTML.
- **Streams:** only the ID of a YouTube video is stored, so a stream link can never lead to another website. A stream that is “only with the link” is shown to logged-in players only. Who can watch on YouTube itself is set in YouTube.
- **The link for the big screen and OBS** can only read, and the organiser can replace it.
- **Logos** are decoded and drawn again as a new picture, without metadata.
- **Chat:** the server checks for every chat, message, picture and quote that the player is in that chat. Someone who joins a group later cannot see what was said before. Nobody else is told that there is a new message.
- **Pictures and gifs in the chat** are decoded and drawn again, without location or other metadata. There are limits on size, number of frames, storage and how fast someone can send.
- **Blocking and reporting:** two players cannot message each other once one of them blocks the other. The management page shows only messages that a player has reported, never other chats.
- **Random wheel:** the server draws, not the phone, and only the organiser can delete a result. Players see only the name they drew themselves in a secret draw, and the management page shows none.
- **Food orders:** players can only change their own choices. Everyone at the LAN party can see who ordered what. Only the person who started an order, or the organiser, can close or delete it.
- **Privacy:** the server stores a player's name, what they send in the chat and what they order. Deleting an account erases the name, the code, their messages, their one-to-one chats, their food choices and the spins and teams they made from the database in use. Finished matches stay, without the name. A reported message stays until the organiser has handled it.
- **Deleting a LAN party** erases all players, codes, matches, streams, chats and pictures from the database and shrinks the file, so that nothing stays behind in it. The links for the big screen and OBS stop working. The organiser has to type the name of the party first. The backups that Lanhalla made go too, also in the second folder when it can be reached. Backups that you downloaded or copied yourself are not touched.
- **Backups** are for the organiser only. A backup that is put back is checked first: it may only hold the files Lanhalla makes, and a database with exactly the same tables. Nothing is replaced when the check fails, and the current state is saved before it is replaced. Organisers have to log in again afterwards, with the password from that backup.

## What is not protected yet

- The connection on the local network is `http`, not `https`. Someone who can listen in on the same network could copy a player's session. They could then read and send that player's chat messages, and could also read messages as they pass by. They could not manage the LAN party with it. Use a Wi-Fi network with a password, and do not open the port in your router.
- `lanhalla.exe` has no digital signature yet, so Windows shows a warning.
- The database and the backups are not encrypted. Anyone who can log in to the server PC with your account can read them, including all chat messages and secret draws, and can reset the password. The app tells players this. An organiser could also make a new code for a player and log in with it.
- Nobody outside the project has reviewed the code yet.
