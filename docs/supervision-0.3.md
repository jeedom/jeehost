# Supervision et exploitation — 0.3

La version `0.3.0` supervise une installation Jeedom déjà terminée par Jeego.
Elle conserve les ressources, les volumes et le digest déployé. Une installation
incomplète se reprend explicitement avec `jeego install full` ; un conteneur
supprimé ou un stockage manquant demande une intervention et n'est pas recréé.

## Commandes et interface

```bash
sudo jeego status
sudo jeego start
sudo jeego stop
sudo jeego restart
sudo jeego mode auto
sudo jeego mode manual
sudo jeego mode maintenance
sudo jeego mode resume
sudo jeego retry
# Uniquement si le service Docker est installé mais arrêté :
sudo jeego docker start
```

Les mêmes actions se trouvent dans le panneau **Jeedom** (onglet **Accueil**
depuis la 0.4.2). Les opérations web
continuent après fermeture du navigateur et leur résultat apparaît dans
**Historique** depuis la 0.4.2. La CLI attend la fin de l'action, y compris la santé après un
démarrage ou un redémarrage, et renvoie une erreur en cas d'échec.

| Mode | Politique de relance | Comportement |
| --- | --- | --- |
| Auto, souhaité démarré | Docker `on-failure:3`, puis récupération Jeego bornée | Reprise au reboot sans consommer de tentative depuis 0.4.1 ; récupération bornée après panne confirmée. |
| Auto, souhaité arrêté | Docker `no` | L'arrêt volontaire reste respecté après reboot. |
| Manuel | Docker `no` | Observation et commandes explicites ; aucune récupération automatique. |
| Maintenance | Docker `no` | Relances suspendues ; le mode précédent est mémorisé. |
| Récupération suspendue après échecs | Docker `no` | Intervention explicite nécessaire avant de réarmer. |

Changer de mode ne démarre ni n'arrête directement Jeedom et ne réarme pas un
budget épuisé. **Arrêter** enregistre l'état souhaité arrêté même en auto.
**Démarrer** et **Redémarrer** enregistrent l'état souhaité démarré, sans changer
le mode. **Quitter la maintenance** / `mode resume` rétablit le mode précédent.
**Réessayer** / `retry` réarme le budget en auto seulement si l'état souhaité est
démarré : pour lever un arrêt volontaire, utiliser **Démarrer**.

Si Docker est inaccessible, un arrêt ou un changement de mode est tout de même
enregistré. La tâche signale que l'application à Docker a échoué ; la politique
et un arrêt resté en attente sont réconciliés au retour du moteur. Si Docker
refuse effectivement un arrêt, l'erreur reste visible et les essais d'arrêt
sont suspendus jusqu'à une nouvelle commande explicite.

Le démarrage du moteur est toujours explicite et limité à
`systemctl start docker.service`. Jeego ne réinstalle pas Docker et ne redémarre
pas l'ensemble du moteur pour corriger une panne de santé Jeedom.

## Organisation du web — depuis 0.4.2

- **Accueil** : état du gestionnaire, instance Jeedom, mesures du conteneur,
  supervision, installation, image et mise à jour de Jeego.
- **Hôte** : système et architecture, version/API Docker, stockage, CPU et RAM
  de toute la machine, paquets Debian et diagnostic.
- **Historique** : toutes les opérations enregistrées, de la plus récente à la
  plus ancienne, avec étapes, résultat et erreurs. L’historique utilise la liste
  complète des tâches, indépendamment du résumé limité du statut courant.

Les opérations en cours restent visibles dans un bandeau commun aux trois
onglets, avec un lien vers leur suivi. Changer d’onglet ne relance et n’annule
aucune opération. L’onglet sélectionné figure dans l’URL (`#accueil`, `#hote`,
`#historique`) et reste sélectionné après rechargement. Les onglets acceptent
le clavier (flèches gauche/droite, Début/Fin) et les boutons précédent/suivant
du navigateur. Les logos et styles sont embarqués et fonctionnent hors ligne.

