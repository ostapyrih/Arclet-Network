#!/bin/bash
# Prepare an already running Compose project without pulling or restarting it.
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin DOCKER_CONFIG=/root/.docker
unset DOCKER_HOST DOCKER_CONTEXT COMPOSE_FILE COMPOSE_PROJECT_NAME COMPOSE_PROFILES COMPOSE_ENV_FILES
if [[ $EUID -ne 0 || $# -ne 2 ]]; then
  echo 'Usage: sudo bash ops/install-image-deploy.sh LIVE_API_CONTAINER CI_PUBLIC_KEY_PATH' >&2
  exit 64
fi
api=$1
pub=$2
[[ "$api" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ && -f "$pub" ]]
work=$(realpath "$(dirname "$0")")
info=$(docker inspect --format '{{.State.Running}}|{{index .Config.Labels "com.docker.compose.service"}}|{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.project.working_dir"}}|{{index .Config.Labels "com.docker.compose.project.config_files"}}' "$api")
IFS='|' read -r running service project project_dir live_files <<< "$info"
[[ "$running" = true && "$service" = api && "$project" =~ ^[a-z0-9][a-z0-9_-]*$ && "$project_dir" =~ ^/[a-zA-Z0-9_./-]+$ ]]
[[ -f "$project_dir/.env" && -f "$project_dir/compose.yaml" ]]
expected="$project_dir/compose.yaml"
if [[ -f "$project_dir/compose.override.yaml" ]]; then expected+=",$project_dir/compose.override.yaml"; fi
[[ "$live_files" = "$expected" || "$live_files" = "$expected,/etc/arclet-network/compose.image.yaml" ]] ||
  { echo 'The supplied container uses an unexpected Compose file list; nothing installed.' >&2; exit 1; }
IFS=' ' read -r alg blob _ < "$pub"
[[ "$alg" = ssh-ed25519 && "$blob" =~ ^[A-Za-z0-9+/=]+$ ]]
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf 'ssh-ed25519 %s arclet-network-ci\n' "$blob" > "$tmp/public"
ssh-keygen -lf "$tmp/public" >/dev/null

account=arclet-deploy
home=/var/lib/arclet-network-ci
if getent passwd "$account" >/dev/null; then
  [[ "$(getent passwd "$account" | cut -d: -f6)" = "$home" ]] ||
     { echo 'An existing arclet-deploy account has a different home; refusing to replace it.' >&2; exit 1; }
fi
printf 'PROJECT_DIR=%q\nPROJECT_NAME=%q\nBACKUP_DIR=%q\n' "$project_dir" "$project" /var/backups/arclet-network > "$tmp/config"
printf '%s\n' '#!/bin/sh' 'exec /usr/bin/sudo -n /usr/local/sbin/arclet-network-deploy "${SSH_ORIGINAL_COMMAND:-}"' > "$tmp/entry"
printf '%s\n' 'arclet-deploy ALL=(root) NOPASSWD: /usr/local/sbin/arclet-network-deploy' > "$tmp/sudoers"
printf 'restrict,command="/usr/local/sbin/arclet-network-ci-entry" ssh-ed25519 %s arclet-network-ci\n' "$blob" > "$tmp/authorized"
visudo -cf "$tmp/sudoers" >/dev/null
for pair in "$tmp/config:/etc/arclet-network/deploy.conf" "$tmp/sudoers:/etc/sudoers.d/arclet-network-deploy" "$tmp/authorized:$home/.ssh/authorized_keys"; do
  src=${pair%%:*}
  dst=${pair#*:}
  if [[ -e "$dst" ]] && ! cmp -s "$src" "$dst"; then
    echo "Existing $dst differs; review it before replacing anything." >&2
    exit 1
  fi
done

if ! getent passwd "$account" >/dev/null; then
  useradd --system --no-create-home --home-dir "$home" --shell /bin/sh "$account"
fi
# The account can authenticate but cannot write its key restrictions or the deploy script.
install -d -o root -g root -m 755 "$home" "$home/.ssh" /etc/arclet-network
install -m 644 "$tmp/authorized" "$home/.ssh/authorized_keys"
install -m 600 "$tmp/config" /etc/arclet-network/deploy.conf
install -m 644 "$work/compose.image.yaml" /etc/arclet-network/compose.image.yaml
install -m 755 "$work/deploy-image.sh" /usr/local/sbin/arclet-network-deploy
install -m 755 "$tmp/entry" /usr/local/sbin/arclet-network-ci-entry
install -m 440 "$tmp/sudoers" /etc/sudoers.d/arclet-network-deploy
printf 'Installed the restricted CI entry point for %s; no containers were pulled or restarted.\n' "$project"
