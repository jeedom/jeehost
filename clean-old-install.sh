#!/bin/bash
# Purge d'une installation NATIVE sur une machine DEDIEE, Debian 11/12/13.
# Version 2.4 - 2026-10-22. Aucune sauvegarde n'est creee.
# Sources : jeedom/core/master/install/install.sh et resources/install_nodejs.sh.
# Limites : pas de remise a zero de Debian, pas d'effacement securise du disque,
# pas de suppression des sauvegardes distantes ni d'une BDD distante.
# Paquets de la pile native, outils de compilation et services de plugins.
# Autoremove final des dependances orphelines, avec controle du plan APT.
# Aucun paquet noyau cible.
set -Eeuo pipefail
export LC_ALL=C
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077

MODE=preview
YES=0
declare -a EXTRA_PATHS=() EXTRA_PACKAGES=() PACKAGES=() PATHS=() UNITS=()
declare -A PROTECTED=() KNOWN=()
WORK=''
CRON_WAS_ACTIVE=0

die() { printf 'ERREUR : %s\n' "$*" >&2; exit 1; }
say() { printf '\n%s\n' "$*"; }
usage() {
    cat <<'EOF'
Usage : sudo bash clean-old-install.sh [--preview | --purge] [--yes]
              [--extra-path /chemin/a/supprimer] [--extra-package paquet]

Sans option : apercu uniquement, aucune modification de la machine.
--purge     : detruit le perimetre affiche, avec confirmation.
--yes       : avec --purge, ne demande pas de confirmation.
--extra-path : supprime aussi ce dossier/fichier local, option repetable.
--extra-package : purge aussi ce paquet APT, option repetable.

MACHINE DEDIEE UNIQUEMENT : tout /var/www et toutes les BDD MySQL/MariaDB
locales sont supprimes, ainsi que PHP, Apache et Node.js.
Les paquets applicatifs, outils de compilation, Mosquitto, OpenVPN, Easy-RSA,
Exim, outils audio/Lua/serie/CAN et cartes a puce sont purges s'ils sont presents.
Un paquet absent est ignore.
Puis apt-get autoremove retire les dependances orphelines.
Les paquets systeme proteges sont conserves.
Les fichiers de sauvegarde Jeedom reconnaissables sont recherches dans
/root, /home, /srv, /opt, /var/backups, /tmp et /var/tmp, sans franchir
les sous-montages. Ajouter explicitement tout emplacement personnalise.
Les partages reseau et les BDD distantes sont hors scope.
EOF
}

protected_name() {
    # Controle du plan APT : noyau, demarrage, acces reseau et outils systeme.
    case "${1%%:*}" in
        linux-libc-dev) return 1 ;; # en-tetes C, pas un noyau demarrable
        apt|apt-*|dpkg|base-*|debian-*|bash|dash|coreutils|util-linux*|mount|fdisk|login|passwd|sudo|sudo-ldap|openssh-*|systemd*|sysvinit*|init|init-*|initramfs-*|udev|dbus*|kmod|linux-*|grub*|shim*|firmware-*|raspi*|raspberrypi*|armbian*|u-boot*|flash-kernel|dkms|network-manager*|ifupdown*|iproute2|iputils-*|netplan*|dhcpcd*|isc-dhcp-*|resolvconf|openresolv|connman*|cloud-init*|cloud-guest-utils|qemu-guest-agent|open-vm-tools*|cron|cron-daemon-common|cronie*|cronie-daemon|anacron|ca-certificates|openssl|python3|python3-minimal|ntp*|chrony|systemd-timesyncd)
            return 0 ;;
    esac
    return 1
}

