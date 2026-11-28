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
les couleurs de l’anneau permettent de suivre le démarrage.

| Anneau | Signification |
| --- | --- |
| Jaune clignotant | Le noyau a initialisé l’anneau. Debian démarre. |
| Jaune fixe | Sur les images qui gèrent ce signal, Debian arrive au lancement de Jeego. Si l’anneau reste jaune, consultez `journalctl -b -u jeego.service`. |
| Bleu fixe | Jeego a pris la main. Il prépare ou vérifie l’installation de Jeedom. |
| Un segment vert clignote, les suivants sont éteints | Jeego installe une image Jeedom absente. Pour chaque sixième accompli, le segment devient vert fixe et le suivant clignote. |
| Six segments verts qui clignotent ensemble | L’image est disponible. Jeego attend que Jeedom démarre ou redevienne opérationnel. |
| Vert fixe | Jeedom répond et son contrôle de santé a réussi. |
| Rouge fixe | Jeedom reste indisponible et Jeego a suspendu les relances. Consultez **Événements**. |
| Éteint | Vous avez demandé l’arrêt de Jeedom. |

La progression estime le téléchargement et la décompression de toutes les couches.
Chaque phase représente la moitié de l’avancement. Les tailles du manifeste servent
de poids lorsqu’elles sont disponibles. Les six segments passent au vert fixe
quand le contrôle de santé de Jeedom réussit.

## En cas de problème

Lisez le message affiché et consultez les [journaux](logs.md).
Après correction, utilisez **Réessayer** si les relances ont été suspendues,
ou **Démarrer** pour remettre en route un Jeedom arrêté volontairement.

Le résultat des actions reste consultable dans **Événements**.
