# API locale pour Jeedom

L'API machine utilise HTTP/JSON sous `/api/v1`, sur un **listener séparé**
`127.0.0.1:82`. Le conteneur Jeedom géré par Jeego utilise le réseau hôte et
peut donc joindre cette adresse. Le listener machine est limité à une adresse
loopback ; l'interface web conserve son port et son fonctionnement actuels.

## Clé et cycle de vie

Jeego génère une clé aléatoire de 256 bits **lors de la création du conteneur**,
puis la conserve dans `/var/lib/jeego/api-key.json`, en mode 0600. La clé est
liée à l'identité de l'installation et au démarrage Linux courant. Elle n'est
pas incluse dans les métadonnées publiques, les réponses d'état ou l'historique
des tâches. Une lecture d'état ou une authentification ne génère jamais de clé.

Jeego injecte ces variables au moment de créer Jeedom, indépendamment du build :

- `JEEGO_API_URL=http://127.0.0.1:82/api/v1`
- `JEEGO_API_KEY=<clé propre à cette installation>`

Le build d'une image **Docker** ne contient pas de clé. Une image disque
fabriquée avec `install full` contient en revanche la clé de fabrication et
l'environnement Docker déjà configuré. Jeego traite ce cas automatiquement :

1. À chaque démarrage physique de la box, l'identifiant Linux
   `/proc/sys/kernel/random/boot_id` change ; cet identifiant ne dépend ni du
   `machine-id` cloné ni d'un marqueur de premier démarrage dans l'image.
2. La clé héritée d'un autre démarrage est immédiatement refusée par l'API,
   même si Docker a déjà relancé le conteneur cloné.
3. Dès que Docker est disponible, Jeego recrée le conteneur avec une nouvelle
   clé aléatoire et l'injecte dans son environnement. L'image locale exacte,
   les volumes HTML/SQL, le mode et le budget de récupération sont conservés.

Cela fonctionne dès le premier démarrage de chaque Luna clonée, puis aux reboots
suivants, sans script de personnalisation externe. Redémarrer seulement Jeego
ou le conteneur dans le même démarrage de l'hôte conserve la clé.

La rotation est une tâche asynchrone, exécutée avant la supervision ordinaire.
Docker indisponible ou encore en relance ne consomme pas de tentative. Une
rotation échouée est réessayée au plus trois fois dans le même démarrage,
avec attente croissante ; le budget est conservé après redémarrage de Jeego.
Son propre plan interrompu est repris avec la même image et la même clé dans
ce démarrage. Une maintenance d'image/hôte ou un reset déjà en cours n'est pas
repris ou contourné par cette rotation ; il doit être terminé d'abord. Les échecs
restent dans l'historique et une reprise explicite est possible avec les commandes
ci-dessous. Une installation volontairement arrêtée ou suspendue reste arrêtée.

Un conteneur antérieur à l'API, sans fichier de clé, doit d'abord être recréé
avec `api enable`. Un reset avec nouvelle identité Jeedom crée aussi une nouvelle clé.

Une rotation impose de recréer le conteneur, car Docker ne permet pas de
modifier son environnement par un simple redémarrage :

```bash
# Installation existante : ajouter les variables sans changer d'image.
sudo jeego api enable --yes

# Révoquer l'ancienne clé et transmettre la nouvelle à Jeedom.
sudo jeego api rotate --yes
```

Ces commandes réutilisent l'image locale exacte et les volumes HTML/SQL,
respectent un arrêt volontaire et ne téléchargent pas d'image. La reprise
conserve le plan, la cible et la génération de clé. La nouvelle clé est écrite
après suppression de l'ancien conteneur et avant création du remplaçant.
Pour une rotation manuelle dans le même démarrage, l'ancienne reste valide
si l'ancien conteneur ne peut pas être arrêté. Après reboot de l'hôte, elle est
déjà invalide grâce à la vérification du `boot_id`.
Une clé illisible ou exposée par ses permissions bloque la préparation avant
interruption de Jeedom et n'est jamais écrasée silencieusement.

Un changement de port d'API nécessite de recréer Jeedom avec `api enable`
pour actualiser `JEEGO_API_URL`. Exemple de configuration schema 1 :

```json
{
  "schema_version": 1,
  "web": {"address": "0.0.0.0", "port": 81},
  "api": {"address": "127.0.0.1", "port": 82}
}
```

Les anciens fichiers sans section `api` reçoivent les valeurs par défaut
(port 83 si leur interface web utilisait déjà le port 82). Si le
port de l'API est occupé, Jeego conserve son interface et signale l'indisponibilité
dans ses avertissements. Aucun port LAN n'est ouvert pour cette API.

## Authentification et droits

Chaque appel, y compris `/health`, porte `Authorization: Bearer <clé>`.
La clé n'est acceptée ni en query string, ni dans un cookie, ni via le jeton
CSRF de l'interface. L'API refuse les appels avec un en-tête d'origine navigateur.
Aucune route ne permet de lire ou de faire tourner la clé par l'API elle-même.

