# The version for the Microsoft Store

Lanhalla is [in the Microsoft Store](https://apps.microsoft.com/detail/9PB8N7RMPRRM) since 28 December 2026. The Store signs the app, so Windows gives no warning at the start. The build on GitHub makes the package (`lanhalla-store`) and installs and uses it on a real Windows.

| | From the zip | From the Store |
| --- | --- | --- |
| Data | `%LOCALAPPDATA%\Lanhalla` | `%LOCALAPPDATA%\Packages\<package>\LocalState\Lanhalla` |
| Removing the app | the data stays | **the data goes too**, so make a backup first |
| Firewall | Windows asks | set by the package, private networks only |
| Forgot the password | `Forgot password.cmd` | Windows key + R, then `lanhalla -reset-password` |
| Program for players | a download, with a warning | opens with a link, when the player also has Lanhalla from the Store |

At its first start, the Store version copies the data of the version from the zip. After that, each has its own data. *Start all over* erases only the data of the version you use it in, and the Store version does not copy the old data again afterwards.

## Submitting

1. The values from **Product identity** in Partner Center are in `store/identity.json`. They are public in every package.
2. The version in `.github/workflows/test.yml` goes up with every submission. The fourth number stays 0.
3. Upload `lanhalla-store.msix` from the build. It has no signature: the Store adds that.
4. Players get a button for the Store, also from the version of the zip. `storeID` in `internal/server/cast.go` is the same value as in `store/identity.json`.

What to fill in there is in [store/listing](../store/listing/README.md). The Store also wants a [privacy policy](../PRIVACY.md) and [rules for what people post](house-rules.md).
