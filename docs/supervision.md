# Piloter Jeedom

Dans **Accueil**, consultez l’état de Jeedom et utilisez **Démarrer**,
**Arrêter** ou **Redémarrer**. Le bouton d’ouverture donne accès à Jeedom
dans un nouvel onglet.

## Choisir un mode

| Mode | Fonctionnement |
| --- | --- |
| Auto | Jeego surveille Jeedom et tente de le relancer après une panne. |
| Manuel | Vous décidez quand démarrer ou arrêter Jeedom. |
| Maintenance | Les relances automatiques sont suspendues pendant une intervention. |

Changer de mode ne démarre ni n’arrête Jeedom.
Un arrêt demandé avec **Arrêter** reste respecté, même en mode Auto.

## Anneau de la Luna

Sur la Luna équipée de l’image Debian Jeego avec le voyant de démarrage,
l’anneau clignote en jaune pendant le démarrage de Linux. Jeego prend ensuite le relais.

| Anneau | Signification |
| --- | --- |
| Vert clignotant | Jeego attend Jeedom pendant l’installation, le démarrage ou la récupération. |
| Vert fixe | Jeedom répond et son contrôle de santé a réussi. |
| Rouge fixe | Jeedom reste indisponible et Jeego a suspendu les relances. Consultez **Événements**. |
| Éteint | Vous avez demandé l’arrêt de Jeedom. |

## En cas de problème

Lisez le message affiché et consultez les [journaux](logs.md).
Après correction, utilisez **Réessayer** si les relances ont été suspendues,
ou **Démarrer** pour remettre en route un Jeedom arrêté volontairement.

Le résultat des actions reste consultable dans **Événements**.
