# Arclet Network image deployment

The workflow builds and publishes a SHA-tagged multi-architecture image to
GHCR on `main`. Deployment is off until the repository variable
`ARCLET_DEPLOY_ENABLED` is exactly `true`. A deployment runs only for the
current tip of `main`; it sends the immutable image digest over a separate
restricted SSH key to an existing production Compose project.

## One-time server setup

1. Locate the **existing** Arclet Network Compose directory and the actual
   Compose project name (use the `com.docker.compose.project` label of the
   running API container). Keep its `.env`, PostgreSQL volume and proxy
   settings. If the live project uses `compose.override.yaml`, it is read after
   `compose.yaml` and before the image-only layer. The updater refuses to run
   if the active container's Compose file list does not match that order.
   Never guess a new project name for a live upgrade.
2. Install `ops/deploy-image.sh` as `/usr/local/sbin/arclet-network-deploy`
   (root-owned, mode 0755), and `ops/compose.image.yaml` as
   `/etc/arclet-network/compose.image.yaml` (root-owned, mode 0644).
   Keep these paths, their parent directories, the Compose files and the
   project `.env` inaccessible to writes by the CI SSH user. Create a
   root-owned mode-0600 `/etc/arclet-network/deploy.conf` containing the
   verified values, for example:

   ```sh
   PROJECT_DIR=/srv/Arclet-Network
   PROJECT_NAME=arclet-network
   BACKUP_DIR=/var/backups/arclet-network
   ```

3. Use a dedicated **non-root** SSH user for CI. Do not add it to the Docker
   group. Its key must be restricted in `authorized_keys`:

   ```text
   restrict,command="/usr/local/sbin/arclet-network-ci-entry" ssh-ed25519 <CI public key>
   ```

   The root-owned entry wrapper executes only the deployment program:

   ```sh
   #!/bin/sh
   exec /usr/bin/sudo -n /usr/local/sbin/arclet-network-deploy "${SSH_ORIGINAL_COMMAND:-}"
   ```

   Validate a single matching sudoers rule with `visudo`. The unprivileged user
   must not be able to modify either program. The deployment script rejects
   everything except one `deploy ghcr.io/ostapyrih/arclet-network@sha256:…`
   argument. Use a different temporary key for interactive setup, remove it
   afterward, and never put that key into GitHub Actions.
4. Verify the GHCR package is accessible from the Docker daemon. If it is
   private, authenticate Docker as root using a securely supplied read-only
   package credential restricted to this package where possible. Do not store
   the credential in the repository or pass it as an SSH command argument.
   Backups land in `BACKUP_DIR` with private permissions; monitor available
   space and arrange the server's usual retention and off-host backups.

## GitHub setup and first deployment

- Create the `production` GitHub environment. Add `ARCLET_DEPLOY_SSH_KEY`
  there as an environment secret. Set environment variables
  `ARCLET_DEPLOY_HOST`, `ARCLET_DEPLOY_USER`, `ARCLET_DEPLOY_PORT` (optional,
  defaults to 22), and `ARCLET_DEPLOY_KNOWN_HOSTS`. Use the host key verified
  out of band by the operator. For a non-default port, use the
  `[hostname]:port` format in known_hosts. Do not disable host verification.
- Wait for a green image build. Confirm a fresh successful Arclet-Store Pages
  publication before enabling the listing-publish flow in Network.
- Enable the repository variable `ARCLET_DEPLOY_ENABLED=true` only after
  checking the server setup. Start the workflow on `main` manually for the
  first rollout, then inspect Actions and the public readiness endpoint.
- An update pulls the exact digest, takes a PostgreSQL dump, runs transactional
  migrations with the old API still running, then replaces just the API. If
  the new API is not ready, the script restores the preceding image and fails
  the job. It **does not** undo SQL; use backward-compatible migrations and
  retain the backup. It never tears down the Compose project or recreates the
  DB volume. Do not run `deploy.sh` alongside the forced-command updater;
  use the same release procedure consistently.
