# The version for the Microsoft Store

The Store signs the app, so Windows gives no warning at the start. The build on GitHub makes the package (`lanhalla-store`) and installs and uses it on a real Windows.

| | From the zip | From the Store |
| --- | --- | --- |
| Data | `%LOCALAPPDATA%\Lanhalla` | `%LOCALAPPDATA%\Packages\<package>\LocalState\Lanhalla` |
| Removing the app | the data stays | **the data goes too**, so make a backup first |
| Firewall | Windows asks | set by the package, private networks only |
| Forgot the password | `Forgot password.cmd` | Windows key + R, then `lanhalla -reset-password` |
| Program for players | a download, with a warning | opens with a link, when the player also has Lanhalla from the Store |

At its first start, the Store version copies the data of the version from the zip. After that, each has its own data.

## Before the first submission

1. Reserve the name in Partner Center. Copy *Package/Identity/Name*, *Package/Identity/Publisher* and *PublisherDisplayName* from **Product identity** to `store/identity.json`.
2. Fill in the *Store ID* at `storeID` in `internal/server/cast.go`. Players see the button for the Store from then on, so release a zip with it only when the app is in the Store.
3. The version in `.github/workflows/test.yml` goes up with every submission. The fourth number stays 0.
4. Say why `runFullTrust` is needed: Lanhalla is a normal desktop program that runs a server for the local network.

What to fill in there is in [store/listing](../store/listing/README.md). The Store also wants a [privacy policy](../PRIVACY.md) and [rules for what people post](house-rules.md).
