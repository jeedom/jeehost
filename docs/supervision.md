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

## En cas de problème

Lisez le message affiché et consultez les [journaux](logs.md).
Après correction, utilisez **Réessayer** si les relances ont été suspendues,
ou **Démarrer** pour remettre en route un Jeedom arrêté volontairement.

Le résultat des actions reste consultable dans **Événements**.
