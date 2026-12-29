#!/usr/bin/env sh
set -eu

if [ "$#" -ne 1 ]; then
    echo "Usage: $0 <docker-image-ref>" >&2
    exit 2
fi

IMAGE="$1"
RUN_ID="$$"
CONTAINERS=""
VOLUMES=""

cleanup() {
    for c in $CONTAINERS; do
        docker rm -f "$c" >/dev/null 2>&1 || true
    done
    for v in $VOLUMES; do
        docker volume rm -f "$v" >/dev/null 2>&1 || true
    done
}
trap cleanup EXIT INT TERM

fail() {
    echo "FAIL: $*" >&2
    exit 1
}

new_volume() {
    v="guttarr-smoke-${1}-${RUN_ID}"
    docker volume create "$v" >/dev/null
    VOLUMES="$VOLUMES $v"
    printf '%s' "$v"
}

register_container() {
    CONTAINERS="$CONTAINERS $1"
}

wait_healthy() {
    cid="$1"
    i=0
    while [ "$i" -lt 30 ]; do
        if docker exec "$cid" wget -qO- http://127.0.0.1:8787/api/v1/health >/dev/null 2>&1; then
            return 0
        fi
        state="$(docker inspect -f '{{.State.Running}}' "$cid" 2>/dev/null || echo false)"
        if [ "$state" != "true" ]; then
            echo "--- Container logs ($cid) ---" >&2
            docker logs "$cid" >&2 || true
            fail "container $cid exited before becoming healthy"
        fi
        i=$((i + 1))
        sleep 0.5
    done
    echo "--- Container logs ($cid) ---" >&2
    docker logs "$cid" >&2 || true
    fail "timed out waiting for $cid /api/v1/health"
}

assert_proc1() {
    cid="$1"
    exp_uid="$2"
    exp_gid="$3"
    exp_umask="$4"

    status="$(docker exec "$cid" cat /proc/1/status)"
    proc_name="$(printf '%s\n' "$status" | awk '/^Name:/ { print $2 }')"
    proc_uid="$(printf '%s\n' "$status" | awk '/^Uid:/ { print $2,$3,$4,$5 }')"
    proc_gid="$(printf '%s\n' "$status" | awk '/^Gid:/ { print $2,$3,$4,$5 }')"
    proc_umask="$(printf '%s\n' "$status" | awk '/^Umask:/ { print $2 }')"

    [ "$proc_name" = "guttarr" ] || fail "$cid: expected PID 1 Name=guttarr, got '$proc_name'"
    [ "$proc_uid" = "$exp_uid $exp_uid $exp_uid $exp_uid" ] || fail "$cid: expected PID 1 Uid=$exp_uid, got '$proc_uid'"
    [ "$proc_gid" = "$exp_gid $exp_gid $exp_gid $exp_gid" ] || fail "$cid: expected PID 1 Gid=$exp_gid, got '$proc_gid'"
    [ "$proc_umask" = "$exp_umask" ] || fail "$cid: expected PID 1 Umask=$exp_umask, got '$proc_umask'"
}

assert_owner() {
    cid="$1"
    path="$2"
    exp="$3"
    got="$(docker exec "$cid" stat -c '%u:%g' "$path")"
    [ "$got" = "$exp" ] || fail "$cid: expected $path owner=$exp, got '$got'"
}

echo "==> [1/6] PUID=1000 PGID=200 UMASK=002 (auto-chown /config, read-only /media untouched, restart idempotent)"
vol_cfg="$(new_volume puid-cfg)"
vol_media="$(new_volume puid-media)"
docker run --rm --user 0:0 --entrypoint sh -v "${vol_cfg}:/config" -v "${vol_media}:/media" "$IMAGE" -c \
    'touch /config/legacy.txt && chown 0:0 /config /config/legacy.txt && touch /media/comic.cbz && chown 0:0 /media /media/comic.cbz'

