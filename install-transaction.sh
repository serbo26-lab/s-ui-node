#!/usr/bin/env bash
# Shared by the verified installer and the native systemd updater.

sui_service() {
    local action=$1
    if [[ $init == systemd ]]; then
        case $action in
        active) systemctl is-active --quiet s-ui ;;
        enabled) systemctl is-enabled --quiet s-ui ;;
        reload) systemctl daemon-reload ;;
        *) systemctl "$action" s-ui ;;
        esac
    else
        case $action in
        active) rc-service s-ui status >/dev/null 2>&1 ;;
        enabled) [[ -e /etc/runlevels/default/s-ui ]] ;;
        reload) return 0 ;;
        enable) rc-update add s-ui default ;;
        disable) rc-update del s-ui default ;;
        *) rc-service s-ui "$action" ;;
        esac
    fi
}

sui_replace_file() {
    local source=$1 target=$2 mode=$3 temporary
    temporary=$(mktemp "${target}.XXXXXXXX") || return 1
    if cat "$source" >"$temporary" && chmod "$mode" "$temporary" && mv -f "$temporary" "$target"; then
        return 0
    fi
    rm -f "$temporary"
    return 1
}

# A menu can be a relative symlink (dangling while in the backup directory).
# Restore the entry itself, including its original ownership and permissions.
sui_restore_menu() {
    local temporary
    if [[ ! -e $backup/menu && ! -L $backup/menu ]]; then
        rm -f "$menu" || return 1
        return 0
    fi
    temporary=$(mktemp -d "${menu}.XXXXXXXX") || return 1
    if cp -a "$backup/menu" "$temporary/menu" && mv -f "$temporary/menu" "$menu"; then
        rmdir "$temporary" || return 1
        return 0
    fi
    rm -rf "$temporary"
    return 1
}

sui_transaction_exit() {
    local status=$1 recovered=1 failed_db
    trap - EXIT INT TERM
    set +e
    if [[ $status != 0 && $stopped == 1 ]]; then
        echo 'Installation failed; restoring the previous installation.' >&2
        sui_service stop
        if sui_service active; then
            echo "Service still running. Files left untouched for manual recovery: $backup" >&2
            rmdir "$lock" 2>/dev/null
            exit "$status"
        fi
        if [[ $was_enabled == 0 && $created_unit == 1 ]]; then
            # Disable before removing a fresh unit, while its definition exists.
            sui_service disable || recovered=0
        fi
        if [[ $installed == 1 ]]; then
            mv "$install_dir" "$backup/failed-installation" || recovered=0
        fi
        if [[ $moved == 1 && $recovered == 1 ]]; then
            mv "$backup/installation" "$install_dir" || recovered=0
        fi
        if [[ $external_saved == 1 ]]; then
            # Keep the failed database too; never merge migrated and old files.
            failed_db=$(mktemp -d "${db_dir}.failed.XXXXXXXX")
            if [[ -n $failed_db ]] && mv "$db_dir" "$failed_db/database"; then
                cp -a "$backup/database" "$db_dir" || recovered=0
            else
                recovered=0
            fi
        fi
        sui_restore_menu || recovered=0
        # The transaction never writes to an existing unit. Recreating it
        # from a backup could expose private settings or replace a symlink.
        if [[ $created_unit == 1 ]]; then rm -f "$unit" || recovered=0; fi
        sui_service reload || recovered=0
        if [[ $was_active == 1 && $recovered == 1 ]]; then
            sui_service start || recovered=0
        fi
        [[ $recovered == 1 ]] || echo "Automatic recovery incomplete. Recovery files: $backup" >&2
    fi
    [[ -z $candidate ]] || rm -rf "$candidate"
    rmdir "$lock" 2>/dev/null
    exit "$status"
}

sui_wait_healthy() {
    local attempt consecutive=0
    for ((attempt=0; attempt<30; attempt++)); do
        if sui_service active && "$install_dir/sui" healthcheck >/dev/null 2>&1; then
            ((consecutive+=1))
            [[ $consecutive -lt 3 ]] || return 0
        else
            consecutive=0
        fi
        sleep 1
    done
    return 1
}

# Refuse to migrate a database other than the one the service will use.
# An exported shell variable does not configure a new systemd or OpenRC unit.
sui_use_database() {
    local expected=${1:-"$install_dir/db"}
    if [[ -n ${SUI_DB_FOLDER:-} && $SUI_DB_FOLDER != "$expected" && ! $SUI_DB_FOLDER -ef $expected ]]; then
        echo 'SUI_DB_FOLDER differs from the service database. No files were changed.' >&2
        return 1
    fi
    export SUI_DB_FOLDER=$expected
}