La clé donne accès aux informations hôte/Jeedom, à l'historique des tâches et
à la gestion des services du catalogue. Elle ne donne pas de route de reset,
de modification réseau, de mise à jour APT ou d'exécution de commandes.

L'interface web existante reste un accès d'administration sans authentification,
réservé au réseau local maîtrisé. La clé machine n'ajoute pas d'authentification
à cette interface ; sa sécurisation reste un chantier distinct. Les administrateurs
Docker et les processus du conteneur peuvent lire la clé injectée en environnement.

## Routes

Toutes les routes ci-dessous sont relatives à `JEEGO_API_URL`.

| Méthode | Route | Résultat |
| --- | --- | --- |
| GET | `/health` | Santé HTTP de Jeego et version du contrat API. |
| GET | `/info` | Version Jeego, hôte/Docker, état et version Core de Jeedom, services observés. |
| GET | `/services/catalog` | Descriptions JSON, paramètres, conteneurs et actions disponibles. |
| GET | `/services` | États des services, issus de l'observation périodique. |
| GET | `/services/{service}` | État observé d'un service connu. |
| POST | `/services` | Installer un service connu, corps `{"type":"mosquitto"}`. |
| POST | `/services/{service}/actions/{action}` | Lancer une action du catalogue. |
| GET | `/services/{service}/logs` | Journaux bornés ; `?container=<id>` sélectionne un conteneur générique. |
| GET | `/tasks` | Les 100 tâches les plus récentes : `tasks` et `truncated`. |
| GET | `/tasks/{id}` | État, étapes, journaux et résultat d'une tâche. |

Les réponses d'observation utilisent les relevés partagés du service. Sans
navigateur authentifié actif, ils sont renouvelés toutes les cinq minutes,
y compris la taille des volumes, avec leurs horodatages réels. Les appels machine
ne maintiennent pas la cadence rapide de l'interface ; ils n'interrompent pas
la collecte périodique ni la supervision de Jeedom.

Le catalogue embarque `mosquitto`, `redis`, `lns` (ChirpStack), `zerotier`,
`cloudflared` et `vscode` (code-server) et inclut les descriptions locales
valides dans `/etc/jeego/services.d`. Voir [le format des services](services.md).
Chaque entrée expose `id`, `name`, `definition` et `actions`. Un `setup_hint`
facultatif explique un prérequis lorsque `config_ready` est faux. Les paramètres et
leurs valeurs sont publics, sauf ceux de type `secret`. Un secret est fourni
à l’installation dans `parameters` et conservé dans le plan privé en mode 0600 ;
sa valeur est absente des états web et machine. Omettre sa clé à la configuration
conserve sa valeur ; une nouvelle valeur la remplace. Une chaîne vide explicite
est refusée pour un secret obligatoire. `definition.setup_hint` donne une
indication d’installation et `definition.containers[].web` décrit l’interface HTTP
facultative sans fournir d’URL contenant des identifiants.

Depuis 0.15.6, `resources.cpu_percent` est normalisé sur la capacité totale de
l’hôte : 100 % correspond à tous ses cœurs logiques, comme dans l’interface.
Sur quatre cœurs, un cœur entièrement occupé représente 25 %. `cpu_count` reste
une métadonnée ; ne pas diviser à nouveau le pourcentage. Une mesure absente
reste `null` ou omise, distincte d’une consommation mesurée à zéro.

Les requêtes de mutation portent un objet JSON et `Content-Type: application/json`.
Le corps est limité à 256 Kio et les champs inconnus sont refusés. `install`,
`start`, `stop`, `restart`, `recreate`, `update` et `remove` sont communs.
Les services du catalogue proposent aussi `configure` et `revert` ; Mosquitto
garde sa configuration d’écoute MQTT Manager et permet de modifier ses
correspondances de ports. Pour `update`,
`recreate`, `remove`, `configure` et `revert`, fournir `"confirm":true`.
`remove` conserve les volumes, y compris pour un déploiement partiel.
`install` sur un service générique déjà installé est refusé : utiliser
`configure`, `recreate` ou `update`. Mosquitto conserve son comportement historique.

`POST /services` accepte `type`, `parameters`, `ports` et soit `version` pour un seul
conteneur, soit `versions` indexé par identifiant de conteneur :

```json
{"type":"redis","parameters":{"port":"6380"},"version":"7-alpine"}
```

Les valeurs de `parameters` sont toutes des chaînes. `configure` fusionne les
paramètres fournis avec les valeurs enregistrées et recrée le service :

```json
{"confirm":true,"parameters":{"port":"6381"}}
```

`ports` remplace les correspondances éditables des seuls conteneurs nommés.
`host` est une chaîne numérique de 1 à 65535, `container` un entier de 1 à 65535,
`protocol` vaut `tcp` (défaut) ou `udp`, `address` est une adresse IP (défaut
`127.0.0.1`). Par exemple, pour publier Redis sur le LAN :