cid="guttarr-smoke-puid-${RUN_ID}"
register_container "$cid"
docker run -d --name "$cid" \
    -e PUID=1000 -e PGID=200 -e UMASK=002 \
    -v "${vol_cfg}:/config" \
    -v "${vol_media}:/media:ro" \
    "$IMAGE" >/dev/null
wait_healthy "$cid"
assert_proc1 "$cid" 1000 200 0002
assert_owner "$cid" /config 1000:200
assert_owner "$cid" /config/legacy.txt 1000:200
assert_owner "$cid" /config/guttarr.db 1000:200
assert_owner "$cid" /config/master.key 1000:200
assert_owner "$cid" /media/comic.cbz 0:0

docker restart "$cid" >/dev/null
wait_healthy "$cid"
assert_proc1 "$cid" 1000 200 0002
docker rm -f "$cid" >/dev/null

echo "==> [2/6] Non-root bypass (--user 1000:200 with --read-only rootfs and UMASK=0027)"
vol_nonroot="$(new_volume nonroot-cfg)"
docker run --rm --user 0:0 --entrypoint sh -v "${vol_nonroot}:/config" "$IMAGE" -c \
    'chown 1000:200 /config'

cid="guttarr-smoke-nonroot-${RUN_ID}"
register_container "$cid"
docker run -d --name "$cid" \
    --user 1000:200 \
    --read-only \
    --tmpfs /tmp \
    -e UMASK=0027 \
    -v "${vol_nonroot}:/config" \
    "$IMAGE" >/dev/null
wait_healthy "$cid"
assert_proc1 "$cid" 1000 200 0027
assert_owner "$cid" /config/guttarr.db 1000:200
assert_owner "$cid" /config/master.key 1000:200
docker rm -f "$cid" >/dev/null

echo "==> [3/6] Existing Alpine GID collision (Unraid-style PUID=99 PGID=100)"
vol_unraid="$(new_volume unraid-cfg)"
cid="guttarr-smoke-unraid-${RUN_ID}"
register_container "$cid"
docker run -d --name "$cid" \
    -e PUID=99 -e PGID=100 \
    -v "${vol_unraid}:/config" \
    "$IMAGE" >/dev/null
wait_healthy "$cid"
assert_proc1 "$cid" 99 100 0022
assert_owner "$cid" /config/guttarr.db 99:100
docker rm -f "$cid" >/dev/null

echo "==> [4/6] Default startup without PUID/PGID/UMASK (drops to 1000:1000, umask 0022)"
vol_default="$(new_volume default-cfg)"
cid="guttarr-smoke-default-${RUN_ID}"
register_container "$cid"
docker run -d --name "$cid" \
    -v "${vol_default}:/config" \
    "$IMAGE" >/dev/null
wait_healthy "$cid"
assert_proc1 "$cid" 1000 1000 0022
assert_owner "$cid" /config/guttarr.db 1000:1000
docker rm -f "$cid" >/dev/null

echo "==> [5/6] Symlink inside /config is not followed during chown"
vol_symlink="$(new_volume symlink-cfg)"
docker run --rm --user 0:0 --entrypoint sh -v "${vol_symlink}:/config" "$IMAGE" -c \
    'ln -s /etc/hosts /config/evil-link'
hosts_owner="$(docker run --rm -e PUID=1000 -e PGID=200 -v "${vol_symlink}:/config" "$IMAGE" stat -c '%u:%g' /etc/hosts)"
[ "$hosts_owner" = "0:0" ] || fail "symlink target /etc/hosts owner changed to '$hosts_owner'"

echo "==> [6/6] Invalid PUID/PGID/UMASK values are rejected"
for env_args in \
    "PUID=0" \
    "PGID=0" \
    "PUID=abc" \
    "PGID=-1" \
    "PUID=01000" \
    "PUID=999999999999" \
    "UMASK=999" \
    "UMASK=1022" \
    "UMASK=abc"
do
    if docker run --rm -e "$env_args" "$IMAGE" true >/dev/null 2>&1; then
        fail "expected container to reject invalid env '$env_args'"
    fi
done

echo "ALL DOCKER SMOKE TESTS PASSED"
