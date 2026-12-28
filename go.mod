module github.com/zh0platform/commons

go 1.27.0

retract [v0.12.0-rc.1, v0.12.0] // published from work rolled back on 2026-12-09; use v0.13.0

require (
	github.com/Shopify/toxiproxy/v2 v2.13.0
	github.com/go-jose/go-jose/v4 v4.1.9
	github.com/jackc/pgx/v5 v5.13.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	golang.org/x/text v0.41.0 // indirect
)