# Liste explicite de la pile native et des outils devenus inutiles sur l'hote.
# Les outils systeme (APT, Python, SSH, cron, NTP, curl/wget, etc.) restent.
# Les familles PHP/MariaDB/Apache incluent leurs paquets concrets versionnes.
target_package() {
    case "${1%%:*}" in
        apache2|apache2-bin|apache2-data|apache2-utils|libapache2-mod-php|libapache2-mod-php[0-9]*|php|php-json|php-mysql|php-curl|php-gd|php-imap|php-xml|php-opcache|php-soap|php-xmlrpc|php-common|php-dev|php-zip|php-ssh2|php-mbstring|php-ldap|php-yaml|php-snmp|php[0-9]*|mariadb-*|mysql-common|galera-[0-9]*|nodejs|nodejs-doc|npm|composer) return 0 ;;
        software-properties-common|unzip|locate|mlocate|plocate|telnet|inetutils-telnet|dos2unix|htop|iotop|vim|vim-runtime|iftop|smbclient|git|git-man|python-pip|python3-pip|ssl-cert|xvfb|cutycapt|xauth|at|libav-tools|espeak|espeak-data|mbrola|net-tools|nmap|ffmpeg|gettext|chromium|chromium-common|chromium-sandbox|librsync-dev|build-essential) return 0 ;;
        # Ne pas confondre gcc-N (compilateur) avec gcc-N-base (execution).
        autoconf|automake|autotools-dev|binutils|binutils-common|binutils-*-linux-gnu|gcc|gcc-[0-9]|gcc-[0-9][0-9]|cpp|cpp-[0-9]|cpp-[0-9][0-9]|make|m4|cargo|rustc|rust-gdb|libstd-rust-dev|gdb|libc6-dbg|libc-devtools|dpkg-dev|fakeroot|pkg-config|libtool|libtool-bin|manpages-dev) return 0 ;;
        libc6-dev|libc-dev-bin|libcrypt-dev|libgcc-[0-9]*-dev|linux-libc-dev|libcurl4-openssl-dev|libexpat1-dev|libffi-dev|libjansson-dev|libjson-c-dev|libltdl-dev|liblua5.1-0-dev|libmosquitto-dev|libpaho-mqtt-dev|libncurses-dev|libncurses5-dev|libnsl-dev|libtirpc-dev|libreadline-dev|libssl-dev|zlib1g-dev|python3-dev|python3.[0-9]*-dev|libpython3-dev|libpython3.[0-9]*-dev) return 0 ;;
        mosquitto|openvpn|easy-rsa|exim4-config|exim4-daemon-light|sox|libsox-fmt-*|libttspico-utils) return 0 ;;
        libsox3|libttspico0|libttspico-data|libmosquitto1|lua5.1|read-edid|qrencode|xdg-user-dirs|tasksel|tasksel-data|can-utils|minicom|lrzsz|opensc|opensc-pkcs11|pcscd|libccid) return 0 ;;
    esac
    return 1
}

protected_package() {
    # Tasksel sert a l'installation ; ses anciennes priorites ne doivent pas
    # bloquer le nettoyage (Debian #1055016). Essential/required restent proteges.
    case "${1%%:*}" in
        tasksel|tasksel-data)
            [[ $2 == yes || $3 == required ]] && return 0
            return 1 ;;
    esac
    [[ $2 == yes || $3 == required || $3 == important ]] || protected_name "$1"
}

collect_packages() {
    local p state essential priority
    PACKAGES=(); KNOWN=(); PROTECTED=()
    while IFS='|' read -r p state essential priority; do
        [[ $state != not-installed ]] || continue
        KNOWN["$p"]=1
        KNOWN["${p%%:*}"]=1
        if protected_package "$p" "$essential" "$priority"; then
            PROTECTED["$p"]=1; PROTECTED["${p%%:*}"]=1
        fi
        if target_package "$p"; then
            if [[ ${PROTECTED[$p]:-0} == 1 ]]; then
                printf 'Conserve (composant systeme) : %s\n' "$p"
            else
                PACKAGES+=("$p")
            fi
        fi
    done < "$1"
    for p in "${EXTRA_PACKAGES[@]}"; do
        if [[ ${KNOWN[$p]:-0} != 1 ]]; then
            printf 'Ignore (paquet absent) : %s\n' "$p"
            continue
        fi
        [[ ${PROTECTED[$p]:-0} != 1 ]] && ! protected_name "$p" || die "Paquet protege : $p"
        PACKAGES+=("$p")
    done
}

