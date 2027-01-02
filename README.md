<h1 align="center">Levykeep Indexer</h1>

<p align="center">Keeps the payment and voting history of every Levykeep estate, and serves it over HTTP.</p>

<p align="center">
  <a href="https://github.com/levykeep/levykeep-indexer/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/levykeep/levykeep-indexer/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-blue"></a>
  <img alt="Go 1.26" src="https://img.shields.io/badge/go-1.26-blue">
</p>

Stellar RPC servers drop old events; the testnet one keeps about a week. This service copies events from the three [Levykeep contracts](https://github.com/levykeep/levykeep-contracts) into PostgreSQL before they disappear.

```
Stellar RPC -> ingest -> decode -> PostgreSQL -> HTTP API -> levykeep-web
```

Estate and job numbers restart with every contract deployment, so use an empty database when the contract addresses change.

Each page of events is saved in the same transaction as the cursor, so a crash cannot lose or repeat a page.

## Quick start

You need Go 1.26 and PostgreSQL.

```bash
createdb levykeep
cp .env.example .env   # set DATABASE_URL
set -a; . ./.env; set +a
go run ./cmd/indexer
curl localhost:8080/v1/estates/1/summary
```

## API

| Request | Returns |
| --- | --- |
| `GET /healthz` | `200` when the database answers, with the last saved ledger and the seconds since it was saved. A growing age means ingestion has stopped |
| `GET /v1/estates/{id}/events?limit=50&before={eventId}` | Events, newest first. Add `name=levy_paid` to get one kind; repeat it for several |
| `GET /v1/estates/{id}/summary` | Totals paid in and out |
| `GET /v1/estates/{id}/months` | The same totals for each calendar month in UTC, from the first event to now. Quiet months are zero |
| `GET /v1/estates/{id}/ledger.csv` | Every payment in and out as a spreadsheet, oldest first. Dates are UTC and amounts are in whole units with seven decimal places |
| `GET /v1/works/{id}/events` | One job's history, oldest first |

Each client address can make 120 requests a minute. Over that, the answer is `429` with a `Retry-After` header. Change the limit with `RATE_LIMIT_PER_MINUTE`. Behind a proxy, set `CLIENT_IP_HEADER` to a header that the proxy overwrites with the client's address; otherwise all visitors share one limit.

## Deploy on Render

`render.yaml` describes the service and its database. In Render, choose **New > Blueprint** and select this repository. Then set the `INDEXER_URL` variable in the `levykeep-web` repository to the service's address and re-run its **Deploy site** workflow.

## Related repositories

- [levykeep-contracts](https://github.com/levykeep/levykeep-contracts): the Soroban contracts
- [levykeep-web](https://github.com/levykeep/levykeep-web): website, TypeScript SDK and docs

## Maintainers

| Maintainer | Contact |
| --- | --- |
| [@smog123](https://github.com/smog123) | GitHub issues |

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md), then pick an [open issue](https://github.com/levykeep/levykeep-indexer/issues).

<a href="https://github.com/levykeep/levykeep-indexer/graphs/contributors"><img alt="Contributors" src="https://contrib.rocks/image?repo=levykeep/levykeep-indexer"></a>

## License

[MIT](LICENSE).
