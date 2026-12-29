[![CI](https://github.com/alyraffauf/appherder/actions/workflows/ci.yml/badge.svg)](https://github.com/alyraffauf/appherder/actions/workflows/ci.yml) [![License: GPL v3](https://img.shields.io/badge/License-GPL%20v3-blue.svg)](http://www.gnu.org/licenses/gpl-3.0) [![Ko-fi](https://img.shields.io/badge/Donate-Ko--fi-ff5e5b?logo=ko-fi&logoColor=white)](https://ko-fi.com/alyraffauf)

<div align="center">
  <h1>AppHerder</h1>
  <h3>A shepherd for your AppImages.</h3>
</div>

AppHerder automatically installs, removes, and upgrades your AppImages. Throw them in `~/AppImages` and AppHerder does the rest: apps appear in your menu, deleted apps disappear, and supported apps update in place.

## Features

- **Set it and forget it.** Watches `~/AppImages` and checks for updates in the background.
- **Real apps.** Installed AppImages show up natively in your application menu.
- **In-place upgrades.** New versions seemlessly replace old ones.
- **Verified updates.** Pins the publisher's signing key on first install, then refuses tampered updates.
- **Quick rollbacks.** Bad update? Put the old version back instantly.
- **Stays out of the way.** Only touches launchers it creates. Your other apps are safe.

## Installation

### Quick install

```bash
curl -sSL https://raw.githubusercontent.com/alyraffauf/appherder/main/scripts/install.sh | bash
```

This downloads the latest AppImage, installs it, and enables automatic sync and upgrades.

### Download a binary

Grab `appherder-linux-amd64` from the [latest release](https://github.com/alyraffauf/appherder/releases/latest), then:

```bash
chmod +x appherder-linux-amd64
sudo mv appherder-linux-amd64 /usr/local/bin/appherder
```

### AppImage

Download the `.AppImage` from the [latest release](https://github.com/alyraffauf/appherder/releases/latest), then:

```bash
chmod +x appherder-*-x86_64.AppImage
./appherder-*-x86_64.AppImage install ./appherder-*-x86_64.AppImage
appherder autosync # Watch ~/AppImages
appherder autoupgrade # Enable automatic app upgrades
```

The install step copies it into `~/AppImages` and links it to `~/.local/bin/appherder` automatically. You may need to restart your terminal or run `export PATH="$HOME/.local/bin:$PATH"` for the app to be found.

### Nix flake

```bash
nix run github:alyraffauf/appherder
```

Or `nix profile install github:alyraffauf/appherder` to keep it around.

For Home Manager, add AppHerder to your flake inputs:

```nix
inputs.appherder = {
  url = "github:alyraffauf/appherder";
  inputs.nixpkgs.follows = "nixpkgs";
};
```

Then add the module to your Home Manager configuration:

```nix
modules = [
  inputs.appherder.homeModules.default
  {
    programs.appherder.enable = true;

    # Optional: watch ~/AppImages and sync launchers.
    services.appherder.enable = true;

    # Optional: check for upgrades every 24 hours.
    services.appherder.upgrade.enable = true;

    # Optional: declaratively seed AppImages and env overrides.
    programs.appherder.apps.t3_code_beta = {
      source = {
        type = "github";
        owner = "pingdotgg";
        repo = "t3code";
        tag = "latest";
        pattern = "T3-Code-x86_64.AppImage";
      };
      env.T3CODE_HOME = "${config.home.homeDirectory}/.t3-desktop";
    };
  }
];
```

The program module installs AppHerder and creates `~/AppImages` and its writable
support directories. Any app under `programs.appherder.apps` with a `source` is
installed automatically when missing via `appherder-ensure.service`. The service
options control sync and upgrades separately. Both services remain disabled
unless you enable them.

### Build from source

Requires Go 1.27.3 or newer.

```bash
git clone https://github.com/alyraffauf/appherder.git
cd appherder
go build ./cmd/appherder
```

## Usage

Enable automatic sync and upgrades:

```bash
appherder autosync             # sync whenever ~/AppImages changes
appherder autoupgrade          # check for updates once a day
```

Then use `~/AppImages` like the place AppImages belong. Add a file and it gets a launcher. Remove a file and its launcher goes away. When an update is available, appherder installs it in-place (no app restarts needed).

Install an app from a file or URL:

```bash
appherder install ~/Downloads/Foo-x86_64.AppImage
appherder install https://example.com/Foo.AppImage
```

See what you have, remove what you don't want:

```bash
appherder list
appherder uninstall foo
```

Put an app on your PATH so you can launch it from a terminal:

```bash
appherder link foo              # creates ~/.local/bin/foo symlink
appherder unlink foo            # removes it
```

Uninstall cleans up the symlink automatically.

Override environment variables for an app's desktop launcher and GUI launch:

```bash
appherder env set foo MOZ_ENABLE_WAYLAND=1
appherder env foo
appherder env unset foo MOZ_ENABLE_WAYLAND
```

Installing copies the AppImage into `~/AppImages`. That folder is the source of truth: add or remove files there and `appherder sync` matches your launchers to it.

```bash
appherder sync
```

Keep things up to date:

```bash
appherder upgrade              # download and install available updates
appherder upgrade --check      # just see what's out of date
```

Undo a bad update:

```bash
appherder rollback foo         # restore the last version
appherder rollback foo 1.2.3   # or restore a specific saved version
```

AppHerder keeps the last few versions of each app and saves the current one whenever an install or upgrade replaces it.

Coming from another AppImage tool? `appherder migrate` adopts the apps in `~/AppImages` and manages them for you.

### Discover upstream releases

```sh
appherder discover                                          # configured AppImage directory
appherder discover --review ~/Applications                  # review ambiguous matches
appherder discover ~/Downloads/Foo.AppImage                  # inspect one file
appherder discover --save-source                            # preview and save a source for a managed app
appherder discover --review --laya-model laya:en ~/Applications
```

Discovery skips AppImages that already have an update source. For the rest, it searches GitHub by application name and checks the latest stable release of up to five repositories per search. It lists exact AppImage assets and filters out architectures that conflict with the local file. Assets with no architecture in their names are flagged for review.

Review selections last for the current run. With `--save-source`, selecting an asset previews its repository and filename pattern. Confirm with `y` to save it for an AppHerder-managed app, then run `appherder upgrade --check` to check the source. Saved patterns must resolve to one asset in the reviewed build family. Discovery fetches release metadata, and only a confirmed save writes configuration. App names used as search terms are sent to GitHub. Set `GH_TOKEN` or `GITHUB_TOKEN` to raise GitHub's rate limit.

The optional `--laya-model` flag sends the filename and candidate names to [Ollaya](https://ollaya.dev/) on `127.0.0.1:11435`. Start Ollaya and pull `laya:en` separately to use it. The first request may take longer while the model loads. The scanner shows a suggestion only at a model-reported probability of 0.80 or higher. Each candidate remains available for manual review.

## Verified updates

Some AppImages are signed by their publisher. The first time AppHerder installs a signed app, it pins that signing key. From then on, every update must be signed by the same key: an unsigned, tampered, or differently-signed build is refused. Changing the trusted key is deliberate, so swapping publishers means uninstalling and reinstalling. Apps that aren't signed keep working as before; the pin only takes effect once a real signature has been seen.

`appherder list` shows each app's status in the **SIGNATURE** column: `pinned` (key locked in), `signed` (carries a signature appherder hasn't pinned yet), or `none`.

## Configuration

AppHerder's directories, update sources, and per-app environment variables can be customized via `~/.config/appherder/config.toml`. See [Configuration](docs/Configuration.md) for all options.

## Under the hood

AppHerder reads the AppImage's filesystem to grab its icon and desktop entry. SquashFS images are parsed in-process. DwarFS images require `dwarfsextract`; the AppHerder CLI AppImage bundles it, while native and source installs need `dwarfsextract` available on `PATH`. AppHerder does not automatically fall back to `--appimage-extract`, because that executes the AppImage runtime. Everything it writes is tagged, so uninstall and sync only touch its own files.

## License

[GPLv3](LICENSE.md).
