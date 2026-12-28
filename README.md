# Arch Shelf

A small self-hosted site for sharing architecture pages. Each person uploads single-file HTML pages (for example, pages an AI agent generated) to their own folder, and everyone in the team opens them by link: `https://shelf.example.com/<user>/<page>.html`.

- **Upload by API** with a personal token: `PUT`, `DELETE` and `GET /api/v1/pages`. The same file name overwrites.
- **Index page** with search, author and tag filters, sort, cards or list, and an English/中文 toggle. It reads `<title>` and the `arch:date`, `arch:summary` and `arch:tags` meta tags from each page.
- **Login through OIDC** via oauth2-proxy. Your folder name is the prefix of your email.
- **No page is lost.** Pages live on a shared volume, and every write is also backed up to object storage with versioning. The writer restores missing pages when it starts and repairs both sides once a day.

Status: built and tested locally. It has not run in production yet.

## How it works

```
browser / agent
      │
  ingress (TLS) ──► oauth2-proxy (OIDC login)
      │
      ├─ shelf.example.com        ──► arch-shelf-view    2 replicas, volume read-only
      └─ shelf-admin.example.com  ──► arch-shelf-writer  1 replica: token page, API,
                                          │                restore, daily reconcile
                                          ├─ shared volume (ReadWriteMany): primary copy
                                          └─ object storage with versioning: backup
```

- **Two hosts.** Uploaded pages run their own JavaScript, so the page host never serves the token page or the API. The admin host checks a CSRF token and the `Origin` header on every form post, and the API accepts only a Bearer token.
- **One writer.** All writes go to a single process, which takes a per-page lock. There is no lock between pods. The view pods only read the volume.
- **Write order.** An upload writes the volume, then object storage. A delete removes from object storage, then the volume. Because of this, a restore never brings a deleted page back.
- **Restore and reconcile.** `restore` runs before the writer starts and copies back any page that is in object storage but missing on the volume. The daily reconcile compares each page's latest object version or delete marker with the volume and fixes the difference.
- **verify** is read-only. It compares every page on the volume with object storage by SHA-256. Use it before you send traffic to a rebuilt volume.

Before you deploy, read [Security model](docs/deploy.md#security-model-who-sets-the-identity-header): the pods must be reachable only through the Ingress.

The storage backend is Alibaba Cloud OSS, with credentials from RRSA or any source that `aliyun/credentials-go` supports. There is also a local filesystem backend for development and tests. Other object stores need a new implementation of `app/internal/backup.Backend`.

## Repository layout

| Path | What |
|---|---|
| `app/` | Go service and CLI (`arch-shelf`), Dockerfile |
| `deploy/base/` | Kustomize base: view Deployment, writer StatefulSet, oauth2-proxy, Ingresses, NetworkPolicies |
| `deploy/examples/` | Example overlays (`prod`, `restore-drill`), cluster resources (StorageClass, ClusterIssuer) and RAM policies, all with placeholders |
| `scripts/` | `shelf` upload CLI for agents, image build, `rebuild-pvc.sh`, `restore-drill.sh` |
| `docs/` | Configuration and deployment |

## Quick start (local)

```bash
cd app
go test ./...
mkdir -p /tmp/shelf/data /tmp/shelf/backup /tmp/shelf/csrf
head -c 48 /dev/urandom > /tmp/shelf/csrf/key
SHELF_DATA_DIR=/tmp/shelf/data SHELF_BACKEND=fs SHELF_FS_BACKUP_DIR=/tmp/shelf/backup \
  SHELF_EMAIL_DOMAIN=example.com SHELF_CSRF_KEY_FILE=/tmp/shelf/csrf/key \
  go run ./cmd/arch-shelf serve --role=writer
```

See [app/README.md](app/README.md) for running both roles locally, and [docs/deploy.md](docs/deploy.md) for Kubernetes.

## Branding

Set `SHELF_ORG_NAME` to show your organization in page titles, for example `SHELF_ORG_NAME=Acme` shows "Acme Arch Shelf". If it is unset, pages say "Arch Shelf".

## License

[MIT](LICENSE)
