# Services décrits en JSON — Jeego 0.15

Les services associés à Jeedom sont décrits par des fichiers JSON versionnés.
Le moteur commun génère leurs conteneurs, réseaux et montages, et exécute les
mêmes opérations depuis l’interface et l’API. Jeedom conserve son propre cycle
de déploiement. Les projets Compose externes restent distincts et ne sont pas
importés implicitement.

## Ajouter un service

Les descriptions livrées sont dans `internal/deploy/services/` et embarquées dans
le binaire : Mosquitto, Redis, LNS (ChirpStack), ZeroTier, Cloudflared et Visual Studio Code (code-server). Ajouter un JSON dans ce dossier suffit pour
livrer un autre service sans ajouter de handler Go ou de composant JavaScript.

Le guide [LNS (ChirpStack)](lns.md) décrit la pile autonome, ses accès et la
connexion externe au plugin Jeedom.

Sur une box, déposer un fichier dans `/etc/jeego/services.d/*.json` permet
également d’étendre le catalogue sans reconstruire Jeego. Le catalogue est relu
lors de l’observation et des actions ; les fichiers restent locaux à
l’administrateur, sans route HTTP permettant d’envoyer une spécification Docker.
Les identifiants des services embarqués ne peuvent pas être remplacés.

Dans Services, **Ajouter un service** propose les services absents et génère le
formulaire avec les paramètres déclarés. Pour un service installé, **Images et
configuration** permet de modifier ses paramètres et ses ports, de choisir une
version par conteneur et de revenir aux deux images précédentes. Chaque
conteneur en réseau privé possède le même éditeur : ajouter ou supprimer une
correspondance, choisir le port de la box, le port du conteneur, TCP/UDP et un
accès local uniquement ou depuis le réseau local. Les paramètres servant
uniquement de port publié sont intégrés à cet éditeur. Les interfaces web déclarées (ChirpStack et VS Code) ont un bouton **Ouvrir l’interface** dans un nouvel onglet ; il suit le port TCP effectivement publié et disparaît si le conteneur est arrêté ou le port retiré. Le bouton Jeedom ouvre aussi un nouvel onglet. Les journaux s’ouvrent dans
l’onglet Logs sur le conteneur choisi. CPU/RAM sont affichés par conteneur ; le
disque additionne les volumes persistants appartenant au service, sans compter
les montages hôte ou les couches d’image.

Le partage des données Jeedom et des services avec d’autres conteneurs est
autorisé, en lecture comme en écriture, directement par volume ou via un montage hôte tel que le
`/host` de VS Code. Jeego ne recherche pas ces consommateurs et ne bloque pas
le démarrage, la reprise automatique, les maintenances ou le reset pour ce motif.

L’image et son digest sont accessibles en infobulle au survol du nom du
conteneur. Les services à plusieurs conteneurs et les projets Compose sont
repliés par défaut : **Conteneurs (N)** affiche ou masque leurs membres. L’état,
les consommations totales et les commandes du groupe restent visibles. Le choix
d’affichage est conservé pendant les rafraîchissements et les changements
d’onglet ; recharger la page rétablit la présentation repliée.

Toutes les cartes partagent le même rendu et le même placement des actions :
**Démarrer / Arrêter / Redémarrer**, **Lire les journaux**, **Ouvrir l’interface**,
puis **Conteneurs (N)**, selon les actions disponibles. Cet ordre reste identique
pour les services simples, multi-conteneurs et les conteneurs externes/Compose,
y compris au clavier et sur mobile. Les actions avancées restent dans
**Images et configuration**.

Le CPU utilise la même échelle que l’hôte et Jeedom : 100 % correspond à tous
les cœurs logiques de la machine. La valeur et la jauge utilisent le même
pourcentage ; le total d’un service ou d’un projet Compose additionne les mesures
de ses conteneurs, dans la limite de 100 %.

## Exemple simple

```json
{
  "schema_version": 1,
  "id": "cache",
  "name": "Cache Redis",
  "parameters": [
    {"id": "port", "label": "Port Redis", "type": "port", "default": "6380", "required": true}
  ],
  "containers": [{
    "id": "redis",
    "image": "docker.io/library/redis:7-alpine",
    "command": ["redis-server", "--appendonly", "yes"],
    "ports": [{"container": 6379, "host": "{{port}}", "address": "127.0.0.1"}],
    "mounts": [{"type": "volume", "source": "data", "target": "/data"}]
  }]
}
```

