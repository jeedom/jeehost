# Entretenir la machine

Téléchargez une [sauvegarde Jeedom](backups.md) avant une intervention importante.

## Jeedom et ses plugins

Mettez à jour Jeedom et ses plugins depuis l’interface Jeedom.

Dans **Accueil**, les actions sur l’**image du conteneur** remplacent
l’environnement qui fait fonctionner Jeedom en conservant ses données.
Une interruption de Jeedom est nécessaire.
Revenir à une ancienne image ne restaure pas vos données.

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
