# Piloter Jeedom

Dans **Accueil**, consultez l’état de Jeedom et utilisez **Démarrer**,
**Arrêter** ou **Redémarrer**. Le bouton d’ouverture donne accès à Jeedom
dans un nouvel onglet.

## Choisir un mode

| Mode | Fonctionnement |
| --- | --- |
| Auto | Jeehost surveille Jeedom et tente de le relancer après une panne. |
| Manuel | Vous décidez quand démarrer ou arrêter Jeedom. |
| Maintenance | Les relances automatiques sont suspendues pendant une intervention. |

Changer de mode ne démarre ni n’arrête Jeedom.
Un arrêt demandé avec **Arrêter** reste respecté, même en mode Auto.

## Anneau de la Luna

Sur la Luna équipée de l’image Debian Jeehost avec le voyant de démarrage,
les couleurs de l’anneau permettent de suivre le démarrage.

| Anneau | Signification |
| --- | --- |
| LED 0 jaune clignotante | Le noyau a initialisé l’anneau. Debian démarre. |
| LED 0 jaune fixe, LED 1 jaune clignotante | Debian arrive au lancement de Jeehost. Si l’anneau reste à cette étape, consultez `journalctl -b -u jeehost.service`. |
| LED 0 et 1 jaunes fixes, LED 2 jaune clignotante | Jeehost a pris la main. Il prépare ou vérifie l’installation de Jeedom. |
| Un segment vert clignote, les suivants sont éteints | Jeehost installe une image Jeedom absente. Pour chaque sixième accompli, le segment devient vert fixe et le suivant clignote. |
| Six segments verts qui clignotent ensemble | L’image est disponible. Jeehost attend que Jeedom démarre ou redevienne opérationnel. |
| Deux flashs orange sur tout l’anneau, puis une pause | Jeehost ne détecte aucune connexion locale utilisable en Ethernet, Wi-Fi client ou 4G. |
| Tout l’anneau alterne rouge et orange | La connexion locale est présente, mais le registre de l’image Jeedom est injoignable pendant l’installation. Le signal persiste entre les tentatives. |
| Vert fixe | Jeedom répond et son contrôle de santé a réussi. |
| Rouge fixe | Jeedom reste indisponible et Jeehost a suspendu les relances. Consultez **Événements**. |
| Éteint | Vous avez demandé l’arrêt de Jeedom. |

Pendant les trois étapes jaunes, les autres LED restent éteintes. Les deux premières
étapes dépendent de la version de l’image Debian installée.

Après une coupure, le double flash continue pendant la reprise. Une erreur registre d’une tentative observée hors ligne est ignorée. Les segments verts reviennent dès que la progression avance. Si une nouvelle tentative échoue à joindre le registre, l’anneau alterne rouge et orange.

Au premier démarrage d’une Luna, le DNS et la mise à l’heure par chrony peuvent
arriver après le branchement du câble. Si Docker échoue à résoudre le nom du
registre ou indique que son certificat TLS n’est pas encore valide, Jeehost peut
retenter la lecture du manifeste après 2, 4, 8 puis 16 secondes. Une coupure
locale confirmée rend la main au service de première installation. Si l’erreur
persiste, elle figure dans le journal de la tâche.

La progression estime le téléchargement et la décompression de toutes les couches.
Chaque phase représente la moitié de l’avancement. Les tailles du manifeste servent
de poids lorsqu’elles sont disponibles. Les six segments passent au vert fixe
quand le contrôle de santé de Jeedom réussit.

### Bouton Alimentation sur l’image Debian Jeehost

Pour redémarrer ou éteindre la Luna, maintenez **Alimentation** et relâchez
quand les six voyants clignotent dans la couleur voulue.

| Durée de l’appui au relâchement | Anneau pendant l’appui | Action |
| --- | --- | --- |
| Moins de 1 s | Violet fixe si une récupération est en attente | Confirme la [récupération du mot de passe root](authentication.md#mot-de-passe-oublié) en cours. Sans demande, aucune action. |
| De 1 à moins de 5 s | Affichage courant | Aucune action. |
| De 5 à moins de 10 s | Bleu clignotant | Redémarrage de la Luna. |
| De 10 à moins de 30 s | Orange clignotant | Arrêt propre de la Luna. |
| À partir de 30 s | Retour à l’affichage courant | Geste annulé. Vous pouvez relâcher. |

Les actions sur l’hôte suivent les mêmes règles que dans l’interface Jeehost.
L’anneau continue de suivre la santé de Jeedom en arrière-plan.

## En cas de problème

Lisez le message affiché et consultez les [journaux](logs.md).
Après correction, utilisez **Réessayer** si les relances ont été suspendues,
ou **Démarrer** pour remettre en route un Jeedom arrêté volontairement.

Le résultat des actions reste consultable dans **Événements**.
