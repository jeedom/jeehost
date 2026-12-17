#!/usr/bin/env bash
# Installe Jeehost depuis une release GitHub publique, sans Python ni analyse JSON.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
export LC_ALL=C
umask 077

RELEASES=https://github.com/jeedom/jeehost/releases
VERSION_PATTERN='^v?([0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?)$'
MAX_BINARY_SIZE=$((64 * 1024 * 1024))

die() { echo "ERREUR : $*" >&2; exit 1; }
usage() {
    echo 'Usage : sudo bash install.sh [--version VERSION] [--address IP] [--port PORT]'
    echo 'Installe la dernière stable publique, ou la version demandée (exemple : --version 0.3.2).'
}

check_host() {
    (( EUID == 0 )) || die 'Lancer avec sudo ou root.'
    # shellcheck source=/etc/os-release
    . /etc/os-release
    [[ ${ID:-} == debian && ${VERSION_ID:-} =~ ^(11|12|13)$ && -d /run/systemd/system ]] ||
        die 'Debian 11/12/13 avec systemd actif requis.'
}

ensure_tools() {
    if ! command -v curl >/dev/null || [[ ! -s /etc/ssl/certs/ca-certificates.crt ]]; then
        apt-get -o DPkg::Lock::Timeout=60 -o APT::Update::Error-Mode=any update
        DEBIAN_FRONTEND=noninteractive apt-get -y --no-remove --no-install-recommends install curl ca-certificates
    fi
    local tool
    for tool in curl dpkg tar gzip sha256sum mktemp head stat od chmod rm timeout; do
        command -v "$tool" >/dev/null || die "Commande requise absente : $tool"
    done
}

platform_architecture() {
    local arch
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

# Comparaison SemVer : une stable suit ses préversions ; les métadonnées sont ignorées.
version_newer() {
    local left=${1#v} right=${2#v} left_core right_core i a b
    local -a left_ids right_ids
    left=${left%%+*}; right=${right%%+*}
    left_core=${left%%-*}; right_core=${right%%-*}
    dpkg --compare-versions "$left_core" gt "$right_core" && return 0
    dpkg --compare-versions "$left_core" eq "$right_core" || return 1
    [[ $left == "$right" ]] && return 1
    [[ $left != *-* ]] && return 0
    [[ $right != *-* ]] && return 1
    IFS=. read -r -a left_ids <<< "${left#*-}"
    IFS=. read -r -a right_ids <<< "${right#*-}"
    for ((i = 0; i < ${#left_ids[@]}; i++)); do
        (( i < ${#right_ids[@]} )) || return 0
        a=${left_ids[i]}; b=${right_ids[i]}
        [[ $a == "$b" ]] && continue
        if [[ $a =~ ^[0-9]+$ && $b =~ ^[0-9]+$ ]]; then
            dpkg --compare-versions "$a" eq "$b" && continue
            dpkg --compare-versions "$a" gt "$b"; return
        fi
        [[ $a =~ ^[0-9]+$ ]] && return 1
        [[ $b =~ ^[0-9]+$ ]] && return 0
        [[ $a > $b ]]; return
    done
    return 1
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
    [[ -z $version || $version =~ $VERSION_PATTERN ]] || die 'Version invalide ; exemple : 0.3.2 ou v0.3.2.'
    check_host
    arch=$(platform_architecture)
    ensure_tools
    if [[ -n $version ]]; then
        tag=v${version#v}
    else
        tag=$(latest_tag)
        current=$(installed_version)
        if [[ -n $current ]] && version_newer "$current" "$tag"; then
            die "Jeehost $current est plus récent que la dernière stable ; utiliser jeehost update ou demander une --version explicite."
        fi
    fi
    install_release "$tag" "$arch" "${arguments[@]}"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    main "$@"
fi
