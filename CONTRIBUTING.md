# Contributing

Contributions to PermitSignal are welcome. Before starting a substantial change, open an issue to discuss its scope and approach. For small fixes, submit a pull request directly.

## Development setup

Install Docker Compose, Node.js with pnpm, Go, Rust, and uv. From the repository root:

```sh
cp .env.example .env
make setup
make test
```

See the [README](README.md) for local services, bounded ingestion, and analytics commands. Live municipal API checks require network access; the automated test suite is intended to run without municipal credentials.

## Pull requests

1. Create a focused branch from `main`.
2. Make the change and add or update tests for behavior that can be tested deterministically.
3. Run `make test` and describe any checks that could not be run.
4. Update documentation when behavior, configuration, API contracts, or operational requirements change.
5. Open a pull request with a concise summary, relevant issue link, validation results, and any compatibility or data-handling considerations.

Use clear commit messages. Avoid including credentials, raw municipal records, personal information, generated build output, or copyrighted dataset extracts in commits.

## Source and data changes

Source integrations must use official endpoints and retain source attribution and license information. Do not treat endpoint reachability as permission to store or redistribute source data. Keep provider URLs in the reviewed registry; do not add user-controlled outbound URLs or arbitrary remote queries.

For security issues, follow the private reporting instructions in [SECURITY.md](.github/SECURITY.md). For community participation, follow the [Code of Conduct](CODE_OF_CONDUCT.md).
