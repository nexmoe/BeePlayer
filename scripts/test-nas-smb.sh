#!/bin/sh
# Exercise the Store connector and folder picker against a throwaway local SMB2/3 share.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
container=
image="beeplayer-test-smb:fixture-$$"
cleanup() {
    if [ -n "$container" ]; then
        docker stop "$container" >/dev/null 2>&1 || true
    fi
    docker image rm "$image" >/dev/null 2>&1 || true
    rm -f "$work/Dockerfile" "$work/smb.conf"
    rmdir "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
cat > "$work/Dockerfile" <<'DOCKERFILE'
FROM alpine:3.22
RUN apk add --no-cache samba-server samba-common-tools && adduser -D viewer && mkdir -p /srv/media/Shows && printf '0123456789abcdefghijklmnopqrstuvwxyz' >/srv/media/Shows/Test.mp4 && printf 'nas-test-only\nnas-test-only\n' | smbpasswd -s -a viewer
COPY smb.conf /etc/samba/smb.conf
CMD ["smbd","--foreground","--no-process-group","--debug-stdout"]
DOCKERFILE
cat > "$work/smb.conf" <<'SMB'
[global]
  server role = standalone server
  server min protocol = SMB2
  security = user
  map to guest = never
  smb ports = 445
[Media]
  path = /srv/media
  read only = yes
  valid users = viewer
SMB
docker build --quiet -t "$image" "$work"
container=$(docker run --rm -d -p 127.0.0.1::445 "$image")
port=$(docker port "$container" 445/tcp)
export BEEPLAYER_TEST_SAMBA_PORT="${port#127.0.0.1:}"
CGO_ENABLED=0 go test -count=1 ./internal/app ./internal/ui/welcome -run '^TestNAS(Share|FolderPicker)Samba$'