L’exemple à deux conteneurs [Redis avec réplique](examples/redis-replica.json)
montre le réseau privé, les noms DNS et l’ordre de démarrage.

## Format

| Champ | Contenu |
| --- | --- |
| `schema_version` | `1`. Les champs inconnus et documents JSON supplémentaires sont refusés. |
| `id` | Identifiant unique : lettre minuscule puis lettres minuscules, chiffres ou tirets ; 32 caractères maximum. `jeedom` et les identifiants embarqués sont réservés. |
| `name`, `description` | Libellé et métadonnée descriptive facultative (non affichée sur les cartes). |
| `parameters` | Jusqu’à 32 paramètres ; `id`, `label`, `type`, `default`, `required`, `min`, `max`, `choices`, `pattern` (expression régulière complète pour une chaîne). |
| `containers` | De 1 à 16 conteneurs, avec un `id` unique dans le service. |
| `image` | Référence explicite registre/dépôt:tag ou registre/dépôt@sha256. |
| `setup_hint` | Indication affichée dans le formulaire d’installation (par exemple autorisation ZeroTier ou accès `/host`). |
| `entrypoint` | Tableau d’arguments de point d’entrée facultatif, fixé par la description locale. |
| `capabilities`, `devices` | Permissions Docker explicites : `NET_ADMIN`/`SYS_ADMIN` et `/dev/net/tun` uniquement. Pas de mode privilégié global. |
| `disable_healthcheck` | Désactive le contrôle de santé de l’image lorsque la disponibilité externe dépend d’une autorisation après installation. |
| `web` | Interface HTTP : `port` interne, `scheme` (`http` par défaut ou `https`) et `path` absolu facultatif. Les ports effectifs déterminent le lien navigateur. |
| `user`, `command`, `environment` | Utilisateur facultatif, tableau d’arguments facultatif, objet de variables d’environnement facultatif. |
| `depends_on` | Identifiants des dépendances, à déclarer plus haut dans `containers`. Les cycles et références absentes sont refusés. |
| `network` | `bridge` par défaut : réseau privé commun au service. `host` est disponible sans publication de ports. |
| `ports` | `container` (entier), `host` (chaîne), `address` et `protocol` (`tcp` par défaut ou `udp`). |
| `local_ports` | Accès TCP locaux nécessaires à une intégration : `container` et `host`, sans variable. Ces correspondances sur `127.0.0.1` restent présentes même si l’utilisateur supprime les ports éditables. Une publication équivalente sur `0.0.0.0` les couvre déjà. |
| `mounts` | `type` (`volume`, `bind`, `tmpfs`), `source`, `target` absolu et `read_only` facultatif. |

Les valeurs des paramètres sont des **chaînes JSON**, y compris les ports,
entiers et booléens. Types disponibles : `string`, `secret`, `integer`, `port` (1–65535),
`boolean` (`"true"` / `"false"`). `choices` restreint les valeurs à une liste.
Chaque valeur par défaut doit être valide ; une chaîne obligatoire peut rester vide dans la description et doit alors être fournie à l’installation. `min` et `max` bornent les nombres.
Les paramètres ordinaires sont visibles dans l’état. Un paramètre `secret` n’a pas de valeur par défaut : sa valeur est conservée dans le plan privé en mode 0600 et transmise au conteneur, mais jamais renvoyée par les états web/API. Les formulaires utilisent un champ mot de passe vide ; à la configuration, laisser ce champ vide conserve le secret existant, le renseigner le remplace. Les champs secrets sont effacés après succès, fermeture de l’installation ou déconnexion. Docker et root peuvent toujours lire l’environnement du conteneur : ce stockage ne constitue pas un coffre chiffré. Les valeurs sont bornées à 4096 octets.

`{{identifiant}}` est substitué dans les arguments, valeurs d’environnement,
utilisateur, point d’entrée et port publié. Un port variable doit référencer exactement un
paramètre de type `port`. Les noms de conteneurs, sources de montage, chemins de
destination et dépôts d’image restent fixés par le fichier. Aucun texte reçu
par HTTP ne devient une commande hôte.