Les ressources **de l’hôte** sont lues dans `/proc`, sans dépendance à Docker :
CPU calculé entre deux relevés de compteurs et RAM calculée à partir de
`MemTotal - MemAvailable`. Depuis 0.15.6, le CPU de l’hôte et des conteneurs est
normalisé à **100 % pour toute la machine**. Le premier relevé
CPU et les mesures impossibles sont affichés par un tiret, sans faux zéro.
La collecte est partagée entre les navigateurs et ne comporte aucune attente
active ou pause d’échantillonnage.

Le stockage affiche le système de fichiers qui contient l’état de Jeego
(`/var/lib/jeego` par défaut), avec taille totale, espace utilisé et disponible.
Un autre disque réservé à Docker n’est pas inclus implicitement dans cette mesure.
L’espace disponible exclut les blocs réservés du système de fichiers ; il peut
ne pas être égal à la taille totale moins les blocs utilisés.

## États et diagnostic

Depuis **0.3.1**, le panneau présente l'état et l'accès à Jeedom en tête, puis
ses consommations CPU/RAM et les commandes courantes. Les informations d'image,
la date de mesure et le diagnostic sont repliés dans **Informations et diagnostic**.
La vérification de l'installation reste accessible en bas du panneau.

Les mesures proviennent de l'API locale Docker pour **le conteneur Jeedom entier**,
y compris MariaDB, le serveur web et ses autres processus. Elles sont relevées
avec l'état du service, généralement toutes les quinze secondes avec le service
systemd fourni lorsqu'un navigateur consulte l'interface, et partagées par
tous les navigateurs ; ouvrir plusieurs pages ne crée pas plusieurs collecteurs.

Sans consultation, la collecte continue toutes les **cinq minutes** pour le CPU,
la RAM, les états des conteneurs, le réseau et la taille des volumes Docker.
Les requêtes de statut d'un navigateur authentifié
maintiennent la cadence rapide pendant trente secondes. Une page fermée,
masquée ou déconnectée cesse de la renouveler ; le retour à l'interface réveille
les relevés. Les sondes de santé, le CLI et l'API machine ne maintiennent pas ce
mode rapide. Les réponses conservent la date réelle de chaque mesure et les
moyennes CPU/réseau portent sur l'intervalle réellement écoulé. Les mesures
restent périodiques pour permettre de futurs historiques ; leur conservation
sur une heure ou vingt-quatre heures n'est pas encore implémentée.

La supervision Jeedom, les échéances de retour automatique réseau et le contrôle
de vie systemd restent indépendants de cette réduction de fréquence.

- **CPU** : 100 % correspond à tous les cœurs logiques de l’hôte occupés. Sur
  quatre cœurs, un seul cœur entièrement occupé représente 25 %. La valeur et
  la jauge des services utilisent directement cette même échelle, de 0 à 100 %.
- **RAM** : consommation en Mio/Gio, après déduction du cache de fichiers
  inactifs récupérable (`total_inactive_file` sur cgroup v1, `inactive_file` sur v2).
  Le pourcentage et le total indiquent la limite accessible au conteneur ; sans
  limite dédiée, Docker expose généralement la mémoire de l'hôte.
- Un conteneur arrêté, une statistique absente ou un échec de collecte affiche
  un tiret et une explication. Une mesure réellement nulle reste affichée comme
  zéro. Un échec des métriques ne modifie pas l'état de santé et ne provoque
  aucune récupération de Jeedom.

La collecte utilise une requête non continue bornée à deux secondes. Le calcul
CPU exploite deux échantillons Docker ; des compteurs manquants ou réinitialisés
ne sont pas interprétés comme une consommation nulle.

