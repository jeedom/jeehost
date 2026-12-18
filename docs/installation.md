# Installer Jeehost

Si vous remplacez une installation Jeedom, téléchargez d’abord une sauvegarde
et conservez-la sur un autre appareil. Le flash et la réinstallation de Debian
peuvent effacer les données locales. Jeehost ne convertit pas une installation
native de Jeedom.

## Images Jeedom

Sur **Luna**, utilisez le [flasheur Luna avec Jeehost](https://jeedom.github.io/luna/flash/?variant=jeehost)
avec un câble USB qui permet le transfert de données.

Avec une image Jeedom intégrant Jeehost pour **Luna, Atlas, Smart, Raspberry Pi ou x64**,
branchez la machine à Internet et démarrez-la. Jeehost et Docker sont déjà présents.
Jeedom se télécharge et démarre automatiquement. Selon le débit de votre connexion,
cela peut prendre plusieurs dizaines de minutes. En cas d’interruption,
l’installation reprend automatiquement.

## Debian vierge

Privilégiez **Debian 13** avec systemd et un accès Internet. L’installateur accepte
Debian 11, 12 et 13 sur les architectures **amd64** et **arm64**.

Exécutez la [commande d’installation pour Debian](https://github.com/jeedom/jeehost#debian-vierge)
en tant que **root**. Elle installe uniquement le service Jeehost et active son
démarrage automatique. Si vous avez déjà décompressé l’[archive officielle](https://github.com/jeedom/jeehost/releases/latest),
vous pouvez directement lancer `./jeehost install service` en root depuis son dossier.

## Première connexion

1. Dans votre navigateur, ouvrez `https://IP-DE-LA-MACHINE:81` en remplaçant
   `IP-DE-LA-MACHINE` par l’adresse IP locale de la machine.
2. Connectez-vous avec **root** et le mot de passe de la machine. Si vous utilisez
   seulement `sudo` sur Debian et que root est verrouillé, définissez son mot de passe
   avec `sudo passwd root`. Sur Luna, utilisez **Mot de passe oublié** et suivez
   les instructions du [guide de connexion](https://github.com/jeedom/jeehost/blob/main/docs/authentication.md).
3. Sur Debian vierge, installez Docker dans **Services** s’il est absent,
   puis lancez l’installation de Jeedom depuis **Accueil**.
4. Quand Jeedom est prêt, ouvrez-le depuis **Accueil**. Jeedom utilise ses propres
   identifiants. Pour reprendre votre installation, restaurez votre sauvegarde
   dans **Réglages → Système → Sauvegardes** de Jeedom.

Si le navigateur affiche une alerte de certificat, vérifiez l’adresse de la machine
et consultez le [guide de connexion](https://github.com/jeedom/jeehost/blob/main/docs/authentication.md).
