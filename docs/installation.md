# Installer Jeego

Prévoyez une machine Debian 11, 12 ou 13 en 64 bits, une connexion Internet
et un accès administrateur.

L’interface utilise le mot de passe **root**. Si vous utilisez seulement `sudo`
et que root est verrouillé ou sans mot de passe, définissez-en un avec
`sudo passwd root` avant la première connexion.

1. Téléchargez l’archive depuis la [page de téléchargement](https://github.com/jeedom/jeego/releases/latest).
   Choisissez **amd64** pour un PC x64, ou **arm64** pour une box ARM 64 bits.
2. Extrayez l’archive. Dans son dossier, ouvrez un terminal et lancez :

   ```bash
   sudo ./jeego install service
   ```

3. Ouvrez `https://IP-DE-LA-MACHINE:81` dans votre navigateur.
4. Connectez-vous avec **root** et son mot de passe, distinct de celui de votre utilisateur habituel.
5. Dans **Services**, installez Docker s’il est absent.
6. Revenez dans **Accueil**, lancez l’installation de Jeedom et attendez son résultat.

Jeego démarre ensuite automatiquement avec la machine.
La préparation de Jeedom peut prendre plusieurs minutes.

Le navigateur peut afficher une alerte de certificat lors du premier accès :
consultez le [guide de connexion](https://github.com/jeedom/jeego/blob/main/docs/authentication.md).

Si Jeedom est déjà installé directement sur la machine, conservez d’abord une
sauvegarde sur un autre appareil. Jeego ne transforme pas cette installation
automatiquement.

Les [scripts de préparation](https://github.com/jeedom/jeego/blob/main/docs/scripts-installation.md) servent aux installations
qui demandent une préparation particulière.

Une image système préparée peut déjà contenir Jeego et son conteneur Jeedom,
avec des volumes HTML et MariaDB vierges. Le premier démarrage initialise Jeedom
et renouvelle la clé de communication avec Jeego ; aucun téléchargement de
l'image n'est nécessaire pour reprendre cette installation.
