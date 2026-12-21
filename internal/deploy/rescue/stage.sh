# Only /repair is writable. Never run Composer or application code on the host.
set -euo pipefail
src=/usr/src/jeedom
cd /var/www/html
same() {
  test -s "$1" && test -f "$1" && ! test -L "$1" && cmp -s "$1" "$src/$1"
}
sameVersion() {
  php -r 'exit(is_readable($argv[1]) && trim(file_get_contents("core/config/version")) === trim(file_get_contents($argv[1])) ? 0 : 1);' "$src/core/config/version"
}
if [ "$1" = core ]; then
  test -s core/config/common.config.php
  if [ "$2" = archive ]; then
    src=/jeehost-core
    sameVersion
  elif ! sameVersion || ! same composer.json || ! same composer.lock || ! test -s "$src/vendor/autoload.php"; then
    # Nothing staged yet. Ask Jeehost for the verified, exact source.
    printf DOWNLOAD
    exit 0
  fi
  # Preserve extra files and local configuration. Reject symlinks before
  # overlaying the shipped files so cp cannot follow a redirected directory.
  for part in core desktop mobile install 3rdparty index.php; do
    test -e "$src/$part" || continue
    if [ -e "$part" ]; then
      test -z "$(find "$part" -type l -print -quit)"
      cp -a --no-preserve=ownership "$part" /repair/
    fi
    cp -a --remove-destination --no-preserve=ownership "$src/$part" /repair/
  done
  cp -p --no-preserve=ownership core/config/common.config.php /repair/core/config/
  php -l /repair/core/php/core.inc.php >/dev/null
  php -l /repair/index.php >/dev/null
fi
if [ "$2" = image ] && same composer.json && same composer.lock; then
  cp -a --no-preserve=ownership "$src/vendor" /repair/
else
  if [ "$1" = vendor ]; then src=.; fi
  test -s "$src/composer.lock" && test -s "$src/composer.json" || exit 1
  cp "$src/composer.json" "$src/composer.lock" /repair/
  php -r 'if (!is_array(json_decode(file_get_contents("/repair/composer.lock"), true)["packages"] ?? null)) exit(1);'
  export COMPOSER_HOME=/tmp/composer
  composer install -d /repair --no-dev --no-interaction --no-plugins --no-scripts \
    --no-cache --prefer-dist --optimize-autoloader --quiet
  cmp -s /repair/composer.lock "$src/composer.lock"
  cmp -s /repair/composer.json "$src/composer.json"
fi
php -r 'if (!is_object(require "/repair/vendor/autoload.php")) exit(1);'
printf READY
