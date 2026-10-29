# Entretenir la machine

Téléchargez une [sauvegarde Jeedom](backups.md) avant une intervention importante.

## Jeedom et ses plugins

Mettez à jour Jeedom et ses plugins depuis l’interface Jeedom.

Dans **Accueil → Images et maintenance**, chaque changement d’image propose :

- **Changer sans sauvegarder** : conserver les fichiers et la base de données actuels.
- **Sauvegarder puis changer** (choix par défaut) : créer une sauvegarde Jeedom, puis conserver les données lors du changement.
- **Réinitialiser et restaurer** : mettre la sauvegarde à l’abri, effacer les fichiers et la base de données, installer la nouvelle image et restaurer la sauvegarde.

Jeedom est temporairement interrompu. Démarrez-le avant de choisir une option
avec sauvegarde. Si la sauvegarde échoue, le changement est bloqué.
La réinitialisation supprime aussi les anciennes sauvegardes locales ; seule
la sauvegarde créée pour ce changement est remise dans la nouvelle installation.
Les dépendances des plugins peuvent nécessiter une réinstallation.

Ces choix s’appliquent aussi au retour vers une image précédente. Jeego ne choisit
pas à votre place selon la version de Debian. Pour changer de version majeure
de Debian ou de MariaDB, préférez la réinitialisation avec restauration.
Si l’opération est interrompue, **Reprendre le remplacement** conserve le mode,
l’image et la sauvegarde déjà enregistrés.

## Jeego

Dans **Hôte → Mise à jour de Jeego**, vérifiez puis installez la mise à jour proposée.
La page se reconnecte après le redémarrage de Jeego.

Gardez le canal **Stable** pour un usage habituel.
Le canal **Bêta** permet d’essayer les préversions.
Les [mises à jour automatiques](automatic-updates.md) sont réglables au même endroit.

## Système et stockage

Dans **Hôte → Date et heure**, installez ou activez **Chrony** si le bouton
est proposé. Cette action remplace ou désactive les autres services de synchronisation.
Vous pouvez ensuite régler les serveurs de temps et le fuseau horaire.

**Hôte → Paquets de l’hôte** met à jour le système.
L’opération peut interrompre Jeedom. Redémarrez ensuite la machine si cela est demandé.

Dans **Services**, analysez le stockage Docker avant de confirmer le nettoyage
des anciennes images proposées. Ce nettoyage conserve vos données.

Le suivi des interventions se trouve dans **Événements**.
