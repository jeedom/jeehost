#!/usr/bin/env bash
# Installe Jeehost depuis une release GitHub publique, sans Python ni analyse JSON.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
export LC_ALL=C
umask 077

RELEASES=https://github.com/jeedom/jeehost/releases
CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt
VERSION_PATTERN='^v?([0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?)$'
MAX_BINARY_SIZE=$((64 * 1024 * 1024))

die() { echo "ERREUR : $*" >&2; exit 1; }
usage() {
    echo 'Usage : sudo bash install.sh [--version VERSION] [--address IP] [--port PORT]'
    echo 'Installe la dernière version stable publique ou la version demandée.'
}

check_host() {
    (( EUID == 0 )) || die 'Lancer avec sudo ou root.'
    # shellcheck source=/etc/os-release
    . /etc/os-release
    [[ ${ID:-} == debian && ${VERSION_ID:-} =~ ^(11|12|13)$ && -d /run/systemd/system ]] ||
        die 'Debian 11/12/13 avec systemd actif requis.'
}

ensure_tools() {
    local tool
    for tool in tar gzip sha256sum mktemp head stat od chmod rm timeout; do
        command -v "$tool" >/dev/null || die "Commande requise absente : $tool"
    done
    # Le script peut aussi avoir été copié sur la machine sans curl.
    local -a missing=()
    command -v curl >/dev/null || missing+=(curl)
    [[ -s $CA_BUNDLE ]] || missing+=(ca-certificates)
    if (( ${#missing[@]} )); then
        apt-get -o DPkg::Lock::Timeout=60 -o APT::Update::Error-Mode=any update
        DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=60 -y \
            --no-remove --no-upgrade --no-install-recommends install "${missing[@]}"
        command -v curl >/dev/null || die 'curl est indisponible après installation.'
        [[ -s $CA_BUNDLE ]] || die 'Certificats HTTPS indisponibles après installation.'
    fi
}

platform_architecture() {
    local arch
    command -v dpkg >/dev/null || die 'Commande requise absente : dpkg'
    arch=$(dpkg --print-architecture)
    [[ $arch == amd64 || $arch == arm64 ]] || die "Architecture non prise en charge : $arch ; amd64/arm64 requis."
    echo "$arch"
}

https() {
    # Ignorer .curlrc ; aucun transfert ni redirection hors HTTPS.
    curl --disable --fail --silent --show-error --location --max-redirs 5 \
        --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 120 "$@"
}

latest_tag() {
    local url tag version
    url=$(https --head --output /dev/null --write-out '%{url_effective}' "$RELEASES/latest") ||
        die 'Dernière release publique inaccessible ; vérifier réseau, DNS et certificats.'
    [[ $url == "$RELEASES/tag/"* ]] || die 'Redirection de release inattendue.'
    tag=${url#"$RELEASES/tag/"}
    [[ $tag == v* && $tag =~ $VERSION_PATTERN ]] || die 'Version de release invalide.'
    version=${tag%%+*}
    [[ $version != *-* ]] || die 'La dernière release doit être une version stable.'
    echo "$tag"
}

installed_version() {
    local output version
    [[ -f /usr/local/bin/jeehost ]] || return 0
    output=$(timeout 15 /usr/local/bin/jeehost --version 2>/dev/null) || return 0
    if [[ $output =~ ^jeehost\ ([^[:space:]]+) ]]; then
        version=${BASH_REMATCH[1]}
        [[ $version =~ $VERSION_PATTERN ]] || return 0
        echo "$version"
    fi
}

# latest_tag ne renvoie qu’une stable. À numéro égal, aucune préversion
# installée n’est plus récente et les métadonnées de build ne comptent pas.
newer_than_stable() {
    local current=${1#v} stable=${2#v}
    dpkg --compare-versions "${current%%[-+]*}" gt "${stable%%+*}"
}

download() {
    local url=$1 destination=$2 limit=$3
    # head borne aussi les réponses sans Content-Length sur les anciens curl.
    https --max-filesize "$limit" "$url" | head -c "$((limit + 1))" > "$destination" ||
        die 'Téléchargement de release publique impossible ou trop volumineux.'
    (( $(stat -c %s "$destination") <= limit )) || die 'Téléchargement trop volumineux.'
}

verify_checksum() {
    local directory=$1 name=$2 hash filename extra expected='' count=0 actual
    while read -r hash filename extra || [[ -n $hash ]]; do
        [[ $filename == "$name" || $filename == "*$name" ]] || continue
        [[ $hash =~ ^[0-9a-fA-F]{64}$ && -z $extra ]] || die 'Somme SHA-256 invalide.'
        expected=${hash,,}
        count=$((count + 1))
    done < "$directory/SHA256SUMS"
    [[ $count == 1 ]] || die 'Somme SHA-256 absente ou ambiguë.'
    actual=$(sha256sum "$directory/$name")
    [[ ${actual%% *} == "$expected" ]] || die 'Somme SHA-256 incorrecte ; aucun binaire exécuté.'
}

extract_binary() {
    local archive=$1 binary=$2 arch=$3 entry header machine
    # Lire un unique fichier régulier vers stdout, sans extraire les chemins de l'archive.
    entry=$(tar -tvzf "$archive" --numeric-owner --quoting-style=literal --no-recursion -- jeehost) ||
        die 'Archive invalide.'
    [[ $entry == -* && $entry != *$'\n'* ]] || die 'Archive invalide : un unique fichier Jeehost régulier est requis.'
    tar -xOzf "$archive" --no-recursion -- jeehost | head -c "$((MAX_BINARY_SIZE + 1))" > "$binary" ||
        die 'Extraction du binaire impossible.'
    (( $(stat -c %s "$binary") <= MAX_BINARY_SIZE )) || die 'Binaire trop volumineux.'
    header=$(od -An -v -tx1 -N20 "$binary")
    header=${header//[[:space:]]/}
    case $arch in amd64) machine=3e00 ;; arm64) machine=b700 ;; esac
    [[ ${#header} == 40 && ${header:0:12} == 7f454c460201 && ${header:36:4} == "$machine" ]] ||
        die "Le binaire téléchargé ne correspond pas à linux/$arch."
    chmod 755 "$binary"
}

run_jeehost() {
    local binary=$1
    shift
    "$binary" install service "$@"
}

install_release() (
    local tag=$1 arch=$2 name directory
    shift 2
    name=jeehost_linux_$arch.tar.gz
    directory=$(mktemp -d -t jeehost-install-XXXXXXXX)
    trap 'rm -rf -- "$directory"' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    echo "Jeehost $tag — linux/$arch : téléchargement et vérification."
    download "$RELEASES/download/$tag/$name" "$directory/$name" "$MAX_BINARY_SIZE"
    download "$RELEASES/download/$tag/SHA256SUMS" "$directory/SHA256SUMS" 65536
    verify_checksum "$directory" "$name"
    extract_binary "$directory/$name" "$directory/jeehost" "$arch"
    run_jeehost "$directory/jeehost" "$@"
)

main() {
    local version='' arch tag current port
    local -a arguments=()
    while (( $# )); do
        case $1 in
            --version=*|--address=*|--port=*) set -- "${1%%=*}" "${1#*=}" "${@:2}" ;;
        esac
        case $1 in
            --help|-h) usage; return ;;
            --version|--address|--port)
                (( $# >= 2 )) && [[ -n $2 && $2 != --* ]] || die "Valeur manquante pour $1."
                case $1 in
                    --version) version=$2 ;;
                    --address) arguments+=(--address "$2") ;;
                    --port)
                        [[ $2 =~ ^[0-9]{1,5}$ ]] || die 'Port invalide ; valeur attendue entre 1 et 65535.'
                        port=$((10#$2))
                        (( port >= 1 && port <= 65535 )) || die 'Port invalide ; valeur attendue entre 1 et 65535.'
                        arguments+=(--port "$port") ;;
                esac
                shift 2 ;;
            *) die "Option inconnue : $1." ;;
        esac
    done
    [[ -z $version || $version =~ $VERSION_PATTERN ]] || die 'Version invalide, indiquez un numéro de version avec ou sans le préfixe v.'
    check_host
    arch=$(platform_architecture)
    ensure_tools
    if [[ -n $version ]]; then
        tag=v${version#v}
    else
        tag=$(latest_tag)
        current=$(installed_version)
        if [[ -n $current ]] && newer_than_stable "$current" "$tag"; then
            die "Jeehost $current est plus récent que la dernière stable ; utiliser jeehost update ou demander une --version explicite."
        fi
    fi
    install_release "$tag" "$arch" "${arguments[@]}"
}

# Bash ne renseigne pas BASH_SOURCE quand il lit le script sur l'entrée standard.
if [[ ${BASH_SOURCE[0]:-$0} == "$0" ]]; then
    main "$@"
fi
