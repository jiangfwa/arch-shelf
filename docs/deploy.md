# Deploy Arch Shelf on Kubernetes

This guide uses `deploy/base` and the example overlays in `deploy/examples`. Keep your own overlay (real hosts, bucket, ARNs, OIDC app) in a separate private repository that points at this one, and do not commit secrets anywhere.

## What you need

- A Kubernetes cluster with an ingress-nginx controller. The Ingresses use `auth_request` through oauth2-proxy.
- A ReadWriteMany volume, for example NAS through a CSI driver. Set the StorageClass to `reclaimPolicy: Retain` and `actimeo=1` so a new page shows up on every pod within about a second (`deploy/examples/cluster/storageclass.yaml`).
- An OSS bucket with versioning on, public access blocked, and no lifecycle rules.
- A RAM role for the writer, assumed through RRSA, with only Put, Get, Delete (no version id), List and ListVersions on `pages/*`. It must not be able to delete object versions (`deploy/examples/aliyun/`).
- An OIDC app whose userinfo endpoint returns non-200 once a user is removed. Every user needs an email address under one domain.
- cert-manager for the two hosts. The example ClusterIssuer uses DNS-01, so the site can stay on an internal network.

## Configuration

Environment variables read by `arch-shelf`:

| Variable | Default | Role | Meaning |
|---|---|---|---|
| `SHELF_ROLE` | — | both | `view` or `writer` (or pass `--role=`) |
| `SHELF_VIEW_HOST` | `shelf.example.com` | both | host that serves pages |
| `SHELF_ADMIN_HOST` | `shelf-admin.example.com` | both | host for the token page and API |
| `SHELF_EMAIL_DOMAIN` | — (required) | both | only emails under this domain get a folder |
| `SHELF_ORG_NAME` | empty | both | shown in titles as "`<org>` Arch Shelf" |
| `SHELF_DATA_DIR` | `/data` | both | volume mount; uses `pages/` and `system/tokens/` |
| `SHELF_LISTEN` | `:8080` | both | HTTP |
| `SHELF_METRICS_LISTEN` | `:9090` | both | Prometheus `/metrics` |
| `SHELF_CSRF_KEY_FILE` | `/etc/arch-shelf/csrf/key` | writer | at least 32 random bytes |
| `SHELF_BACKEND` | `oss` | writer | `oss`, or `fs` for local use |
| `SHELF_OSS_BUCKET` | — | writer | bucket name |
| `SHELF_OSS_ENDPOINT` | `oss-cn-beijing-internal.aliyuncs.com` | writer | OSS endpoint |
| `SHELF_OSS_REGION` | `cn-beijing` | writer | OSS region |
| `SHELF_OSS_PREFIX` | `pages/` | writer | key prefix |
| `SHELF_FS_BACKUP_DIR` | — | writer | backup dir when `SHELF_BACKEND=fs` |
| `SHELF_MAX_BODY_BYTES` | `20971520` | writer | upload limit |
| `SHELF_MAX_CONCURRENT_WRITES` | `8` | writer | more writes get 429 |
| `SHELF_RECONCILE_SCHEDULE` | `03:00` | writer | daily `HH:MM` in `TZ`, or `never` |
| `SHELF_INTERNAL_LISTEN` | `127.0.0.1:8081` | writer | loopback only, for `arch-shelf reconcile` |

The writer also needs `ALIBABA_CLOUD_ROLE_ARN`, `ALIBABA_CLOUD_OIDC_PROVIDER_ARN` and `ALIBABA_CLOUD_OIDC_TOKEN_FILE` for RRSA. `deploy/base/statefulset.yaml` mounts the projected token.

## Placeholders

Copy `deploy/examples/prod`, `deploy/examples/cluster` and `deploy/examples/aliyun` into your private repository and replace these:

| Placeholder | Where |
|---|---|
| `<image-repo>`, `<tag>` | `prod/kustomization.yaml` |
| `<company-domain>` | `prod/overlay-configmap.yaml`, `prod/patch-oauth2proxy-emaildomain.yaml` |
| `<oidc-issuer-url>`, `<oidc-userinfo-url>` | `prod/patch-oauth2proxy-emaildomain.yaml` |
| `<bucket>`, `<account-id>`, `<cluster-id>` | `prod/overlay-configmap.yaml`, `aliyun/*.json` |
| `<ingress-class>`, `<cluster-issuer>` | patch `deploy/base/ingress.yaml` from your overlay |
| `<cnfs-name>`, `<acme-email>` | `cluster/` |

Also replace `shelf.example.com` and `shelf-admin.example.com` with your two hosts. They appear in the ConfigMap, the Ingresses, oauth2-proxy's `whitelist_domains` and the ClusterIssuer.

## First launch

Apply in two passes, so no one sees a site that is only half restored. Every Ingress carries the label `arch-shelf/ingress`.

```bash
# Secrets first (namespace arch-shelf): oauth2-proxy client id, secret and cookie secret;
# arch-shelf-csrf with key "key". Create them from values you type in; do not keep them in files.

kubectl kustomize <your-overlay> | kubectl apply -f - --selector='!arch-shelf/ingress'
kubectl -n arch-shelf rollout status statefulset/arch-shelf-writer --timeout=30m
kubectl -n arch-shelf rollout status deployment/arch-shelf-view
kubectl -n arch-shelf exec arch-shelf-writer-0 -c arch-shelf -- /arch-shelf verify   # must exit 0
kubectl kustomize <your-overlay> | kubectl apply -f - --selector='arch-shelf/ingress'
```

## Operations

- **Manual reconcile:** `kubectl -n arch-shelf exec arch-shelf-writer-0 -c arch-shelf -- /arch-shelf reconcile`.
- **Revoke someone's tokens:** `... -- /arch-shelf revoke-user <user>`.
- **Rebuild onto a new volume:** `KUBE_CONTEXT=... SHELF_OVERLAY=<your-overlay> scripts/rebuild-pvc.sh <new-pvc>`. It turns traffic off, stops the old pods and the scheduled reconcile, restores, checks the pods and runs `verify`, and only then turns traffic back on. On any failure it stops with traffic off.
- **Restore drill:** `KUBE_CONTEXT=... SHELF_DRILL_OVERLAY=<drill-overlay> scripts/restore-drill.sh run`, then `cleanup` as a separate step after a pass. The drill uses its own namespace, volume and a read-only RAM role.
- **Writer node lost:** a StatefulSet does not move its pod on its own. Check that the node is really down, then `kubectl -n arch-shelf delete pod arch-shelf-writer-0 --grace-period=0 --force`. Viewing keeps working; uploads fail until the new pod is Ready.
- **Rollback:** change the single image tag in your overlay and apply again. It covers the view, the writer and the restore initContainer.

## Upload from an agent

```bash
read -rs SHELF_TOKEN; export SHELF_TOKEN          # create it on the admin host
SHELF_ADMIN_URL=https://shelf-admin.example.com scripts/shelf upload my-design.html
```

The CLI sends the token on stdin, so it never appears in the process list.
