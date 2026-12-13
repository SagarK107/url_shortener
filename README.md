# URL Shortener

A URL shortener written in Go, with an HTMX front end and SQLite storage. It compiles to a single binary and runs in a 25 MB container.

**Live demo: https://url-shortener-sagarkaramb.fly.dev**

## Features

- Shorten links from a web page, without full page reloads, or through a JSON API
- The same URL always gets the same short code
- Invalid URLs are rejected with a specific reason
- Links are stored on disk and survive restarts and redeploys

## Tech stack

| Part | Choice |
|---|---|
| Server | Go standard library (`net/http`), no web framework |
| Front end | `html/template`, [HTMX](https://htmx.org) and [Tailwind CSS](https://tailwindcss.com) |
| Storage | SQLite, through the pure-Go driver `modernc.org/sqlite` |
| Hosting | Docker on Fly.io, with a persistent volume |

## Run it locally

With Go 1.26 or later:

```sh
go run .
```

Or with Docker:

```sh
docker build -t url-shortener .
docker run --rm -p 8080:8080 -v links-data:/data url-shortener
```

Then open http://localhost:8080.

### Configuration

Settings come from environment variables or an optional `.env` file.

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8080` | Port to listen on |
| `HOST` | `localhost` | Interface to listen on (`0.0.0.0` in the Docker image) |
| `BASE_URL` | `http://localhost:8080` | Public address used to build short links |
| `DB_PATH` | `links.db` | SQLite file (`/data/links.db` in the Docker image) |

## API

```sh
curl -X POST http://localhost:8080/shorten -d '{"url": "https://go.dev"}'
```

```json
{"short_url":"http://localhost:8080/aB3xY9k","original_url":"https://go.dev"}
```

| Endpoint | Purpose | Responses |
|---|---|---|
| `POST /shorten` | Create a short link (JSON) | `201` new, `200` already existed, `400` invalid |
| `GET /{code}` | Follow a short link | `307` redirect, `404` unknown code |
| `GET /health` | Health check | `200` |

The web page uses a separate endpoint, `POST /links`, which returns an HTML fragment instead of JSON.

## Design decisions

- **The database prevents duplicates.** Codes and URLs both have `UNIQUE` constraints. If two requests shorten the same URL at once, one insert wins and the other returns the winner's code. If a random code is already taken, the server retries with a new one.
- **Storage sits behind an interface.** `Store` has a SQLite version and an in-memory version, and one shared test suite runs against both. The HTTP tests use the in-memory one to stay fast.
- **The server renders the HTML.** HTMX swaps server-rendered fragments into the page, so validation lives in one place and there is no client-side code to keep in sync. `html/template` escapes user input, which protects against cross-site scripting.
- **Everything ships in one binary.** Templates, HTMX and the generated stylesheet are embedded at build time, and the pure-Go SQLite driver needs no C libraries. The final image has no shell or compiler and runs as a non-root user.
- **Shutdown is graceful.** On a stop signal, the server stops accepting connections, gives running requests up to 10 seconds to finish, then closes the database.

## Tests

```sh
go test ./...
```

The tests cover the HTTP handlers, both stores, concurrent requests, code collisions, HTML escaping and panic recovery.

## Limitations

- It runs on one machine, because SQLite is a local file. Running several would mean moving to a database server such as PostgreSQL.
- There is no rate limiting yet.