Références : [statistiques Docker](https://docs.docker.com/reference/cli/docker/container/stats/),
[API Docker 1.47](https://docs.docker.com/reference/api/engine/version/v1.47/).

Le statut distingue **absent**, **arrêté**, **démarrage**, **sain**, **dégradé** et
**erreur**. Un conteneur actif n'est pas nécessairement sain : Jeego exploite le
HEALTHCHECK de l'image, et ne remplace pas celui-ci par une simple requête HTTP.
Le détail du conteneur, sa santé, le code de sortie, la politique Docker et le
dernier démarrage restent disponibles dans `jeego status`.

Le panneau **Informations et diagnostic** présente le nombre de tentatives,
le prochain essai au plus tôt et le dernier résultat. Le motif de panne est
visible à côté des commandes. L'historique des récupérations conserve leurs
étapes et leurs erreurs. Pour compléter le diagnostic :

```bash
sudo journalctl -u jeego.service -u docker.service -n 100 --no-pager
sudo docker logs --tail 100 jeego-jeedom
sudo docker inspect jeego-jeedom
```

## Reprise après reboot — depuis 0.4.1

Jeego utilise l’identifiant `/proc/sys/kernel/random/boot_id`, qui change lorsque
l’hôte redémarre. Il conserve la dernière observation dans
`/var/lib/jeego/boot.json`, séparément du déploiement. Le simple redémarrage du
service Jeego ou du moteur Docker n’est pas considéré comme un reboot de l’hôte.

Après un reboot reconnu, en **Auto** avec Jeedom **souhaité démarré**, Jeego attend
le retour du moteur puis démarre le conteneur arrêté. Cette opération apparaît
comme **Démarrage après reboot** dans l’activité. Elle attend la santé de Jeedom
et **ne consomme aucune tentative de récupération**. Elle ne dépend pas du délai
de grâce ou de l’espacement d’une récupération du démarrage précédent.

Le droit à cette reprise est enregistré comme consommé avant l’appel Docker,
une seule fois par démarrage de l’hôte. Si cette tentative échoue ou est
interrompue, les observations suivantes utilisent la période de grâce puis la
récupération ordinaire bornée. Un redémarrage de Jeego ne peut pas déclencher
une boucle de reprises gratuites. Si Docker a déjà démarré le conteneur, Jeego
l’observe et applique la grâce habituelle sans redémarrage supplémentaire.

Les modes **Manuel** et **Maintenance**, l’arrêt volontaire, une maintenance
image/hôte en attente et une récupération déjà suspendue restent respectés.
Les vraies tentatives précédentes restent comptabilisées ; seul le fonctionnement
sain observé pendant dix minutes réarme automatiquement le budget. Un reboot
ne contourne donc pas une suspension consécutive à des pannes réelles.

À la première observation après mise à jour depuis une version antérieure, Jeego
initialise le repère du démarrage courant ; les reboots suivants sont reconnus.
Une installation complète neuve enregistre ce repère avant de se terminer.
Si l’identifiant Linux est inaccessible ou invalide, aucune reprise gratuite
n’est autorisée : la récupération ordinaire reste applicable. Un fichier
`boot.json` corrompu est conservé et signalé ; il n’autorise aucun démarrage.

## Temporisations et limitation

| Paramètre initial | Valeur | Rôle |
| --- | --- | --- |
| Supervision | Environ 15 secondes avec le service systemd fourni | Surveillance indépendante de la présence d'un navigateur et des tâches longues. |
| Mesures CPU/RAM/réseau et états Docker | Environ 15 secondes avec l'interface, cinq minutes au repos | Collecte périodique partagée entre tous les lecteurs. |
| Taille des volumes Docker | Une minute avec l'interface, cinq minutes au repos | Collecte indépendante du watchdog ; un retour à l'interface peut avancer le prochain relevé, sans deux scans à moins d'une minute. |
| Grâce de démarrage | `health_timeout_seconds`, 600 secondes par défaut | Même enveloppe que l'installation ; couvre aussi le dernier `StartedAt` Docker. |
| Confirmation de panne | 3 observations et au moins 20 secondes | Un échec isolé n'entraîne pas de relance. |
| Budget Jeego | 3 tentatives | Compteur écrit avant l'appel Docker et conservé après crash/reboot. |
| Espacement Jeego | 2, 4 puis 8 minutes au minimum | La période de grâce peut imposer une attente plus longue. |
| Réarmement automatique | 10 minutes de santé observée sans interruption | Une brève amélioration ne remet pas le budget à zéro. |
| Arrêt propre | 90 secondes | Délai de terminaison des services et MariaDB. |

Ces valeurs sont des **réglages initiaux à qualifier sur hôtes réels**, pas des
temps de réparation mesurés. Le délai de 600 secondes reprend l'enveloppe
d'initialisation de la 0.2 ; il ne prétend pas constituer une mesure de démarrage
sur toutes les plateformes. La mesure des démarrages à froid et avec données
réelles reste à consigner pendant la qualification complète. Le délai de santé
est configurable entre 30 et 1800 secondes dans `/etc/jeego/jeedom.json` ; pour
une installation existante, `install full` reprend ce réglage dans son état.

Le budget concerne les **actions Jeego**. Docker dispose en plus de trois
relances sur sortie non nulle par cycle `on-failure`; son compteur est distinct.
Jeego ne concurrence pas un conteneur déjà en cours de relance Docker. Une
pause, une santé absente, une perte temporaire du moteur ou une erreur de lecture
ne déclenche pas de redémarrage de Jeedom. Les tentatives sur santé dégradée
attendent la grâce et la confirmation. Un conteneur arrêté n’attend pas la grâce
de démarrage : en mode auto avec l’état souhaité démarré, la confirmation de
panne (trois relevés sur au moins vingt secondes) permet sa reprise. Le budget,
le délai entre tentatives et un arrêt volontaire restent respectés.

Une fois trois tentatives consommées, une nouvelle panne confirmée avant dix
minutes de stabilité suspend la récupération et désactive la politique Docker.
Le budget, les délais et la suspension sont persistants ; redémarrer Jeego ou
changer de mode ne les contourne pas. **Réessayer**, **Démarrer** et **Redémarrer**
constituent des demandes explicites qui réarment ce budget.

## Persistance et concurrence

Les nouveaux champs de `/var/lib/jeego/deployment.json` complètent le schéma 1.
Un état créé en 0.2 est accepté avec un budget vide. La politique historique
`unless-stopped` est reconnue puis remplacée sans recréer le conteneur.
Éviter de rétrograder vers un binaire 0.2 après cette transition de politique.

Mode, état souhaité, intention d'arrêt et récupération sont enregistrés
atomiquement. Une transition interrompue est réconciliée avec Docker. Une
réponse Docker perdue peut laisser une tentative consommée : Jeego conserve
cette prudence et observe le résultat réel avant de réessayer.

Toutes les mutations partagent le verrou des installations et mises à jour.
La confirmation d'une récupération est recontrôlée sous ce verrou et les
volumes/propriétaires sont vérifiés avant chaque démarrage ou redémarrage.
Le partage des données avec d'autres conteneurs est autorisé et n'est pas contrôlé.
Les lectures HTTP et le watchdog restent actifs pendant les tâches longues.
Une opération refusée conserve les données et l'interface.

## Validation et limites

Les tests couvrent les modes et arrêts persistants, la reprise d'intention,
la grâce, la confirmation, le budget après redémarrage du gestionnaire,
la suspension/réarmement, les indisponibilités Docker, les stockages partagés,
les verrous, les requêtes web protégées et la déconnexion du navigateur.
Chromium couvre les commandes, la maintenance, la reconnexion et l'affichage
mobile. La CI conserve la qualification Debian/systemd/Docker complète en
déclenchement manuel, comme demandé pour les versions de développement.

Les essais de reboot matériel, la mesure des seuils et la qualification d'un
vrai Jeedom sur toutes les combinaisons Debian/architecture restent nécessaires.
La maintenance image/hôte est disponible en 0.4 ; le reset reste au jalon 0.5.

Références Docker : [politiques de redémarrage](https://docs.docker.com/engine/containers/start-containers-automatically/),
[modification immédiate de la politique](https://docs.docker.com/reference/cli/docker/container/update/).
