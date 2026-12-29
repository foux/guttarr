#!/bin/sh
set -eu

# Default to running guttarr when no command (or only flags) are provided.
if [ "$#" -eq 0 ]; then
    set -- /usr/local/bin/guttarr
elif [ "${1#-}" != "$1" ]; then
    set -- /usr/local/bin/guttarr "$@"
fi

validate_umask() {
    case "$1" in
        [0-7][0-7][0-7]|0[0-7][0-7][0-7])
            return 0
            ;;
        *)
            echo "ERROR: UMASK must be a 3- or 4-digit octal mask (e.g. 002, 022, 0022; got '$1')." >&2
            exit 1
            ;;
    esac
}

validate_id() {
    name="$1"
    val="$2"
    case "$val" in
        ''|*[!0-9]*)
            echo "ERROR: ${name} must be a positive integer (got '${val}')." >&2
            exit 1
            ;;
        0|0*)
            echo "ERROR: ${name} must be a non-zero positive integer without leading zeros (got '${val}'). Refusing to run Guttarr as root (0)." >&2
            exit 1
            ;;
    esac
    if [ "${#val}" -gt 10 ] || [ "$val" -gt 2147483647 ]; then
        echo "ERROR: ${name} exceeds maximum supported ID 2147483647 (got '${val}')." >&2
        exit 1
    fi
}

# Validate and apply UMASK in both non-root and root-dropped modes.
UMASK_VALUE="${UMASK:-0022}"
validate_umask "$UMASK_VALUE"
umask "$UMASK_VALUE"

CURRENT_UID="$(id -u)"
CURRENT_GID="$(id -g)"

# Non-root bypass path: container started explicitly with --user / user: UID:GID
# or Kubernetes securityContext.runAsNonRoot. Skip privilege, passwd, and chown steps.
if [ "$CURRENT_UID" -ne 0 ]; then
    if [ -n "${PUID:-}" ] || [ -n "${PGID:-}" ]; then
        if [ "${PUID:-$CURRENT_UID}" != "$CURRENT_UID" ] || [ "${PGID:-$CURRENT_GID}" != "$CURRENT_GID" ]; then
            echo "NOTE: Container started as non-root (${CURRENT_UID}:${CURRENT_GID}); ignoring PUID/PGID environment variables." >&2
        fi
    fi
    exec "$@"
fi

# Root startup path: validate PUID/PGID, adjust guttarr user/group, ensure
# ownership of GUTTARR_DATA_DIR only, and drop privileges via su-exec.
TARGET_UID="${PUID:-1000}"
TARGET_GID="${PGID:-1000}"

validate_id "PUID" "$TARGET_UID"
validate_id "PGID" "$TARGET_GID"

DATA_DIR="${GUTTARR_DATA_DIR:-/config}"

# Sync guttarr user/group entries so UID/GID resolution and HOME stay consistent.
cur_uid="$(id -u guttarr 2>/dev/null || true)"
cur_gid="$(id -g guttarr 2>/dev/null || true)"

if [ "$cur_uid" != "$TARGET_UID" ] || [ "$cur_gid" != "$TARGET_GID" ]; then
    if [ -n "$cur_uid" ]; then
        deluser guttarr
    fi
    if awk -F: '$1 == "guttarr" { found=1 } END { exit !found }' /etc/group; then
        delgroup guttarr
    fi

    target_group="$(awk -F: -v gid="$TARGET_GID" '$3 == gid { print $1; exit }' /etc/group)"
    if [ -z "$target_group" ]; then
        addgroup -S -g "$TARGET_GID" guttarr
        target_group="guttarr"
    fi

    existing_user="$(awk -F: -v uid="$TARGET_UID" '$3 == uid { print $1; exit }' /etc/passwd)"
    if [ -z "$existing_user" ]; then
        adduser -S -D -H -h "$DATA_DIR" -u "$TARGET_UID" -G "$target_group" guttarr
    fi
fi

# Ensure GUTTARR_DATA_DIR exists and is owned by TARGET_UID:TARGET_GID without
# crossing filesystems (-xdev), following symlinks (-h), or touching media mounts.
if [ -n "$DATA_DIR" ]; then
    normalized_dir="$DATA_DIR"
    while [ "${#normalized_dir}" -gt 1 ] && [ "${normalized_dir%/}" != "$normalized_dir" ]; do
        normalized_dir="${normalized_dir%/}"
    done
    if [ "$normalized_dir" = "/" ]; then
        echo "ERROR: Refusing to adjust ownership of root directory '/'." >&2
        exit 1
    fi

    mkdir -p "$DATA_DIR"
    find_target="$DATA_DIR"
    case "$find_target" in
        -*) find_target="./$find_target" ;;
    esac
    find "$find_target" -xdev \( ! -user "$TARGET_UID" -o ! -group "$TARGET_GID" \) -exec chown -h "${TARGET_UID}:${TARGET_GID}" {} +
fi

exec su-exec "${TARGET_UID}:${TARGET_GID}" "$@"
