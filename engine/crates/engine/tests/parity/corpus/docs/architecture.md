# Harbor architecture

Harbor takes orders from the web client, reserves stock, charges the card and
ships the parcel.

## Services

- **API** (Go): the HTTP router, authentication with JWT access tokens and
  per-client rate limiting. Outbound calls go through `server.Retry`.
- **Fulfilment** (Python): inventory reservations, card payments through the
  gateway and customer emails.
- **Shipping** (Java): pickup scheduling and shipping prices.
- **Billing** (C#): invoices and VAT.

## Data

Postgres holds orders and stock. Schema changes are SQL files applied at
startup by `RunMigrations`. Nightly backups run from `scripts/backup.sh`.