sui_inherit_database() {
    if [[ ! -e $unit && ! -e $install_dir/sui ]]; then
        sui_use_database "$install_dir/db"
        return
    fi
    [[ $init == systemd && $unit == /etc/systemd/system/s-ui.service ]] || return 0
    local pid entry configured files folder=''
    pid=$(systemctl show s-ui --property=MainPID --value) || return 1
    if [[ $pid =~ ^[1-9][0-9]*$ ]]; then
        [[ -r /proc/$pid/environ ]] || return 1
        while IFS= read -r -d '' entry; do
            if [[ $entry == SUI_DB_FOLDER=* ]]; then
                folder=${entry#SUI_DB_FOLDER=}
                break
            fi
        done <"/proc/$pid/environ" || return 1
        sui_use_database "$folder"
        return
    fi
    [[ $pid == 0 ]] || return 1
    configured=$(systemctl show s-ui --property=Environment --value) || return 1
    files=$(systemctl show s-ui --property=EnvironmentFiles --value) || return 1
    if [[ $configured == *SUI_DB_FOLDER=* || -n $files ]]; then
        if [[ -z ${SUI_DB_FOLDER:-} ]]; then
            echo 'Export SUI_DB_FOLDER before updating a stopped service with a custom database environment.' >&2
            return 1
        fi
        # The environment file can override Environment=. Avoid sourcing
        # arbitrary configuration from a root installer.
        if [[ -z $files && $configured =~ (^|[[:space:]])SUI_DB_FOLDER=([^[:space:]]+)($|[[:space:]]) ]]; then
            sui_use_database "${BASH_REMATCH[2]}"
        fi
    else
        sui_use_database "$install_dir/db"
    fi
}

# The callback, when sourced by install.sh, handles the existing interactive
# settings/administrator prompts after migration. The standalone updater does
# not prompt and preserves the existing settings.
# Rebuild the release listing from known paths only. Never pass paths
# from the archive's checksum file to sha256sum.
sui_verify_release_files() (
    local folder=$1 with_agents=$2 file actual expected
    local -a files=(sui s-ui.sh s-ui.service install-transaction.sh SOURCE.txt)
    cd "$folder" || exit 1
    if [[ $with_agents == 1 ]]; then
        files+=(agents/manifest.json)
        for file in s-ui-node-linux-amd64 s-ui-node-linux-arm64 s-ui-node-host-linux-amd64 s-ui-node-host-linux-arm64; do
            files+=("agents/$file" "agents/$file.sha256")
        done
    fi
    actual=$(sha256sum "${files[@]}") || exit 1
    expected=$(LC_ALL=C sort SHA256SUMS) || exit 1
    [[ $(printf '%s\n' "$actual" | LC_ALL=C sort) == "$expected" ]]
)

sui_install_transaction() (
    set -e
    umask 077
    local package=$1 install_dir=$2 menu=$3 unit=$4 init=$5 callback=${6:-}
    local lock backup candidate='' moved=0 installed=0 stopped=0 external_saved=0
    local metadata=0 with_agents=0
    local was_active=0 was_enabled=0 fresh_install=0 created_unit=0 db_dir file
    [[ $init == systemd || $init == openrc ]] || exit 1
    [[ -d $package && $install_dir == /* && $menu == /* && $unit == /* ]] || exit 1
    [[ -d $(dirname "$install_dir") && ! -L $install_dir ]] || exit 1
    install_dir=$(readlink -f "$install_dir")
    [[ -n $install_dir && $install_dir != / ]] || exit 1
    for file in sui s-ui.sh s-ui.service install-transaction.sh; do
        [[ -s $package/$file && ! -L $package/$file && -f $package/$file ]] || exit 1
    done
    for file in "$menu" "$unit"; do
        if [[ ( -e $file || -L $file ) && ! -f $file ]]; then
            echo 'The service or menu path does not refer to a regular file.' >&2
            exit 1
        fi
    done
    # A pre-created directory may contain only an operator's extra files.
    [[ -e $unit || -e $install_dir/sui ]] || fresh_install=1
    sui_inherit_database
    bash -n "$package/s-ui.sh"
    bash -n "$package/install-transaction.sh"
    chmod 0755 "$package/sui"
    "$package/sui" -v >/dev/null
    # Agent delivery is optional, but a supplied bundle must be complete and
    # regular files. It only replaces local release assets, never remote agents.
    if [[ -e $package/agents || -L $package/agents ]]; then
        with_agents=1
        [[ -d $package/agents && ! -L $package/agents && -s $package/agents/manifest.json ]]
        [[ -z $(find "$package/agents" ! -type f ! -type d -print -quit) ]]
        for file in s-ui-node-linux-amd64 s-ui-node-linux-arm64 s-ui-node-host-linux-amd64 s-ui-node-host-linux-arm64; do
            [[ -f $package/agents/$file && -s $package/agents/$file.sha256 ]]
            # Never interpret filenames taken from a checksum sidecar.
            (cd "$package/agents" && [[ $(sha256sum "$file") == "$(cat "$file.sha256")" ]])
        done
        "$package/sui" verify-agents
    fi
    for file in SOURCE.txt SHA256SUMS; do
        if [[ -e $package/$file || -L $package/$file ]]; then
            [[ -f $package/$file && -s $package/$file && ! -L $package/$file ]] || exit 1
            metadata=$((metadata + 1))
        fi
    done
    if [[ $metadata != 0 ]]; then
        if [[ $metadata != 2 ]] || ! sui_verify_release_files "$package" "$with_agents"; then
            echo 'Incomplete or inconsistent release metadata.' >&2
            exit 1
        fi
    fi
    db_dir=${SUI_DB_FOLDER:-$install_dir/db}
    [[ $db_dir == /* && $db_dir != */../* && $db_dir != */.. ]] || exit 1
    if [[ -L $db_dir && ! -d $db_dir ]]; then
        echo 'The database directory link has no usable target.' >&2
        exit 1
    fi
    if [[ -e $db_dir ]]; then db_dir=$(readlink -f "$db_dir"); fi
    [[ -n $db_dir && $db_dir != / && $install_dir/ != "$db_dir/"* ]] || exit 1
    [[ ! -L $db_dir/s-ui.db ]] || exit 1
    if [[ ( -e $install_dir/sui || -e $unit ) && ( ! -f $db_dir/s-ui.db || ! -s $db_dir/s-ui.db ) ]]; then
        echo 'The existing installation has no usable database. Restore it before updating.' >&2
        exit 1
    fi
    if [[ -d $db_dir && ! -f $db_dir/s-ui.db && -n $(find "$db_dir" -mindepth 1 -maxdepth 1 -print -quit) ]]; then
        echo 'The database directory is nonempty but contains no s-ui.db; no files were changed.' >&2
        exit 1
    fi
    export SUI_DB_FOLDER=$db_dir
    lock="${install_dir}.update-lock"
    if ! mkdir "$lock"; then
        echo "Another installation owns $lock. No files were changed." >&2
        exit 1
    fi
    trap 'sui_transaction_exit $?' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    backup=$(mktemp -d "$(dirname "$install_dir")/.s-ui-backup.XXXXXXXX")
    [[ ! -e $menu ]] || cp -a "$menu" "$backup/menu"
    [[ ! -e $unit ]] || cp -a "$unit" "$backup/unit"
    if sui_service active; then was_active=1; fi
    if sui_service enabled; then was_enabled=1; fi
    if [[ $was_active == 1 ]]; then
        local stop_status=0
        sui_service stop || stop_status=$?
        if sui_service active; then
            echo 'Service still running. Installation cancelled before replacing files.' >&2
            exit 1
        fi
        stopped=1
        [[ $stop_status == 0 ]] || exit "$stop_status"
    fi
    stopped=1
    if [[ -d $db_dir && $db_dir != "$install_dir/"* ]]; then
        cp -a "$db_dir" "$backup/database"
        external_saved=1
    fi
    candidate=$(mktemp -d "$(dirname "$install_dir")/.s-ui-candidate.XXXXXXXX")
    if [[ -e $install_dir ]]; then
        mv "$install_dir" "$backup/installation"
        moved=1
        cp -a "$backup/installation/." "$candidate/"
    fi
    for file in sui s-ui.sh s-ui.service install-transaction.sh; do
        rm -f "$candidate/$file"
        cp "$package/$file" "$candidate/$file"
    done
    chmod 0755 "$candidate/sui" "$candidate/s-ui.sh" "$candidate/install-transaction.sh"
    if [[ -d $package/agents ]]; then
        rm -rf "$candidate/agents"
        cp -a "$package/agents" "$candidate/agents"
    fi
    # A legacy release without provenance must not inherit another build's identity.
    rm -f "$candidate/SOURCE.txt" "$candidate/SHA256SUMS"
    if [[ $metadata == 2 ]]; then
        cp "$package/SOURCE.txt" "$package/SHA256SUMS" "$candidate/"
        sui_verify_release_files "$candidate" "$with_agents" || exit 1
    fi
    mv "$candidate" "$install_dir"
    candidate=''
    installed=1
    sui_replace_file "$install_dir/s-ui.sh" "$menu" 0755
    # Keep existing service configuration and environment. New defaults remain
    # available alongside the binary for an administrator to compare.
    if [[ ! -e $unit ]]; then
        if [[ $init == systemd ]]; then
            sui_replace_file "$install_dir/s-ui.service" "$unit" 0644
        else
            sui_replace_file "$package/s-ui.openrc" "$unit" 0755
        fi
        created_unit=1
    fi
    sui_service reload
    "$install_dir/sui" migrate
    [[ -z $callback ]] || "$callback"
    if [[ $fresh_install == 1 ]]; then sui_service enable; fi
    if [[ $was_active == 1 || $fresh_install == 1 ]]; then
        sui_service start
        sui_wait_healthy
    fi
    stopped=0
    echo "Installation complete. Previous files: $backup"
)

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    # A transient systemd unit survives stopping the panel. Give its HTTP
    # response time to reach the browser before beginning the transaction.
    export PATH=/usr/sbin:/usr/bin:/sbin:/bin
    sleep 2
    sui_install_transaction "$1" /usr/local/s-ui /usr/bin/s-ui /etc/systemd/system/s-ui.service systemd
fi
