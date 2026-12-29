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
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

fail() {
    echo "FAIL: $*" >&2
    exit 1
}

create_volume() {
    docker volume create "$1" >/dev/null
    VOLUMES="$VOLUMES $1"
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

assert_rejected() {
    desc="$1"
    shift
    rc=0
    out="$(docker run --rm "$@" "$IMAGE" true 2>&1)" || rc=$?
    [ "$rc" -eq 1 ] || fail "expected exit 1 rejecting ${desc}, got ${rc} (output: ${out})"
    case "$out" in
        *"ERROR:"*) ;;
        *) fail "expected validation ERROR message rejecting ${desc}, got: ${out}" ;;
    esac
}

echo "==> [1/7] PUID=1000 PGID=200 UMASK=002 (auto-chown /config, read-only /media untouched, restart idempotent)"
vol_cfg="guttarr-smoke-puid-cfg-${RUN_ID}"
vol_media="guttarr-smoke-puid-media-${RUN_ID}"
create_volume "$vol_cfg"
create_volume "$vol_media"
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

echo "==> [2/7] Non-root bypass (--user 1000:200 with --read-only rootfs, UMASK=0027, empty GUTTARR_DATA_DIR)"
vol_nonroot="guttarr-smoke-nonroot-cfg-${RUN_ID}"
create_volume "$vol_nonroot"
docker run --rm --user 0:0 --entrypoint sh -v "${vol_nonroot}:/config" "$IMAGE" -c \
    'chown 1000:200 /config'

cid="guttarr-smoke-nonroot-${RUN_ID}"
register_container "$cid"
docker run -d --name "$cid" \
    --user 1000:200 \
    --read-only \
    --tmpfs /tmp \
    -e UMASK=0027 \
    -e GUTTARR_DATA_DIR= \
    -v "${vol_nonroot}:/config" \
    "$IMAGE" >/dev/null
wait_healthy "$cid"
assert_proc1 "$cid" 1000 200 0027
assert_owner "$cid" /config/guttarr.db 1000:200
assert_owner "$cid" /config/master.key 1000:200
docker rm -f "$cid" >/dev/null

echo "==> [3/7] Existing Alpine GID collision (Unraid-style PUID=99 PGID=100)"
vol_unraid="guttarr-smoke-unraid-cfg-${RUN_ID}"
create_volume "$vol_unraid"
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

echo "==> [4/7] Default startup without PUID/PGID/UMASK (drops to 1000:1000, umask 0022)"
vol_default="guttarr-smoke-default-cfg-${RUN_ID}"
create_volume "$vol_default"
cid="guttarr-smoke-default-${RUN_ID}"
register_container "$cid"
docker run -d --name "$cid" \
    -v "${vol_default}:/config" \
    "$IMAGE" >/dev/null
wait_healthy "$cid"
assert_proc1 "$cid" 1000 1000 0022
assert_owner "$cid" /config/guttarr.db 1000:1000
docker rm -f "$cid" >/dev/null

echo "==> [5/7] Symlink inside /config is not followed during chown"
vol_symlink="guttarr-smoke-symlink-cfg-${RUN_ID}"
create_volume "$vol_symlink"
docker run --rm --user 0:0 --entrypoint sh -v "${vol_symlink}:/config" "$IMAGE" -c \
    'ln -s /etc/hosts /config/evil-link'
hosts_owner="$(docker run --rm -e PUID=1000 -e PGID=200 -v "${vol_symlink}:/config" "$IMAGE" stat -c '%u:%g' /etc/hosts)"
[ "$hosts_owner" = "0:0" ] || fail "symlink target /etc/hosts owner changed to '$hosts_owner'"

echo "==> [6/7] Symlink component in GUTTARR_DATA_DIR is rejected before mkdir/chown"
vol_sympath="guttarr-smoke-sympath-cfg-${RUN_ID}"
vol_symmedia="guttarr-smoke-sympath-media-${RUN_ID}"
create_volume "$vol_sympath"
create_volume "$vol_symmedia"
docker run --rm --user 0:0 --entrypoint sh -v "${vol_sympath}:/config" -v "${vol_symmedia}:/media" "$IMAGE" -c \
    'ln -s /media /config/alias && touch /media/keep.txt && chown 0:0 /media /media/keep.txt'
assert_rejected "symlink component /config/alias/cache" \
    -e PUID=1000 -e PGID=200 -e GUTTARR_DATA_DIR=/config/alias/cache \
    -v "${vol_sympath}:/config" -v "${vol_symmedia}:/media"
media_check="$(docker run --rm --user 0:0 --entrypoint sh -v "${vol_symmedia}:/media" "$IMAGE" -c \
    'test ! -e /media/cache && stat -c "%u:%g" /media/keep.txt')"
[ "$media_check" = "0:0" ] || fail "symlink component test mutated /media (got: $media_check)"

echo "==> [7/7] Invalid PUID/PGID/UMASK/GUTTARR_DATA_DIR values are rejected with exit 1 + ERROR"
for env_args in \
    "PUID=0" \
    "PGID=0" \
    "PUID=abc" \
    "PGID=-1" \
    "PUID=01000" \
    "PUID=999999999999" \
    "UMASK=999" \
    "UMASK=1022" \
    "UMASK=abc" \
    "GUTTARR_DATA_DIR=/" \
    "GUTTARR_DATA_DIR=///" \
    "GUTTARR_DATA_DIR=/./" \
    "GUTTARR_DATA_DIR=/config/.." \
    "GUTTARR_DATA_DIR=.."
do
    assert_rejected "env '${env_args}'" -e "$env_args"
done

echo "ALL DOCKER SMOKE TESTS PASSED"
