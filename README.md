# Jeehost

Jeehost permet d’installer Jeedom dans Docker et de gérer votre machine depuis un navigateur.

## Installer Jeehost

### Images Jeedom

Avec une [image Jeedom intégrant Jeehost](https://github.com/jeedom/jeehost/blob/main/docs/installation.md#images-jeedom),
Jeedom s’installe automatiquement au premier démarrage.

Sur **Luna**, utilisez le [flasheur Luna avec Jeehost](https://jeedom.github.io/luna/flash/?variant=jeehost).
**Le flash efface les données locales.**

### Debian vierge

Partez d’une **installation vierge de Debian** en **amd64** ou **arm64**,
avec systemd et un accès Internet. Nous recommandons **Debian 13**.

Dans un terminal Bash ouvert en **root** (`sudo -i` si nécessaire), collez le bloc entier.

```bash
(
  set -e
  if ! command -v curl >/dev/null || [ ! -s /etc/ssl/certs/ca-certificates.crt ]; then
    apt-get update
    apt-get -o DPkg::Lock::Timeout=60 install -y --no-remove --no-upgrade \
      --no-install-recommends curl ca-certificates
  fi
  script=$(curl -qfsSL --proto '=https' --max-time 60 \
    https://raw.githubusercontent.com/jeedom/jeehost/main/install.sh)
  bash -s <<< "${script:?Téléchargement vide}"
)
```

Ouvrez `https://IP-DE-LA-MACHINE:81` et connectez-vous avec le compte **root** de Debian.
Installez Docker dans **Services**, puis Jeedom dans **Accueil**.

## Aide

| Besoin | Guide |
| --- | --- |
| Installer Jeehost | [Guide d’installation](https://github.com/jeedom/jeehost/blob/main/docs/installation.md) |
| Se connecter ou changer un mot de passe | [Accès à Jeehost](https://github.com/jeedom/jeehost/blob/main/docs/authentication.md) |
| Comprendre les modes de Jeedom | [Pilotage de Jeedom](https://github.com/jeedom/jeehost/blob/main/docs/supervision.md) |
| Télécharger les sauvegardes de la box | [Sauvegardes](https://github.com/jeedom/jeehost/blob/main/docs/backups.md) |
| Diagnostiquer ou réparer Jeedom quand son interface ne répond plus | [Dépannage](https://github.com/jeedom/jeehost/blob/main/docs/troubleshooting.md) |
| Repartir avec un Jeedom vide | [Réinitialisation](https://github.com/jeedom/jeehost/blob/main/docs/reset.md) |
| Configurer Internet | [Réseau](https://github.com/jeedom/jeehost/blob/main/docs/network.md), [4G](https://github.com/jeedom/jeehost/blob/main/docs/cellular.md), [hotspot](https://github.com/jeedom/jeehost/blob/main/docs/hotspot.md) |
| Ajouter un service | [Services](https://github.com/jeedom/jeehost/blob/main/docs/services.md) |
| Faire l’entretien | [Maintenance](https://github.com/jeedom/jeehost/blob/main/docs/maintenance.md), [mises à jour automatiques](https://github.com/jeedom/jeehost/blob/main/docs/automatic-updates.md) |
| Comprendre un problème | [Historique](https://github.com/jeedom/jeehost/blob/main/docs/history.md), [journaux](https://github.com/jeedom/jeehost/blob/main/docs/logs.md) |
