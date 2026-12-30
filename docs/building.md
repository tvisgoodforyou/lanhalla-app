# Adding a part

This is how Lanhalla stays clear, even with many parts.

1. **Server.** Its own file in `internal/server`. Put the name and the API paths in `parts` (`parts.go`). When the part is off, the server refuses those paths by itself. If `party()`, `me()` or `screen()` shows something of the part, leave it out there with `o.off("name")`.
2. **Data.** Its own constant at the end of `migrations` (`store.go`). A step that was released never changes again. Also delete the data of a player who leaves (`deletePlayer`), and extend `TestDeletePartyErasesEverything`.
3. **Players.** Its own file in `web/static/js`, and a line in `MORE` (`speler.js`) with the same name. No new tab at the bottom. Does something wait for the player? Add a line to `voorjou.js`, not a card of its own on *Now*. Put the name in the right group of `GROUPS` (`parts.js`): the menu, the tour, *Extras* and the settings all follow those groups.
4. **Management.** No new item in the main menu. Something to play with or share goes in `EXTRAS`, a setting in the right group of `settingsGroups` (`beheer.js`). A group without panels does not appear.
5. **On and off.** A line in `PARTS` (`parts.js`), with an icon of the same name in `ICONS` (`common.js`).
6. **Secrets** (keys, webhooks) are in their own file on the PC, such as `sso.json`. Never in the database, a backup, an answer or the window. Add every new file in the data folder to `ours` in `reset.go`, or *Start all over* leaves it behind.
7. **Texts** in five languages in `i18n.json`. Check at 320 pixels wide, in the three styles, by day and night.
8. **Editions.** What belongs to one LAN party gets `edition_id`; new things go to the active edition and old editions are only for viewing. How that works is at the top of `internal/server/editions.go`.

Live updates come over a stream of events (`/api/events`). A temporary address of Cloudflare does not pass that on, so there `live` in `common.js` asks `/api/events/next` instead. Use `live`, never an `EventSource` of your own.

Everything on the local network works without internet. Whatever erases results or data is only for the main organiser.
