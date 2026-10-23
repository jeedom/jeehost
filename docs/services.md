# Services décrits en JSON — Jeego 0.15

Les services associés à Jeedom sont décrits par des fichiers JSON versionnés.
Le moteur commun génère leurs conteneurs, réseaux et montages, et exécute les
mêmes opérations depuis l’interface et l’API. Jeedom conserve son propre cycle
de déploiement. Les projets Compose externes restent distincts et ne sont pas
importés implicitement.

## Ajouter un service

Les descriptions livrées sont dans `internal/deploy/services/` et embarquées dans
le binaire : Mosquitto et Redis. Ajouter un JSON dans ce dossier suffit pour
livrer un autre service sans ajouter de handler Go ou de composant JavaScript.

Sur une box, déposer un fichier dans `/etc/jeego/services.d/*.json` permet
également d’étendre le catalogue sans reconstruire Jeego. Le catalogue est relu
lors de l’observation et des actions ; les fichiers restent locaux à
l’administrateur, sans route HTTP permettant d’envoyer une spécification Docker.
Les identifiants des services embarqués ne peuvent pas être remplacés.

Dans Services, **Ajouter un service** propose les services absents et génère le
formulaire avec les paramètres déclarés. Pour un service installé, **Images et
configuration** permet de modifier ses paramètres, de choisir une version par
conteneur et de revenir aux deux images précédentes. Les journaux s’ouvrent dans
l’onglet Logs sur le conteneur choisi. CPU/RAM sont affichés par conteneur ; le
disque additionne les volumes persistants appartenant au service, sans compter
les montages hôte ou les couches d’image.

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
| `parameters` | Jusqu’à 32 paramètres ; `id`, `label`, `type`, `default`, `required`, `min`, `max`, `choices`. |
| `containers` | De 1 à 16 conteneurs, avec un `id` unique dans le service. |
| `image` | Référence explicite registre/dépôt:tag ou registre/dépôt@sha256. |
| `user`, `command`, `environment` | Utilisateur facultatif, tableau d’arguments facultatif, objet de variables d’environnement facultatif. |
| `depends_on` | Identifiants des dépendances, à déclarer plus haut dans `containers`. Les cycles et références absentes sont refusés. |
| `network` | `bridge` par défaut : réseau privé commun au service. `host` est disponible sans publication de ports. |
| `ports` | `container` (entier), `host` (chaîne), `address` et `protocol` (`tcp` par défaut ou `udp`). |
| `mounts` | `type` (`volume`, `bind`, `tmpfs`), `source`, `target` absolu et `read_only` facultatif. |

Les valeurs des paramètres sont des **chaînes JSON**, y compris les ports,
entiers et booléens. Types disponibles : `string`, `integer`, `port` (1–65535),
`boolean` (`"true"` / `"false"`). `choices` restreint les valeurs à une liste.
Chaque valeur par défaut doit être valide. `min` et `max` bornent les nombres.
Les paramètres sont des réglages ordinaires, visibles dans le catalogue/l’état ;
ce format ne fournit pas de coffre de secrets.

`{{identifiant}}` est substitué dans les arguments, valeurs d’environnement,
utilisateur et port publié. Un port variable doit référencer exactement un
paramètre de type `port`. Les noms de conteneurs, sources de montage, chemins de
destination et dépôts d’image restent fixés par le fichier. Aucun texte reçu
par HTTP ne devient une commande hôte.

Sans `address`, la publication est limitée à `127.0.0.1`. Pour un accès depuis le
réseau local, déclarer explicitement une adresse appropriée (par exemple
`0.0.0.0`). Les conflits internes de ports sont refusés. Les ports nouvellement
publiés sont contrôlés avant l’interruption des conteneurs existants ; Docker
vérifie à nouveau leur disponibilité au démarrage.

Pour `volume`, `source` est une clé locale au service, telle que `data` : le
volume réel s’appelle `jeego-<service>-data`. Il peut être partagé entre les
conteneurs du même service. Pour `bind`, la source est un chemin hôte absolu,
existant, sans lien symbolique. Pour `tmpfs`, omettre la source. Les volumes
déclarés par l’image doivent tous avoir un montage explicite pour éviter les
volumes anonymes.

Les noms générés sont `jeego-<service>-<conteneur>` ; le réseau privé s’appelle
`jeego-<service>`. Chaque conteneur est joignable par son `id` sur ce réseau.
Le démarrage suit l’ordre de la description et attend le HEALTHCHECK de l’image
lorsqu’il existe (60 secondes maximum par conteneur). L’arrêt suit l’ordre inverse.

Limites : 64 fichiers locaux, 64 Kio par fichier, 64 ports et 64 montages par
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
disparu ne devient jamais un nouveau volume vide automatiquement. Un volume
partagé avec un conteneur inconnu bloque la recréation. Les images actives,
précédentes et en attente restent protégées du nettoyage.

## Mosquitto et MQTT Manager

Mosquitto utilise lui aussi une description JSON pour sa spécification Docker.
L’intégration privée `mqtt2` conserve le cycle de vie et l’état des installations
antérieures (`mosquitto.json`), ainsi que les contrôles du partage en lecture
seule des fichiers MQTT Manager. Elle ne provoque aucune migration de conteneur
ou de données à la mise à jour de Jeego. Le port MQTT reste configuré par MQTT
Manager, qui fournit `mosquitto.conf` ; il n’est pas dupliqué dans un réglage Jeego.
`integration` et les sources `jeedom:` sont réservées à cette description intégrée.

## API machine

Les routes sont décrites dans [api.md](api.md). Exemples de corps JSON :

```json
{"type":"redis","parameters":{"port":"6380"},"version":"7-alpine"}
```

À envoyer à `POST /api/v1/services`. Pour changer le port :

```json
{"confirm":true,"parameters":{"port":"6381"}}
```

À envoyer à `POST /api/v1/services/redis/actions/configure`. Pour plusieurs
conteneurs, `versions` remplace `version` :

```json
{"confirm":true,"versions":{"primary":"7-alpine","replica":"7-alpine"}}
```

À envoyer à l’action `update` du service. Une clé inconnue, un port invalide,
une version d’un autre dépôt ou une spécification Docker libre sont refusés.

## Présentation et observation

La présentation est commune à tous les services, conteneurs indépendants et
membres Compose : état et CPU/RAM/Disque en tête, image et ports, commandes et
journaux sur la même ligne, puis volet de configuration et maintenance. Les
fonctions disponibles dépendent des actions du catalogue. Une mesure absente
reste affichée comme indisponible, sans inventer une taille de disque.

Pendant une opération exclusive, le dernier relevé reste affiché avec
`observation_busy:true` et les commandes sont temporairement désactivées. Cela
ne signifie pas que les autres services ont été arrêtés. Les relevés reprennent
automatiquement ensuite ; les erreurs Docker réelles restent signalées.
