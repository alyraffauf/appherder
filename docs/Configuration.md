# Configuration

AppHerder reads `~/.config/appherder/config.toml` on startup. Missing or malformed keys fall back to defaults.

## Example

```toml
appimages_dir = "/data/AppImages"
max_saved_versions = 5
bin_dir = "/usr/local/bin"

[sources.firefox]
type = "github"
owner = "mozilla"
repo = "geckodriver"
tag = "latest"
pattern = "Firefox-*.AppImage"

[sources.librewolf]
type = "gitlab"
host = "gitlab.com"
project = "librewolf-community/browser/appimage"
tag = "latest"
pattern = "LibreWolf-*.AppImage"

[sources.myapp]
type = "static"
url = "https://example.com/MyApp-latest.AppImage"

[env.firefox]
MOZ_ENABLE_WAYLAND = "1"
```

## Settings

| Key | Type | Default | Description |
|---|---|---|---|
| `appimages_dir` | string | `~/AppImages` | Directory where AppImages live. |
| `max_saved_versions` | int | `3` | Number of prior versions kept for rollback. |
| `bin_dir` | string | `~/.local/bin` | Directory for `appherder link` symlinks. |

Note that if you change `appimages_dir` or `bin_dir` you will need to regenerate the systemd units that make AppHerder automatic:

```bash
appherder autosync
appherder autoupgrade
```

## Source overrides

The `[sources]` table overrides the update source for an app, taking priority over the embedded `.upd_info` ELF section. The key is the app name (the filename without `.appimage`).

Run `appherder ensure` to install any configured `[sources]` apps that are not yet present in `~/AppImages`, or `appherder ensure <app>` to install specific ones. Already-installed apps are skipped without making network requests.

### github

GitHub Releases.

```toml
[sources.appname]
type = "github"
owner = "owner"
repo = "repo"
tag = "latest"
pattern = "*-x86_64.AppImage"
```

`appherder discover --save-source` can generate a source for an AppHerder-managed file. Its `asset_family` field ties the pattern to the reviewed build, and `asset_arch` records the installed architecture for subsequent checks and installs. If the current release has zero or multiple matching assets, the check reports an error for manual review.

Set `GH_TOKEN` or `GITHUB_TOKEN` in the environment for higher API rate limits.

### gitlab

GitLab Releases (gitlab.com or self-hosted).

```toml
[sources.appname]
type = "gitlab"
host = "gitlab.com"
project = "group/project"
tag = "latest"
pattern = "*-x86_64.AppImage"
```

Set `GL_TOKEN` or `GITLAB_TOKEN` in the environment for higher API rate limits.

### static

A fixed URL that always serves the latest AppImage.

```toml
[sources.appname]
type = "static"
url = "https://example.com/App-latest.AppImage"
```

### zsync

A zsync control file at a fixed URL.

```toml
[sources.appname]
type = "zsync"
url = "https://example.com/App-latest.AppImage.zsync"
```

### json

A JSON document that names the current AppImage. Use this when the download URL changes every build and there is no stable latest URL.

```toml
[sources.appname]
type = "json"
url = "https://example.com/latest.json"
```

`version_key` and `url_key` are optional dot-separated field paths (`assets.linux.url` reads nested objects). They default to `version` and `downloadUrl`. `sha256_key` is optional. The version field is the label shown for the update. Freshness is the sha256 field when `sha256_key` is set, otherwise the artifact's Last-Modified and then Content-Length, same as a static URL.

## Environment variable overrides

The `[env]` table sets per-app environment variable overrides. The key is the app name (the filename without `.appimage`).

```toml
[env.firefox]
MOZ_ENABLE_WAYLAND = "1"
MOZ_USE_XINPUT2 = "1"

[env.obsidian]
ELECTRON_OZONE_PLATFORM_HINT = "auto"
```

Overrides are written into the app's `.desktop` file `Exec=` lines (both `[Desktop Entry]` and any `[Desktop Action ...]` entries), replacing any matching variable from the upstream desktop file, and are also passed when launching the app from the GUI.

You can manage overrides from the CLI as well:

```bash
appherder env set firefox MOZ_ENABLE_WAYLAND=1
appherder env firefox
appherder env unset firefox MOZ_ENABLE_WAYLAND
appherder env unset --all firefox
```

After editing `config.toml` directly, run `appherder sync` to update existing `.desktop` files. `appherder env set` and `appherder env unset` update the installed `.desktop` file immediately.
