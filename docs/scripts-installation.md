# Préparer une installation

Ces scripts servent à préparer une machine avant l’installation.
Téléchargez-les depuis le dépôt et utilisez-les avec un accès administrateur.

| Script | Utilité |
| --- | --- |
| [install.sh](../install.sh) | Installer Jeehost. Jeedom s’installe ensuite depuis Accueil. |
| [luna-fix-docker.sh](../luna-fix-docker.sh) | Préparer le système, le réseau et le stockage d’une Luna. |
| [clean-old-install.sh](../clean-old-install.sh) | Retirer une ancienne installation de Jeedom sur une machine dédiée. |

Le nettoyage **efface l’ancien Jeedom, ses bases et ses sauvegardes locales**.
Conservez une sauvegarde sur un autre appareil avant de le lancer.
L’option `--preview` affiche les éléments concernés sans les supprimer.

Suivez les indications affichées, notamment lorsqu’un redémarrage est demandé.

Pour une installation habituelle, suivez le [guide d’installation](installation.md).
