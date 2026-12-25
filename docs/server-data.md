# Data on the server and host names

`ARCLET_DATA_DIR` in the deployment `.env` names one directory, `./data` by default:

| Directory | Contents | Can it be lost? |
| --- | --- | --- |
| `files/` | contents of player files (Cloud Files), one file per revision | no, back it up |
| `store/` | copy of the published Store: signed catalog, packages, pictures | yes, it is downloaded again |
| `backups/` | daily copies made by `ops/backup-data.sh` | keep a copy on another machine |

Accounts and Cloud Database stay in PostgreSQL, as do the names, sizes, digests and
access rules of files. The API runs as user 65532, so create the directories first:

```sh
sudo install -d -m 755 /srv/arclet
sudo install -d -m 700 -o 65532 -g 65532 /srv/arclet/files
sudo install -d -m 755 -o 65532 -g 65532 /srv/arclet/store
```

## Player files

A file is written to disk before its row is committed. Rows can disappear with their
game or account, so a cleanup every six hours moves contents without a row to
`files/trash` and removes them two weeks later. On start the API also copies files
that earlier versions kept in `cd_local_blocks`; it does not change that table.
Without `ARCLET_FILES_DIR` Cloud Files are off and Cloud Database keeps working.

## Store

Arclet-Store publishes to GitHub Pages as before, and consoles read it there. Every
minute the API checks the signed index and copies a new catalog. It switches to the
new revision only after all signatures and SHA-512 digests match. The website and
the API read this copy; `/store/files/` serves it under the paths of the original
and redirects to GitHub for a file that is not here yet.

## Backups

Add `DATA_DIR=/srv/arclet` to `/etc/arclet-network/deploy.conf`, install the script
root-owned and run it daily:

```sh
sudo install -m 755 ops/backup-data.sh /usr/local/sbin/arclet-network-backup
echo '17 3 * * * root /usr/local/sbin/arclet-network-backup' | sudo tee /etc/cron.d/arclet-network-backup
```

It keeps 14 days. To restore, stop the API, restore `arclet-<day>.dump` with
`pg_restore` and unpack `files-<day>.tar.gz` of the same day into `/srv/arclet`.

## Host names

`store.`, `admin.`, `id.` and `developer.arcletos.com` show sections of the same site.
Their pages call the API on `arcletos.com`, so one sign-in covers all of them:

```sh
ARCLET_API_HOST=arcletos.com
ARCLET_WEB_ORIGINS=https://arcletos.com,https://store.arcletos.com,https://admin.arcletos.com,https://id.arcletos.com,https://developer.arcletos.com
```

The session cookie belongs to `arcletos.com` only. A browser also sends it for other
subdomains of the same site, so the API accepts exactly the listed origins there and
answers 403 to any other. List only hosts you control. Requests without an `Origin`
(consoles, the CLI, downloads) are not affected.

The proxy redirects `arclet.ostapyrih.com`, the address of Arclet OS before 0.2.29, to
`arcletos.com`. Those consoles do not follow it for the API; they update from GitHub.
Arclet CLI up to 0.2.13 refuses redirects and is still let through.

Cloud Database and Files accept `ARCLET_API_HOST` next to the original host. The proxy
must send the four Cloud Data paths of that host through the same private transport
marker, as in [`Caddyfile`](Caddyfile).
