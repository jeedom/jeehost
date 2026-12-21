# Dépanner Jeedom depuis Jeehost

Ouvrez **Dépannage → Analyser** quand la page Jeedom reste blanche, renvoie
une erreur ou ne répond plus. Le diagnostic utilise Docker et l’installation
gérée par Jeehost. Il fonctionne aussi si le conteneur Jeedom est arrêté.

Si un bilan est déjà affiché, cliquez sur **Relancer l’analyse** pour
l’actualiser. Sur mobile, **Voir les 11 contrôles** affiche aussi les
contrôles réussis. Quand une réparation est conseillée, le lien du bilan
vous amène au bouton correspondant sans lancer l’opération.

Jeehost vérifie le stockage, quelques fichiers essentiels, le chargement des
dépendances PHP et les droits. Lorsque le conteneur fonctionne, il teste aussi
HTTP, le dernier passage du cron, la connexion à MariaDB, cinq tables et le
mode des plugins. **Non testé** indique que la sonde n’a pas pu conclure.
**Télécharger le rapport** exporte les résultats, la date, les versions et
l’espace disponible. Le rapport exclut journaux, identifiants et mots de passe.

## Choisir une réparation

Téléchargez les [sauvegardes à conserver](backups.md) avant d’intervenir.
Attendez la fin des mises à jour et sauvegardes Jeedom. Chaque action demande
confirmation et peut interrompre les automatismes. Suivez sa progression
dans **Événements**, puis relancez l’analyse.

| Symptôme | Action |
| --- | --- |
| PHP signale un fichier absent dans `vendor` | **Dépendances PHP → Réparer**. Jeehost prépare un nouveau dossier et teste son chargement. Il utilise la copie de l’image si les fichiers Composer correspondent. Sinon, il faut Internet et un fichier `composer.lock` valide. |
| Un fichier essentiel est absent ou endommagé | **Core Jeedom → Réinstaller**. L’image locale doit contenir la même version et les mêmes fichiers Composer. Les fichiers distribués sont remplacés, y compris les modifications faites directement dans ces fichiers. La configuration de connexion, les plugins et les données sont conservés. |
| Un répertoire principal ou le fichier de connexion est inaccessible | **Droits d’accès → Corriger**. Seuls les chemins principaux existants sont concernés. |
| Le problème revient au chargement du cache | **Cache local → Vider**. Jeehost écarte le cache local sauvegardé. Les valeurs temporaires sont perdues. |
| Vous soupçonnez un plugin | **Démarrage sans plugins → Activer**. Jeehost mémorise les plugins actifs, les désactive puis redémarre Jeedom. Utilisez **Retour au mode normal → Réactiver** pour les réactiver. Ces actions nécessitent un conteneur en marche et MariaDB disponible. |

Les réparations du Core et de ses dépendances nécessitent de l’espace libre
et un même système de fichiers pour les données de Jeehost et le volume HTML.
Jeehost garde les anciens fichiers pendant la vérification du redémarrage.
Si elle échoue, il tente un retour arrière. Après une interruption, utilisez
**Dépannage → Reprendre le retour arrière**. Un conteneur arrêté le reste.
Dans ce cas, démarrez-le depuis **Accueil** pour contrôler sa santé.

## Restaurer une sauvegarde locale en dernier recours

**Cette opération efface les fichiers Jeedom, la base et les autres sauvegardes
locales.** Téléchargez d’abord les archives à conserver depuis **Accueil**.
Dépliez **Restaurer une sauvegarde locale**, choisissez une sauvegarde de
confiance, saisissez `RESTAURER` et confirmez.

Jeehost vérifie l’archive, la présence du fichier SQL et de la version du Core,
puis protège une copie hors des volumes. Ces contrôles ne garantissent pas que
la base pourra être importée. Jeehost réutilise l’image locale. En cas d’échec
après réinitialisation, reprenez le remplacement depuis **Accueil** avec la
copie protégée. Cette restauration ne permet pas de revenir à l’état effacé.
