# Project status

## Working

- AppHerder's existing engine resolves configured and embedded update sources, downloads releases, and manages installed AppImages and rollback history.
- `discover` scans a file or the immediate contents of a directory. It skips configured and embedded sources, queries GitHub for stable releases, and lists matching asset names and URLs.
- `--review` accepts a choice or skip during the session. `--save-source` previews a mapping, verifies that it resolves to the selected asset, and saves it after confirmation for AppHerder-managed files. `upgrade --check` reads the saved mapping.
- `--laya-model` asks a local Ollaya instance for an advisory choice. The manual candidate list remains available when the model abstains or the server is unavailable.

## Verification

- Go CLI build, all Go packages, race-enabled tests, vet, formatting, and the upstream structural lint passed.
- The live Bambu Studio scan found both Ubuntu builds. Interactive review accepted a valid selection after rejecting an out-of-range number. The local file's SHA-256 was identical before and after review.
- Empty directory, malformed AppImage, permission denial, and unreachable GitHub produced the expected CLI outcomes. An existing configured source was detected with network access disabled.
- A real Bambu Studio AppImage in an isolated AppHerder profile passed discover, preview, decline, save, rediscover, and upgrade check. The installed file checksum and existing config comment were preserved. Saving an unmanaged file or to a read-only config was rejected.
- Live GitHub discovery using both historical filenames found the expected Bambu Studio Ubuntu 24.04 and Audacity anylinux assets. This check used filename aliases of a local x86-64 AppImage to exercise the actual repository and release search.
- Local Ollaya 0.18.0 with `laya:en` ran through the live Bambu Studio review. The model advice abstained on the two builds. An unavailable model also left manual review usable.

## PR review

- Reviewed mappings retain the installed architecture and validate the downloaded AppImage before installation. Upgrades using a reviewed mapping preserve the existing app identity.
- Dotted versions and numeric build stamps can advance across releases. Saving a new source preserves comments in regular and inline TOML tables. Discovery preserves recognized packaging variants and searches public repositories.

## Advisory benchmark

On 2026-12-29, eight hand-labeled scenarios used real current and older GitHub asset names from Bambu Studio, official and repackaged Audacity, and KeePassXC. Five scenarios had an expected asset. Three used generic filenames with insufficient information to choose. Both candidate orders were evaluated for each case using the CLI's prompt and local Ollaya 0.18.0 with `laya:en` (manifest `c305a9276531a47000bf93559d2c94f1ed6cbb67055c9151084682dad7655e9d`). This measured the choice component on supplied shortlists. It used no asset downloads and gives no estimate of repository search or ranking performance on unseen AppImages. [Bambu Studio releases](https://github.com/bambulab/BambuStudio/releases) · [Audacity releases](https://github.com/audacity/audacity/releases) · [Audacity repack releases](https://github.com/pkgforge-dev/Audacity-AppImage/releases) · [KeePassXC releases](https://github.com/keepassxreboot/keepassxc/releases)

| Method | Correct suggestions | Wrong suggestions | Abstentions on known matches | Abstentions on ambiguous cases |
| --- | ---: | ---: | ---: | ---: |
| Unique exact filename | 2 | 0 | 8 | 6 |
| Laya at 0.80 (current) | 1 | 0 | 9 | 6 |
| Laya at 0.50 (exploratory) | 3 | 1 | 7 | 5 |
| Laya at 0.40 (exploratory) | 7 | 9 | 0 | 0 |

The only suggestion at 0.80 matched the exact filename. Reversing the candidates lowered its probability from 0.8082 to 0.5852, causing an abstention. The cutoff stays at 0.80.

Two release naming changes also exposed limits in the filename filter before model inference. Bambu Studio changed `ubu24` to `ubuntu24.04`, and the Audacity repack changed its packaging revision from `-1-anylinux` to `-2-anylinux`. The filename matcher now preserves the Ubuntu release and keeps the Audacity package family across these changes.

## Scope and limits

- Discovery covers public GitHub stable releases and checks the top five repository search results per search. The existing AppHerder update engine has its own additional source types.
- File architecture comes from the local ELF header. A candidate with no architecture in its asset name is marked for manual review.
- GTK GUI is unverified. The upstream PR's GitHub Actions run requires maintainer approval.
