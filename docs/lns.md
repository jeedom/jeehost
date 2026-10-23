# LNS (ChirpStack)

Le service `lns` est entièrement décrit dans
`internal/deploy/services/lns.json`. Il s’installe depuis **Services → Ajouter un
service → LNS (ChirpStack)** et fonctionne sans Jeedom, MQTT Manager ou plugin LNS.
Le moteur et l’interface génériques de Jeego assurent son cycle de vie.

## Référence éditeur

La pile reprend le [démarrage Docker officiel de ChirpStack](https://www.chirpstack.io/docs/getting-started/docker.html)
et son [exemple Compose](https://github.com/chirpstack/chirpstack-docker) :
ChirpStack, PostgreSQL, Redis, Mosquitto, Gateway Bridge UDP, Gateway Bridge
Basics Station et passerelle REST. Il s’agit du même découpage, exprimé dans le
format de service Jeego ; Docker Compose n’est pas nécessaire pour l’installer.

ChirpStack est épinglé en **4.11.0**, comme le client Python du plugin LNS étudié
(`jeedom/plugin-lns`, branche `beta`). Les deux Gateway Bridge sont en
**4.0.11**, comme le déploiement v4 du plugin. PostgreSQL 16 et Redis 7 satisfont
les [prérequis éditeur](https://www.chirpstack.io/docs/chirpstack/requirements.html).
La région **EU868** reprend les canaux et paramètres du
[fichier officiel de ChirpStack 4.11.0](https://github.com/chirpstack/chirpstack/blob/v4.11.0/chirpstack/configuration/region_eu868.toml).

## Accès par défaut

| Composant | Accès depuis la box / le LAN | Usage |
| --- | --- | --- |
| ChirpStack | `http://<IP-box>:8080` ; `127.0.0.1:8080` | Interface web et API gRPC native. |
| Mosquitto LNS | `127.0.0.1:1884` | MQTT dédié à cette pile, distinct du broker MQTT2 sur 1883. |
| Gateway Bridge UDP | `<IP-box>:1700/udp` | Semtech UDP Packet Forwarder. |
| Gateway Bridge Basics Station | `ws://<IP-box>:3001` | Semtech Basics Station EU868. |
| Passerelle REST | `http://127.0.0.1:8090` | API REST ; le plugin LNS v4 utilise directement gRPC sur 8080. |
| PostgreSQL / Redis | Réseau Docker privé `jeego-lns` | Aucun port publié par défaut. |

Les ports publiés sont modifiables avec l’éditeur commun de Jeego, sans changer
les listeners internes. Le broker et REST sont locaux par défaut. Mosquitto
accepte les connexions anonymes sur le réseau privé et la boucle locale ; pour
le publier sur le LAN, configurer auparavant son authentification et ses ACL.
L’accès web initial est **admin / admin**, comme dans le démarrage officiel :
changer le mot de passe dans ChirpStack après la première connexion.

Les deux types de passerelles partagent les topics
`eu868/gateway/<GatewayID>/event/…`, `state/…` et `command/…`, en Protobuf.
Les événements applicatifs sont publiés en JSON sur
`application/<applicationID>/device/<devEUI>/event/<event>`.
Leurs clients continuent d’utiliser les adresses de la box et les ports choisis,
jamais les adresses temporaires des conteneurs.

## Configuration et données

| Volume Docker | Contenu |
| --- | --- |
| `jeego-lns-postgres-data` | Base ChirpStack, comptes, passerelles, appareils, clés API. |
| `jeego-lns-redis-data` | Sessions et cache Redis, avec persistance AOF. |
| `jeego-lns-config` | Configuration ChirpStack/EU868, configurations des deux bridges et secrets. |
| `jeego-lns-mqtt-config` | Configuration du broker local. |
| `jeego-lns-mqtt-data` | Persistance MQTT. |

Pour rester dans un seul descripteur, la commande de démarrage PostgreSQL
prépare les fichiers TOML avant de déléguer à l’entrypoint PostgreSQL officiel.
Les arguments de configuration contiennent des `\\n` interprétés par
`printf %b` ; les accolades des templates MQTT utilisent `\\173` et `\\175`
pour ne pas être traitées comme des paramètres Jeego. Aucun fichier n’est
téléchargé à l’exécution, aucun chemin Jeedom n’est monté.

Le mot de passe PostgreSQL et le secret de signature de l’API sont générés
aléatoirement au premier démarrage, conservés dans le volume de configuration,
et absents des paramètres publics, de l’état et des journaux Jeego.
PostgreSQL utilise `POSTGRES_PASSWORD_FILE`. Les fichiers TOML sont montés en
lecture seule dans ChirpStack et les bridges. Les extensions `pg_trgm` et
`hstore` sont créées par l’initialisation PostgreSQL, comme dans l’exemple éditeur.

Les fichiers TOML et secrets existants sont conservés lors d’un redémarrage,
d’une recréation et d’une réinstallation. Si une base existe déjà mais que son
mot de passe ou sa configuration ChirpStack manque, le démarrage échoue au lieu
de générer des identifiants désynchronisés. La configuration Mosquitto de base
est, elle, régénérée au démarrage de son conteneur ; adapter le descripteur avant
d’ajouter une authentification ou un pont permanent vers un autre broker.

**Retirer le service** conserve tous les volumes. Pour une sauvegarde complète,
conserver ensemble la base PostgreSQL, les données Redis/MQTT et la configuration.
Un retour à une image précédente conserve les données actuelles : il n’annule
pas une éventuelle migration de schéma SQL. Ne pas changer de version majeure
PostgreSQL sur un volume existant sans migration de la base.

Comme dans le démarrage Docker officiel, la première initialisation de la base
peut produire des erreurs de connexion transitoires dans ChirpStack ; les
conteneurs ont la politique Docker `unless-stopped` et reprennent ensuite.

## Préparer la connexion à Jeedom

Le plugin LNS v4 sait déjà utiliser un **ChirpStack externe** : hôte
`127.0.0.1` si Jeedom utilise le réseau hôte standard de Jeego, ou IP de la box
pour un Jeedom distant ; port gRPC **8080** par défaut, version **4**.
Il peut obtenir une clé API avec le compte ChirpStack, ou utiliser une clé créée
dans ChirpStack. La passerelle REST 8090 n’est pas son point d’entrée gRPC.

Le plugin conserve actuellement des actions d’installation, diagnostic et
sauvegarde fondées sur les services systemd locaux. Elles ne pilotent pas cette
pile Docker. Le service Jeego n’ajoute aucune configuration, aucun compte,
aucun tenant et aucune clé dans Jeedom, et ne modifie pas le dépôt du plugin.

Pour recevoir les événements dans Jeedom, MQTT Manager / LoRaPayload doit
écouter le broker LNS local sur **1884**, ou un pont MQTT explicite doit relier
ce broker à celui déjà utilisé par Jeedom. La connexion gRPC seule ne transporte
pas les événements MQTT et aucun pont n’est créé automatiquement.

