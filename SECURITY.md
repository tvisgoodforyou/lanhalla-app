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
- **Privacy:** only a name is stored about a player. Deleting an account erases the name and the code from the database in use. Finished matches stay, without the name.

## What is not protected yet

- The connection on the local network is `http`, not `https`. Someone who can listen in on the same network could copy a player's session. They could not manage the LAN party with it. Use a Wi-Fi network with a password, and do not open the port in your router.
- `lanhalla.exe` has no digital signature yet, so Windows shows a warning.
- The database and your own copies of it are not encrypted. Anyone who can log in to the server PC with your account can read them and can reset the password.
- Nobody outside the project has reviewed the code yet.
