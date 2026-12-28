# Project status

## Working

- AppHerder's existing engine resolves configured and embedded update sources, downloads releases, and manages installed AppImages and rollback history.
- `discover` scans a file or the immediate contents of a directory. It skips configured and embedded sources, queries GitHub for stable releases, and lists matching asset names and URLs.
- `--review` accepts a choice or skip for ambiguous matches during the session. Discovery is read-only. Saving a source and installing an update are outside this command's scope.
- `--laya-model` asks a local Ollaya instance for an advisory choice. The manual candidate list remains available when the model abstains or the server is unavailable.

## Verification

- Go CLI build, all Go packages, race-enabled tests, vet, formatting, and the upstream structural lint passed.
- The live Bambu Studio scan found both Ubuntu builds. Interactive review accepted a valid selection after rejecting an out-of-range number. The local file's SHA-256 was identical before and after review.
- Empty directory, malformed AppImage, permission denial, and unreachable GitHub produced the expected CLI outcomes. An existing configured source was detected with network access disabled.
- Local Ollaya 0.18.0 with `laya:en` ran through the live Bambu Studio review. The model advice abstained on the two builds. An unavailable model also left manual review usable.

## Scope and limits

- Discovery covers public GitHub stable releases and checks the top five repository search results per search. The existing AppHerder update engine has its own additional source types.
- File architecture comes from the local ELF header. A candidate with no architecture in its asset name is marked for manual review.
- GTK GUI and hosted CI are unverified.
