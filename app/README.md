# arch-shelf app

The Go service and CLI. One binary, `arch-shelf`:

| Command | What it does |
|---|---|
| `serve --role=view` | serves pages and the index; reads the volume only |
| `serve --role=writer` | token page, API, daily reconcile; the only process that writes |
| `restore` | copies pages that are in the backup but missing locally (writer initContainer) |
| `reconcile` | asks the running writer to reconcile now (over `127.0.0.1:8081`) |
| `verify` | read-only: compares local pages with the backup by SHA-256; exit 0 = same, 2 = different |
| `revoke-user <user>` | deletes all tokens of one user |
| `version` | prints the version |

## Run locally

The `fs` backend stands in for object storage, so nothing leaves your machine.

```bash
mkdir -p /tmp/shelf/data /tmp/shelf/backup /tmp/shelf/csrf
head -c 48 /dev/urandom > /tmp/shelf/csrf/key
export SHELF_DATA_DIR=/tmp/shelf/data SHELF_EMAIL_DOMAIN=example.com

# writer on :8080 (admin host)
SHELF_BACKEND=fs SHELF_FS_BACKUP_DIR=/tmp/shelf/backup SHELF_CSRF_KEY_FILE=/tmp/shelf/csrf/key \
  go run ./cmd/arch-shelf serve --role=writer &

# view on :8090 (page host)
SHELF_LISTEN=:8090 SHELF_METRICS_LISTEN=:9091 go run ./cmd/arch-shelf serve --role=view &
```

Each role answers only its own host, so pass a `Host` header. In production oauth2-proxy sets `X-Auth-Request-Email`; locally you set it yourself.

```bash
# token page (writer)
curl -H 'Host: shelf-admin.example.com' -H 'X-Auth-Request-Email: alice@example.com' http://localhost:8080/

# index (view)
curl -H 'Host: shelf.example.com' http://localhost:8090/
```

To create a token, open the token page in a browser through a proxy that adds the header, or post the form with the CSRF value from the page and `Origin: https://shelf-admin.example.com`. The new token is shown once in the response. Then:

```bash
printf 'Authorization: Bearer %s\n' "$SHELF_TOKEN" | curl -fsS -X PUT -H @- \
  -H 'Host: shelf-admin.example.com' -H 'Content-Type: text/html; charset=utf-8' \
  --data-binary @my-design.html http://localhost:8080/api/v1/pages/my-design.html

curl -H 'Host: shelf.example.com' http://localhost:8090/alice/my-design.html
```

## Test

```bash
go test -race ./...
```

Tests use the `fs` backend and temporary directories; the OSS tests use a local HTTP server.

## Build

```bash
docker build --platform linux/amd64 -t arch-shelf:dev .
```

The image is distroless, runs as UID 65532, and its entrypoint is `/arch-shelf`.
