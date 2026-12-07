# Contributing to Tether

Thanks for helping. The full guide covers reporting issues, building and testing, changing the Protobuf contracts and the documentation conventions:

- [Contributing guide](docs/wiki/Contributing.md) ([简体中文](docs/wiki/Contributing-zh.md))
- [Development guide](docs/wiki/Development.md)

## In short

- **Build and test**: run `pnpm install` and `make test`; for a dev server, `make dev` and `make dev-web` in two terminals.
- **API contracts**: edit only the `.proto` files under `proto/`, run `make gen`, and commit the regenerated `server/gen/` and `packages/proto-ts/src/gen/`.
- **Interface text**: write it in English in the code and add the Chinese to the catalogs; [`scripts/i18n/README.md`](scripts/i18n/README.md) shows how.
- **Commits and comments**: English, with [Conventional Commits](https://www.conventionalcommits.org/) messages.
- **License**: contributions are licensed under AGPL-3.0 (inbound = outbound, no CLA). See [`LICENSE`](LICENSE).
- **Security issues**: don't open a public issue; see [`SECURITY.md`](SECURITY.md).
