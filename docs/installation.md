# Installer Jeehost

## Images Jeedom

Les images Jeedom avec Jeehost pour **Luna, Atlas, Smart, Raspberry Pi et x64**
incluent déjà Docker. **Le flash efface les données locales.**

Sur **Luna**, utilisez le [flasheur Luna avec Jeehost](https://jeedom.github.io/luna/flash/?variant=jeehost)
et un câble USB permettant le transfert de données.

Connectez la machine à Internet et démarrez-la. Jeedom s’installe automatiquement.
En cas d’interruption, l’installation reprend au prochain démarrage.

## Debian vierge

Partez d’une **installation vierge de Debian** en **amd64**
ou **arm64**, avec systemd et un accès Internet. Privilégiez **Debian 13**.
Debian 11 et 12 sont également compatibles.

En **root**, exécutez la [commande d’installation pour Debian](https://github.com/jeedom/jeehost#debian-vierge).
Jeehost démarre automatiquement.

## Première connexion

1. Ouvrez `https://IP-DE-LA-MACHINE:81` en remplaçant `IP-DE-LA-MACHINE` par l’adresse IP locale de la machine.
2. Connectez-vous avec le compte **root** de la machine. Sur Luna, utilisez **Mot de passe oublié** pour définir votre mot de passe.
3. **Sur Debian vierge uniquement**, installez Docker dans **Services**, puis Jeedom dans **Accueil**.
4. Quand Jeedom est prêt, ouvrez-le depuis **Accueil**. Jeedom utilise ses propres identifiants.

Si le compte root est verrouillé ou si le navigateur affiche une alerte de certificat,
consultez le [guide de connexion](https://github.com/jeedom/jeehost/blob/main/docs/authentication.md).