Sans `address`, la publication est limitée à `127.0.0.1`. Pour un accès depuis le
réseau local, déclarer explicitement une adresse appropriée (par exemple
`0.0.0.0`). Les conflits internes de ports sont refusés. Les ports nouvellement
publiés sont contrôlés avant l’interruption des conteneurs existants ; Docker
vérifie à nouveau leur disponibilité au démarrage.

Les correspondances utilisateur sont enregistrées séparément de la description.
Elles peuvent viser tout port du conteneur et sont conservées lors des changements
d’image. Publier un port ne change pas la configuration d’écoute du logiciel :
`1884 → 1883` ne fonctionne que si le processus écoute déjà sur `1883` dans le
conteneur. Les conteneurs en réseau `host` n’ont pas de correspondances Docker.

Pour `volume`, `source` est une clé locale au service, telle que `data` : le
volume réel s’appelle `jeego-<service>-data`. Il peut être partagé entre les
conteneurs du même service. Pour `bind`, la source est un chemin hôte absolu,
existant, sans lien symbolique. La source `/` est acceptée pour monter le système de fichiers de la box sous un autre chemin (VS Code utilise `/host` en écriture). Pour `tmpfs`, omettre la source. Les volumes
déclarés par l’image doivent tous avoir un montage explicite pour éviter les
volumes anonymes.

Les noms générés sont `jeego-<service>-<conteneur>` ; le réseau privé s’appelle
`jeego-<service>`. Chaque conteneur est joignable par son `id` sur ce réseau.
Le démarrage suit l’ordre de la description et attend le HEALTHCHECK de l’image
lorsqu’il existe (60 secondes maximum par conteneur). L’arrêt suit l’ordre inverse.

Limites : 64 fichiers locaux, 64 Kio par fichier, 64 correspondances éditables,
64 accès locaux réservés et 64 montages par
conteneur. Les paramètres et leurs valeurs sont validés avant la création de la
tâche puis vérifiés dans le contexte de l’état persistant sous verrou.

## État et reprise

`/var/lib/jeego/services/<id>.json` conserve l’identité, la description utilisée,
les réglages, images épinglées, historique et le remplacement en cours, en mode
0600. Les images de tous les conteneurs sont téléchargées et la cible complète
est enregistrée avant les arrêts. Une interruption se reprend explicitement
avec **Recréer**, ou l’action API `recreate` sans nouvelle version ni paramètres.
Un conteneur déjà créé conformément au plan est réutilisé. **Retirer le service**
permet aussi d’annuler un remplacement en échec ; réinstaller ensuite permet de
choisir d’autres réglages. Les volumes sont toujours conservés.

Une modification du fichier ne transforme pas un service actif : sa description
enregistrée reste utilisée pour reconnaître et piloter ses ressources. Pour
appliquer un changement structurel, retirer les conteneurs puis réinstaller le
service ; les volumes de même clé et de même propriétaire sont réutilisés. La
suppression d’un fichier de description ne rend pas son service installé orphelin.

Les ressources étrangères ou modifiées sont refusées. Un volume enregistré mais
disparu ne devient jamais un nouveau volume vide automatiquement. Le partage
d’un volume avec un autre conteneur ne bloque pas la recréation. Les images
actives, précédentes et en attente restent protégées du nettoyage.

## Mosquitto et MQTT Manager

Mosquitto utilise lui aussi une description JSON pour sa spécification Docker.
L’intégration privée `mqtt2` conserve le cycle de vie et l’état des installations
antérieures (`mosquitto.json`), ainsi que les contrôles du partage en lecture
seule des fichiers MQTT Manager. Depuis 0.15.2, les nouvelles installations
utilisent un réseau privé et l’éditeur de ports commun. Les brokers existants
restent en réseau hôte jusqu’à l’application explicite de ports depuis l’UI ou
l’API ; une mise à jour de Jeego ou d’image ne provoque aucune migration.

MQTT Manager fournit toujours `mosquitto.conf`, les certificats et les
identifiants. Les accès TCP locaux `127.0.0.1:1883 → 1883` et
`127.0.0.1:8883 → 8883` sont réservés pour Jeedom et ses plugins. Ils sont ajoutés
automatiquement lorsque les publications éditables ne les couvrent pas déjà.
Il est donc possible de publier `1884 → 1883` pour le LAN en conservant l’accès
local sur `1883`. Une tentative de rediriger ces ports locaux vers une autre
cible est refusée. Les listeners doivent écouter sur les interfaces du conteneur,
pas sur une adresse liée à l’ancien hôte. La configuration et les données ne
sont pas réécrites par Jeego.

