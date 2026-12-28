# Daftar local containers

Run these commands from the repository root with Docker Compose v2:

```sh
docker compose -f backend/docker-compose.yml up -d --build --wait
curl --fail http://localhost:5173/api/health
```

Open **http://localhost:5173**. Use that hostname so the configured origin matches the browser. The frontend and API share an origin; MySQL, Redis, and the Go API do not publish separate host ports. The Go image builds the actual Daftar server from `backend/cmd/server`, not the Goravel template entry point.

If port 5173 is occupied, set `DAFTAR_HTTP_PORT` on both Compose commands and open the corresponding localhost URL. Set `DAFTAR_APP_ORIGIN` explicitly if using a different origin. Goravel requires a 32-character `APP_KEY`. The API container generates one at startup by default for disposable local use. If the key must persist across container starts, configure `DAFTAR_APP_KEY` from your secret store (generate one with `openssl rand -base64 24`; never commit it). The supplied credentials and non-secure cookie are for loopback development only. For a public deployment, configure HTTPS, the public origin, secure cookies, independent secrets, backups, and a controlled database migration procedure.

The local stack applies the app's additive schema initialization on startup and stores MySQL in its `mysql_data` volume. A normal `docker compose -f backend/docker-compose.yml down` preserves that volume. Do **not** add `-v` to an existing stack unless you intend to delete its database.

For a disposable smoke test, use a unique project name (`-p daftar-smoke`) and a separate loopback port. Keep synthetic fixtures separate from live company data.

## Go integration tests

The integration suite accepts only a database named `daftar_test`. With a disposable MySQL 8.4 container reachable on loopback, run:

```sh
cd backend
TEST_DATABASE_DSN='daftar_test:YOUR_TEST_PASSWORD@tcp(127.0.0.1:43306)/daftar_test?parseTime=true&charset=utf8mb4&loc=UTC' go test -count=1 ./...
```

The application Compose stack does not publish its database or use the `daftar_test` schema. Never point test fixture variables at the app database.
