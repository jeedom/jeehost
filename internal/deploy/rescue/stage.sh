# Only /repair is writable. Never run Composer or application code on the host.
set -euo pipefail
src=/usr/src/jeedom
cd /var/www/html
same() {
  test -s "$1" && test -f "$1" && ! test -L "$1" && cmp -s "$1" "$src/$1"
}
if [ "$1" = core ]; then
  same core/config/version || exit 1
  test -s core/config/common.config.php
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
if same composer.json && same composer.lock; then
  cp -a --no-preserve=ownership "$src/vendor" /repair/
elif [ "$1" = vendor ] && [ -s composer.lock ] && [ -s composer.json ]; then
  cp composer.json composer.lock /repair/
  export COMPOSER_HOME=/tmp/composer
  composer install -d /repair --no-dev --no-interaction --no-plugins --no-scripts \
    --no-cache --prefer-dist --optimize-autoloader --quiet
else
  exit 1
fi
php -r 'if (!is_object(require "/repair/vendor/autoload.php")) exit(1);'
printf READY
