# Een onderdeel toevoegen

Zo blijft Lanhalla overzichtelijk, ook met veel onderdelen.

1. **Server.** Eigen bestand in `internal/server`. Zet de naam en de API-paden in `parts` (`parts.go`). Staat het onderdeel uit, dan weigert de server die paden vanzelf. Toont `party()`, `me()` of `screen()` iets van het onderdeel, laat het daar weg met `o.off("naam")`.
2. **Gegevens.** Een eigen constante achteraan in `migrations` (`store.go`). Een stap die uitgebracht is, verandert nooit meer. Verwijder ook de gegevens van een speler die weggaat (`deletePlayer`), en vul `TestDeletePartyErasesEverything` aan.
3. **Spelers.** Eigen bestand in `web/static/js`, en een regel in `MORE` (`speler.js`) met dezelfde naam. Geen nieuwe tab onderaan. De rondleiding volgt met een tekst in `GUIDE`.
4. **Beheer.** Geen nieuw hoofdmenu-item. Iets om mee te spelen of te delen komt in `EXTRAS`, een instelling in de juiste groep van `settingsGroups` (`beheer.js`). Een groep zonder panelen verschijnt niet.
5. **Aan en uit.** Een regel in `PARTS` (`parts.js`), met een icoon van dezelfde naam in `ICONS` (`common.js`).
6. **Geheimen** (sleutels, webhooks) staan in een eigen bestand op de pc, zoals `sso.json`. Nooit in de database, een back-up, een antwoord of het venster.
7. **Teksten** in vijf talen in `i18n.json`. Nakijken op 320 pixels breed, in de drie stijlen, bij dag en nacht.
8. **Edities.** Wat bij één lanparty hoort, krijgt `edition_id`; nieuwe dingen gaan naar de actieve editie en oude edities zijn enkel om te bekijken. Hoe dat werkt, staat bovenaan `internal/server/editions.go`.

Alles op het lokale netwerk werkt zonder internet. Wat uitslagen of gegevens wist, is enkel voor de hoofdorganisator.
