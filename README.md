# Jeehost

Jeehost permet d’installer Jeedom et de gérer votre box depuis un navigateur.
Vous pouvez surveiller Jeedom, récupérer vos sauvegardes, configurer le réseau,
ajouter des services et gérer les mises à jour.

## Installer Jeehost

**Avant de réinstaller une machine**, copiez vos sauvegardes Jeedom sur un autre appareil.
Le flash efface les données locales.

Sur **Luna**, utilisez le [flasheur Luna avec Jeehost](https://jeedom.github.io/luna/flash/?variant=jeehost).
Avec une [image système Jeedom intégrant Jeehost](https://github.com/jeedom/jeehost/blob/main/docs/installation.md#images-jeedom),
Jeedom s’installe automatiquement au premier démarrage. Aucune commande à lancer.

### Debian vierge

Utilisez Debian 13 de préférence, en **amd64** ou **arm64**, avec systemd et Internet.
Dans un terminal Bash ouvert en **root** (`sudo -i` si nécessaire), collez le bloc entier.
Il installe les prérequis manquants (`curl` et certificats HTTPS), puis la dernière version stable de Jeehost.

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
Dans **Services**, installez Docker s’il est absent. Dans **Accueil**, installez Jeedom.

Consultez le [guide d’installation](https://github.com/jeedom/jeehost/blob/main/docs/installation.md)
pour la première connexion et la restauration d’une sauvegarde.

## Aide

| Besoin | Guide |
| --- | --- |
| Se connecter ou changer un mot de passe | [Accès à Jeehost](https://github.com/jeedom/jeehost/blob/main/docs/authentication.md) |
| Comprendre les modes de Jeedom | [Pilotage de Jeedom](https://github.com/jeedom/jeehost/blob/main/docs/supervision.md) |
| Récupérer une sauvegarde | [Sauvegardes](https://github.com/jeedom/jeehost/blob/main/docs/backups.md) |
| Repartir avec un Jeedom vide | [Réinitialisation](https://github.com/jeedom/jeehost/blob/main/docs/reset.md) |
| Configurer Internet | [Réseau](https://github.com/jeedom/jeehost/blob/main/docs/network.md), [4G](https://github.com/jeedom/jeehost/blob/main/docs/cellular.md), [hotspot](https://github.com/jeedom/jeehost/blob/main/docs/hotspot.md) |
| Ajouter un service | [Services](https://github.com/jeedom/jeehost/blob/main/docs/services.md) |
| Faire l’entretien | [Maintenance](https://github.com/jeedom/jeehost/blob/main/docs/maintenance.md), [mises à jour automatiques](https://github.com/jeedom/jeehost/blob/main/docs/automatic-updates.md) |
| Comprendre un problème | [Historique](https://github.com/jeedom/jeehost/blob/main/docs/history.md), [journaux](https://github.com/jeedom/jeehost/blob/main/docs/logs.md) |