check_extra_path() {
    local p=$1
    [[ $p == /* && $p != *$'\n'* && $p != *$'\t'* ]] || return 1
    # Canonicaliser AVANT d'appliquer les limites (.. et liens symboliques).
    p=$(realpath -m -- "$p") || return 1
    case "$p" in
        /var/lib/apt|/var/lib/apt/*|/var/lib/dpkg|/var/lib/dpkg/*|/var/lib/systemd|/var/lib/systemd/*|/var/lib/dbus|/var/lib/dbus/*|/var/lib/ucf|/var/lib/ucf/*|/var/lib/initramfs-tools|/var/lib/initramfs-tools/*|/var/lib/cloud|/var/lib/cloud/*) return 1 ;;
    esac
    case "$p" in
        /root/*|/home/*/*|/srv/*|/opt/*|/mnt/*|/media/*|/data/*|/var/backups/*|/var/lib/*|/var/log/*|/var/www/*) ;;
        *) return 1 ;;
    esac
    printf '%s\n' "$p"
}

filter_config() {
    local kind=$1 file=$2
    case "$kind" in
        cron) awk '!/jeedom/ && !/\/var\/www\// {print}' "$file" ;;
        sudo) awk '!/jeedom/ && !/^[ \t]*www-data[ \t].*NOPASSWD[ \t]*:/ {print}' "$file" ;;
        fstab) awk '$2 != "/tmp/jeedom" && $2 != "/tmp/jeedom/" {print}' "$file" ;;
        sysctl) awk '!/^[ \t]*vm\.swappiness[ \t]*=[ \t]*10[ \t]*(#.*)?$/ {print}' "$file" ;;
        apt) awk '!/repo\.jeedom\.com|deb\.nodesource\.com|packages\.sury\.org\/php/ {print}' "$file" ;;
        *) return 1 ;;
    esac
}

edit_config() {
    local kind=$1 file=$2 temp
    [[ -f $file ]] || return 0
    [[ ! -L $file ]] || die "Configuration symbolique a traiter manuellement : $file"
    temp=$(mktemp "${file}.purge-jeedom.XXXXXX")
    filter_config "$kind" "$file" > "$temp"
    if cmp -s -- "$file" "$temp"; then rm -f -- "$temp"; return; fi
    chown --reference="$file" "$temp"
    chmod --reference="$file" "$temp"
    if [[ $kind == sudo ]] && ! visudo -cf "$temp"; then
        rm -f -- "$temp"
        die "Validation sudoers echouee : $file reste intact."
    fi
    if [[ $file == /etc/rc.local ]] && ! bash -n "$temp"; then
        rm -f -- "$temp"
        die 'rc.local contient un bloc complexe : nettoyage manuel requis, fichier inchange.'
    fi
    mv -f -- "$temp" "$file"
}

has_mount_inside() {
    local p=$1 m mounts
    [[ -d $p ]] || return 1
    mounts=$(findmnt -rn -o TARGET) || die 'Impossible de lire les montages.'
    while IFS= read -r m; do
        # findmnt --raw echappe les espaces sous la forme \x20.
        m=$(printf '%b' "$m")
        [[ $m == "$p" || $m == "$p/"* ]] && return 0
    done <<< "$mounts"
    return 1
}

local_filesystem() {
    local fs
    fs=$(findmnt -n -o FSTYPE --target "$1") || return 1
    case "$fs" in
        ext2|ext3|ext4|xfs|btrfs|f2fs|zfs|jfs|reiserfs|bcachefs|overlay|tmpfs|ramfs) return 0 ;;
    esac
    return 1
}

check_delete_path() {
    local p=$1 canonical
    [[ -e $p || -L $p ]] || return 0
    # Un lien final est supprime comme lien ; jamais suivi vers sa cible.
    canonical=$(realpath -m -- "$(dirname -- "$p")")/$(basename -- "$p")
    [[ $canonical == "$p" ]] || die "Parent symbolique : $p -> $canonical ; traiter explicitement la cible."
    if [[ -L $p ]]; then
        local_filesystem "$(dirname -- "$p")" || die "Systeme de fichiers distant/non reconnu : $p"
    else
        local_filesystem "$p" || die "Systeme de fichiers distant/non reconnu : $p"
    fi
    if [[ $p != /tmp/jeedom ]] && has_mount_inside "$p"; then
        die "Montage detecte dans $p : nettoyer ce volume explicitement avant de relancer."
    fi
}

validate_plan() {
    local plan=$1 verb package rest
    while read -r verb package rest; do
        case "$verb" in
            Inst) die "APT voudrait installer $package : nettoyage interrompu." ;;
            Remv|Purg)
                if protected_name "$package" || [[ ${PROTECTED[$package]:-0} == 1 || ${PROTECTED[${package%%:*}]:-0} == 1 ]]; then
                    die "APT voudrait supprimer un composant Debian protege : $package"
                fi ;;
        esac
    done < "$plan"
}

cleanup() {
    local rc=$?
    trap - EXIT
    if (( CRON_WAS_ACTIVE )); then
        if ! systemctl start cron.service; then
            printf 'ERREUR : relancer cron manuellement.\n' >&2
            rc=1
        fi
    fi
    [[ -z $WORK ]] || rm -rf -- "$WORK"
    exit "$rc"
}

main() {
    local state path f u answer plan mounts pid args
    local -a apt_args=() plan_args=() processes=() scan_roots=()
    while (($#)); do
        case "$1" in
            --preview) MODE=preview ;;
            --purge) MODE=purge ;;
            --yes) YES=1 ;;
            --extra-path)
                (($# >= 2)) || die "Chemin manquant."
                path=$(check_extra_path "$2") || die "Chemin additionnel refuse : $2"
                EXTRA_PATHS+=("$path"); shift ;;
            --extra-package)
                (($# >= 2)) || die "Paquet manquant."
                [[ $2 =~ ^[a-z0-9][a-z0-9+.-]*(:[a-z0-9]+)?$ ]] || die "Nom de paquet invalide."
                EXTRA_PACKAGES+=("$2"); shift ;;
            -h|--help) usage; return ;;
            *) die "Option inconnue : $1" ;;
        esac
        shift
    done
    (( EUID == 0 )) || die "Lancer avec sudo ou root."
    # shellcheck source=/etc/os-release
    . /etc/os-release
    [[ ${ID:-} == debian && ${VERSION_ID:-} =~ ^(11|12|13)$ ]] || die "Debian 11, 12 ou 13 requis."
    [[ -d /run/systemd/system ]] || die "Un hote Debian avec systemd actif est requis."
    for u in apt-get dpkg-query realpath findmnt awk find sort systemctl ps getent crontab visudo; do
        command -v "$u" >/dev/null || die "Commande requise absente : $u"
    done
    WORK=$(mktemp -d /tmp/purge-jeedom.XXXXXX)
    trap cleanup EXIT
    trap 'printf "ERREUR ligne %s : purge incomplete.\n" "$LINENO" >&2' ERR
    dpkg-query -W -f='${binary:Package}|${db:Status-Status}|${Essential}|${Priority}\n' > "$WORK/packages"
    collect_packages "$WORK/packages"
    PATHS=(/var/www /etc/jeedom /var/lib/jeedom /var/log/jeedom /opt/jeedom /srv/jeedom
        /tmp/jeedom /var/tmp/jeedom /etc/apache2 /var/lib/apache2 /var/log/apache2 /var/cache/apache2
        /etc/php /var/lib/php /var/log/php /etc/mysql /var/lib/mysql /var/lib/mysql-files /var/lib/mysql-keyring
        /var/log/mysql /var/log/mariadb /var/backups/mysql /var/backups/mariadb
        /var/spool/cron/atjobs /var/spool/cron/atspool
        /usr/local/lib/node_modules /usr/lib/node_modules /usr/local/include/node
        /usr/local/bin/node /usr/local/bin/nodejs /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/corepack
        /usr/local/bin/yarn /usr/local/bin/yarnpkg /usr/local/bin/pm2 /usr/local/bin/composer
        /etc/systemd/system/apache2.service.d /etc/systemd/system/mariadb.service.d
        /usr/lib/systemd/system/mariadb.service.d /usr/lib/systemd/system/apache2.service.d
        /etc/apt/preferences.d/nodesource /etc/apt/keyrings/nodesource.gpg
        /usr/share/keyrings/nodesource.gpg /usr/share/keyrings/nodesource-repo.gpg
        /etc/apt/trusted.gpg.d/jeedom.gpg /etc/apt/trusted.gpg.d/php.gpg
        /etc/apt/keyrings/debsuryorg-archive-keyring.gpg /usr/share/keyrings/debsuryorg-archive-keyring.gpg
        /root/.npm /root/.node-gyp /root/.cache/node-gyp /root/.cache/pip /root/.cache/composer
        /root/.composer /root/.config/composer /root/.npmrc /root/.pm2)
    # Dossiers de donnees deplaces : inclure leur cible locale, jamais / ou /etc.
    for path in /var/www /var/lib/mysql /var/lib/jeedom /opt/jeedom /srv/jeedom; do
        if [[ -L $path && -e $path ]]; then
            f=$(realpath -e -- "$path")
            f=$(check_extra_path "$f") || die "Cible de donnees dangereuse : $path"
            PATHS+=("$f")
        fi
    done
    # Liens de commandes npm globales, avant disparition de leurs cibles.
    for f in /usr/local/bin/* /usr/bin/*; do
        [[ -L $f ]] || continue
        path=$(realpath -m -- "$f")
        case "$path" in /usr/local/lib/node_modules/*|/usr/lib/node_modules/*) PATHS+=("$f") ;; esac
    done
    for f in /etc/cron.d/*jeedom* /etc/cron.daily/*jeedom* /etc/cron.hourly/*jeedom* /etc/cron.weekly/*jeedom* /etc/cron.monthly/*jeedom* /etc/logrotate.d/*jeedom* /etc/sudoers.d/*jeedom* /etc/init.d/*jeedom* /etc/systemd/system/*jeedom* /usr/lib/systemd/system/*jeedom* /var/log/php*.log* /root/jeedom*.zip /tmp/jeedom*.zip; do
        [[ ! -e $f && ! -L $f ]] || PATHS+=("$f")
    done
    # Supprime les definitions de depots dedies a Jeedom, NodeSource et PHP Sury.
    for f in /etc/apt/sources.list.d/jeedom* /etc/apt/sources.list.d/nodesource* /etc/apt/sources.list.d/*sury* /etc/apt/sources.list.d/php.list /etc/apt/sources.list.d/php.sources; do
        [[ ! -e $f && ! -L $f ]] || PATHS+=("$f")
    done
    # Archives reconnues par leur nom ; aucune lecture/execution du code Jeedom.
    for path in /root /home /srv /opt /var/backups /tmp /var/tmp; do
        if [[ -d $path && ! -L $path ]] && local_filesystem "$path"; then
            scan_roots+=("$path")
        fi
    done
    if ((${#scan_roots[@]})); then
        find "${scan_roots[@]}" -xdev -type f \( -iname 'backup-*-*.*-????-??-??-??h??.tar.gz' -o -iname 'jeedom*.sql*' -o -iname 'jeedom*.tar.gz' -o -iname 'jeedom*.zip' \) -print0 > "$WORK/backups"
        while IFS= read -r -d '' f; do
            PATHS+=("$f")
        done < "$WORK/backups"
    fi
    PATHS+=("${EXTRA_PATHS[@]}")
    # /lib -> /usr/lib sur Debian usrmerge ; ne jamais supprimer /lib lui-meme.
    systemctl list-unit-files --no-legend --no-pager > "$WORK/units"
    while read -r u state; do
        [[ $u != *@.* ]] || continue # les modeles systemd ne sont pas des instances
        case "$u" in
            apache2*.service|mariadb*.service|mysql*.service|php*.service|jeedom*.service|jeedom*.timer|pm2*.service)
                UNITS+=("$u")
                PATHS+=("/etc/systemd/system/$u" "/etc/systemd/system/$u.d") ;;
        esac
    done < "$WORK/units"
    if ((${#PACKAGES[@]})); then
        mapfile -t PACKAGES < <(printf '%s\n' "${PACKAGES[@]}" | sort -u)
        apt_args=(-o APT::Get::AutomaticRemove=false purge "${PACKAGES[@]}")
        plan_args=(-o APT::Get::AutomaticRemove=true purge "${PACKAGES[@]}")
    else
        plan_args=(autoremove)
    fi
    plan="$WORK/apt-plan"
    say "Debian $VERSION_ID - plan APT (aucune modification)"
    apt-get -s "${plan_args[@]}" > "$plan" || { cat "$plan"; die "Simulation APT echouee."; }
    cat "$plan"
    validate_plan "$plan"
    say 'Fichiers et dossiers qui seront supprimes, avec tout leur contenu :'
    for path in "${PATHS[@]}"; do
        if [[ -e $path || -L $path ]]; then
            printf '  %s\n' "$path"
            check_delete_path "$path"
        fi
    done
    say 'Autres actions : nettoyage cron, sudoers, fstab, rc.local, depots APT ; retrait de www-data de dialout/tty ; autoremove des dependances orphelines ; vidage du cache APT.'
    # Refuser le cas tmpfs personnalise/NFS plutot que perdre ses donnees ailleurs.
    [[ ! -L /tmp/jeedom ]] || die '/tmp/jeedom est un lien symbolique : traitement manuel requis.'
    if mountpoint -q /tmp/jeedom; then
        mounts=$(findmnt -n -o FSTYPE --target /tmp/jeedom)
        [[ $mounts == tmpfs ]] || die '/tmp/jeedom est monte mais pas en tmpfs : traitement manuel requis.'
        mounts=$(findmnt -Rrn -o TARGET --target /tmp/jeedom | wc -l)
        (( mounts == 1 )) || die 'Sous-montage dans /tmp/jeedom : traitement manuel requis.'
    fi
    if [[ $MODE == preview ]]; then
        say 'APERCU TERMINE. Pour supprimer : sudo bash clean-old-install.sh --purge'
        return
    fi
    say 'DESTRUCTION DEFINITIVE : tous les sites /var/www et toutes les bases locales MariaDB/MySQL seront effaces. Aucune sauvegarde.'
    if (( ! YES )); then
        [[ -t 0 ]] || die 'Terminal requis pour confirmer, ou utiliser --yes.'
        read -r -p 'Taper SUPPRIMER-JEEDOM : ' answer
        [[ $answer == SUPPRIMER-JEEDOM ]] || die 'Annule.'
    fi
    # Revalidation juste avant toute modification.
    apt-get -s "${plan_args[@]}" > "$plan"
    validate_plan "$plan"
    if systemctl is-active --quiet cron.service; then
        CRON_WAS_ACTIVE=1
        systemctl stop cron.service
    fi
    for u in "${UNITS[@]}"; do
        systemctl stop "$u"
        if systemctl is-active --quiet "$u"; then die "Service toujours actif : $u"; fi
        systemctl disable "$u" 2>/dev/null || true # les unites statiques ne se desactivent pas
    done
    # Les processus plugin peuvent ne pas avoir d'unite systemd.
    ps -eo pid=,args= > "$WORK/processes"
    while read -r pid args; do
        [[ $pid != "$$" && $pid != "$PPID" ]] || continue
        if [[ $args == *'/var/www/'* || $args == *'/tmp/jeedom/'* ]]; then
            # Limiter l'arret aux processus qui utilisent la racine de cet hote.
            if [[ /proc/$pid/root -ef / ]]; then processes+=("$pid"); fi
        fi
    done < "$WORK/processes"
    if ((${#processes[@]})); then
        kill -TERM "${processes[@]}" 2>/dev/null || true
        sleep 2
        for pid in "${processes[@]}"; do
            if kill -0 "$pid" 2>/dev/null; then kill -KILL "$pid" 2>/dev/null || true; fi
        done
    fi
    for f in /var/spool/cron/crontabs/*; do
        [[ -f $f ]] || continue
        u=$(basename -- "$f")
        crontab -u "$u" -l > "$WORK/cron-in"
        filter_config cron "$WORK/cron-in" > "$WORK/cron-out"
        if ! cmp -s "$WORK/cron-in" "$WORK/cron-out"; then crontab -u "$u" "$WORK/cron-out"; fi
    done
    for f in /etc/crontab /etc/cron.d/* /etc/rc.local; do edit_config cron "$f"; done
    for f in /etc/sudoers /etc/sudoers.d/*; do
        [[ $f != *jeedom* ]] || continue
        edit_config sudo "$f"
    done
    # Retirer les entrees systeme avant disparition du point de montage.
    edit_config fstab /etc/fstab
    edit_config sysctl /etc/sysctl.conf
    edit_config apt /etc/apt/sources.list
    if mountpoint -q /tmp/jeedom; then umount /tmp/jeedom; fi
    for u in dialout tty; do
        if getent group "$u" | awk -F: -v user=www-data '{n=split($4,a,",");for(i=1;i<=n;i++)if(a[i]==user)found=1}END{exit !found}'; then
            gpasswd -d www-data "$u"
        fi
    done
    say 'Purge des paquets de la liste Jeedom...'
    if ((${#PACKAGES[@]})); then DEBIAN_FRONTEND=noninteractive apt-get -y "${apt_args[@]}"; fi
    say 'Suppression des donnees, configurations et archives...'
    for path in "${PATHS[@]}"; do
        check_delete_path "$path"
        rm -rf --one-file-system -- "$path"
    done
    systemctl daemon-reload
    say 'Suppression des dependances orphelines (apt-get autoremove)...'
    apt-get -s autoremove > "$plan"
    cat "$plan"
    validate_plan "$plan"
    DEBIAN_FRONTEND=noninteractive apt-get -y autoremove
    apt-get clean
    # Si une regle sudoers restante est invalide, ne pas annoncer un succes.
    visudo -c
    say 'Purge du perimetre annonce terminee. Redemarrer avec : sudo reboot'
    say 'Non couverts : copies distantes, archives renommees, chemins/Bdd personnalises et paquets de plugins inconnus. Une reinstallation seule garantit une Debian vierge.'
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