Lors d’une migration depuis le réseau hôte, les listeners de l’ancien broker
doivent être libérés pour contrôler les correspondances. Si ce contrôle échoue,
Jeego redémarre l’ancien broker avant de renvoyer l’erreur ; son conteneur et ses
données sont conservés. Le plan enregistré se reprend avec `recreate` sans ports.
`integration` et les sources `jeedom:` sont réservées à cette description intégrée.

## API machine

Les routes sont décrites dans [api.md](api.md). Exemples de corps JSON :

```json
{"type":"redis","ports":{"redis":[{"host":"6380","container":6379,"protocol":"tcp","address":"127.0.0.1"}]},"version":"7-alpine"}
```

À envoyer à `POST /api/v1/services`. Pour changer le port :

```json
{"confirm":true,"ports":{"redis":[{"host":"6381","container":6379,"protocol":"tcp","address":"0.0.0.0"}]}}
```

À envoyer à `POST /api/v1/services/redis/actions/configure`. Chaque clé fournie
dans `ports` remplace les correspondances éditables de ce conteneur ; `[]` les
supprime, une clé omise conserve le réglage actuel. Les `local_ports` restent
obligatoires. Les anciens paramètres de type port restent acceptés par l’API,
mais une correspondance explicite enregistrée prend priorité sur le paramètre.
Les requêtes sont limitées à 256 Kio. Pour plusieurs
conteneurs, `versions` remplace `version` :

```json
{"confirm":true,"versions":{"primary":"7-alpine","replica":"7-alpine"}}
```

À envoyer à l’action `update` du service. Une clé inconnue, un port invalide,
une version d’un autre dépôt ou une spécification Docker libre sont refusés.

## Présentation et observation

La présentation est commune à tous les services, conteneurs indépendants et
membres Compose : état et CPU/RAM/Disque en tête, image en infobulle sur le nom,
ports, commandes et journaux, puis volet de configuration et maintenance. Les
fonctions disponibles dépendent des actions du catalogue. Une mesure absente
reste affichée comme indisponible, sans inventer une taille de disque.

Pendant une opération exclusive, le dernier relevé reste affiché avec
`observation_busy:true` et les commandes sont temporairement désactivées. Cela
ne signifie pas que les autres services ont été arrêtés. Les relevés reprennent
automatiquement ensuite ; les erreurs Docker réelles restent signalées.

## ZeroTier, Cloudflared et VS Code

| Service | Configuration | Accès |
| --- | --- | --- |
| ZeroTier | Identifiant réseau de 16 caractères hexadécimaux, puis autorisation du membre dans ZeroTier Central. | Image officielle `zerotier/zerotier`, réseau hôte, `/dev/net/tun`, `NET_ADMIN` et `SYS_ADMIN`. Aucun paquet installé sur l’hôte et aucun repli natif. |
| Cloudflared | Token d’un tunnel géré dans Cloudflare ; origines/routage configurés dans Cloudflare. | Image officielle `cloudflare/cloudflared`, réseau hôte pour joindre Jeedom et les services locaux ; token passé dans `TUNNEL_TOKEN`. Pas d’interface locale. |
| Visual Studio Code | Mot de passe obligatoire et port web modifiable (8443 par défaut). | `codercom/code-server`, utilisateur root, racine de la box en écriture sous `/host`. Interface HTTP sur `http://<box>:8443/`, paramètres/extensions conservés dans un volume. |

ZeroTier conserve son identité dans `jeego-zerotier-data`. Changer l’identifiant
réseau retire les anciennes adhésions de ce service et rejoint la nouvelle sans
changer d’identité. Le processus fonctionne au premier démarrage même en attente
d’autorisation : « Actif » signifie que le conteneur tourne, pas que ZeroTier
Central a autorisé le réseau. La box doit disposer du périphérique `/dev/net/tun` ;
Docker refuse le lancement s’il est absent. Les deux permissions suivent la
[documentation Docker de ZeroTier](https://docs.zerotier.com/docker/).

Cloudflared utilise la [configuration officielle par token](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/run-parameters/#token).
VS Code utilise [code-server et son image Docker officielle](https://coder.com/docs/code-server/install#docker).
Aucun de ces services ne dépend d’un conteneur Jeedom.
