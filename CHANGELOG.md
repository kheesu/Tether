# Changelog

Notable changes to Tether. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

Tether is a fork of [Trizano](https://github.com/1molchuan/Trizano) 0.11.0. For changes up to the fork, see [Trizano's changelog](https://github.com/1molchuan/Trizano/blob/main/CHANGELOG.md).

## [Unreleased]

### Added
- `tether-hub upgrade` installs a release over the running one and restarts the service: it checks `SHA256SUMS`, keeps the previous programs in `<dir>.prev` and leaves the data directory alone, so devices stay signed in. `--check` only reports whether a newer release exists.

## [0.1.0] - 2026-12-08

### Added
- Remote targets: a Claude Code session can run on the hub and work on a workspace on any SSH host. Commands, background jobs, file reads and edits run on the target over SSH and SFTP, and the target needs nothing installed. Add one by typing `host:path` in the workspace dialog. See [Remote Targets](docs/wiki/Remote-Targets.md).
- English interface by default on Web, Desktop and Android, with Chinese under **Settings → Language**. The hub and node follow `TETHER_LANG` (`en` by default, or `zh`).
- `tether-hub roster reset --origin URL` moves an entry to a new address, for a hub whose public URL changed.

### Changed
- Renamed to Tether: the programs are `tether-hub` and `tether-node`, data lives in `~/.tether`, environment variables start with `TETHER_`, the API packages are `tether.*.v1`, and the Android app id is `io.github.kheesu.tether`. Tether doesn't interoperate with Trizano: its clients, nodes and data directories can't connect to a Trizano hub, or the other way round.

### Fixed
- Tests no longer write the managed skill into the real home directory.

[Unreleased]: https://github.com/kheesu/Tether/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/kheesu/Tether/releases/tag/v0.1.0