```json
{"confirm":true,"ports":{"redis":[{"host":"6381","container":6379,"protocol":"tcp","address":"0.0.0.0"}]}}
```

Une liste vide supprime les publications éditables du conteneur ; une clé omise
les conserve. Les correspondances enregistrées prennent priorité sur les ports
du fichier et les paramètres associés. Elles sont autorisées seulement à
l’installation ou avec `configure`. Les conteneurs en réseau hôte les refusent.
Le processus doit écouter sur le port cible : la correspondance ne modifie pas
sa configuration interne. Voir [services.md](services.md) pour le format complet.

Mosquitto (`ports.broker`) utilise un réseau privé pour les nouvelles
installations. Pour un broker existant en réseau hôte, fournir explicitement
`ports.broker` à `configure` déclenche la migration. Sans cette clé, ses appels historiques
MQTT2 conservent le réseau et les correspondances actuels. Les accès locaux TCP
1883/8883 restent réservés pour MQTT Manager et les plugins ; ils sont ajoutés
automatiquement si les publications choisies ne les couvrent pas déjà.

Pour `update`, `version`/`versions` choisissent uniquement un tag ou digest dans
le dépôt du conteneur décrit. Sans version, la référence suivie est conservée.
`revert` demande `container` et une `image` issue de l’historique de ce conteneur
(`container` facultatif pour Mosquitto). Il conserve les données actuelles.

Après interruption, l’action `recreate` avec `{"confirm":true}` reprend le plan
persisté, sans nouvelle cible ni paramètres. Un retrait permet d’annuler un plan
en échec avant réinstallation avec d’autres réglages. Un catalogue local invalide
est signalé par une entrée `catalog-error` contenant `error` et aucune action.

Une mutation acceptée renvoie **202** avec la tâche et un en-tête `Location`
vers `/tasks/{id}`. Elle continue après déconnexion du client. Le verrou global
est partagé avec la CLI, le web, la supervision et les changements réseau.
Un 202 signifie « accepté », le succès est indiqué par `status: succeeded`
dans la tâche. Les états terminaux sont `succeeded`, `failed` et `interrupted`.
Les états des services peuvent rester anciens jusqu'au prochain relevé périodique.
Lorsqu’une opération prend le verrou, le dernier état et les mesures sont
conservés avec `observation_busy:true`, sans transformer cette attente en erreur.
Le tableau `containers` a le même format pour Mosquitto et les services génériques.
Chaque membre indique `network` et ses `ports` effectifs. Le champ `ports` du
service contient les seules correspondances éditables, indexées par conteneur.

Les erreurs ont un format stable :

```json
{"error":{"code":"unauthorized","message":"Clé API absente ou invalide"}}
```

| HTTP | Signification |
| --- | --- |
| 400 | JSON, action ou confirmation invalide. |
| 401 | Clé absente ou invalide. |
| 403 | Appel avec origine navigateur. |
| 404 | Route, type de service ou tâche inconnu. |
| 405 | Méthode refusée ; voir `Allow`. |
| 409 | Opération occupée, indisponible ou mode observation seule. |
| 415 | Type de contenu incorrect. |
| 500 | Stockage des tâches inaccessible. |
| 503 | Première observation d'un service encore indisponible. |

## Appel depuis Jeedom

Exemple PHP en lecture, sans enregistrer la clé dans la configuration Jeedom :

```php
$url = getenv('JEEGO_API_URL');
$key = getenv('JEEGO_API_KEY');
if (!$url || !$key) {
    throw new RuntimeException('API Jeego non configurée');
}
$curl = curl_init($url . '/services');
curl_setopt_array($curl, [
    CURLOPT_RETURNTRANSFER => true,
    CURLOPT_HTTPHEADER => ['Authorization: Bearer ' . $key],
    CURLOPT_CONNECTTIMEOUT => 2,
    CURLOPT_TIMEOUT => 5,
]);
$result = curl_exec($curl);
$status = curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
curl_close($curl);
if ($result === false || $status !== 200) {
    throw new RuntimeException('API Jeego indisponible (HTTP ' . $status . ')');
}
$services = json_decode($result, true, 512, JSON_THROW_ON_ERROR);
```

L'intégration consommatrice dans le Core/MQTT2 reste à brancher : Jeego fournit
ici le contrat, l'authentification, le catalogue et l'injection d'environnement.

## Ajouter un type de service

Ajouter un fichier JSON dans `internal/deploy/services/` pour une description
embarquée ou dans `/etc/jeego/services.d` sur une box suffit à étendre le catalogue,
les formulaires et les routes génériques. Le format et l’exemple multi-conteneur
sont documentés dans [services.md](services.md). `services.go` assemble le catalogue
et `service_runtime.go` porte les opérations partagées sous verrou.

Chaque service maîtrise ses dépôts d’images, labels de propriété, montages et
paramètres autorisés. L’API peut sélectionner une description connue et ses
paramètres ; elle ne peut pas ajouter de description, de montage hôte, de mode
privilégié ou de commande Docker arbitraire.
