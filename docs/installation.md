# Jeego 0.1.0 — Installation et exploitation

Cette première version de développement fournit le **gestionnaire autonome** :
CLI, service systemd, interface web en français, configuration et diagnostics
persistants. Elle ne déploie pas encore Jeedom. `install full` est prévu en 0.2.0,
la supervision en 0.3.0, la maintenance en 0.4.0 et le reset en 0.5.0.

## Télécharger ou construire

Les exécutions réussies de [GitHub Actions](https://github.com/jeedom/jeego/actions)
fournissent deux artefacts : `jeego-linux-amd64` (x64) et `jeego-linux-arm64`.
Chacun contient une archive et sa somme SHA-256. Les artefacts des branches sont
conservés 14 jours. Aucune release stable n'est annoncée à ce stade.

Choisir **amd64** pour une machine x86-64 (`uname -m` : `x86_64`), ou **arm64**
pour un système ARM 64 bits (`aarch64`). ARM 32 bits n'est pas pris en charge.
Après extraction du ZIP d'artefact GitHub :

```bash
# Exemple x64 ; remplacer amd64 par arm64 sur ARM 64 bits.
sha256sum -c SHA256SUMS-amd64
tar -xzf jeego_linux_amd64.tar.gz
./jeego --version
```

Pour compiler depuis les sources : Go **1.26 minimum**, compilateur stable
récent recommandé. Aucune dépendance Go externe, aucun Node.js ni CDN requis.

```bash
go test -race ./...
go vet ./...
bash scripts/build.sh amd64
bash scripts/build.sh arm64
```

Les binaires distribués sont statiques (`CGO_ENABLED=0`), afin de ne pas dépendre
de la version glibc de l'hôte. Le détecteur de courses utilise CGO pendant les
tests sur les runners natifs ; il n'est pas inclus dans les binaires distribués.

## Installer le service

Prévoir une machine **Debian 11, 12 ou 13**, avec systemd actif et un compte root
ou sudo. Docker n'est pas nécessaire à cette étape et n'est jamais installé ou
modifié par cette version.

```bash
sudo ./jeego install service
# Pour choisir l'écoute lors de la première installation :
sudo ./jeego install service --address 0.0.0.0 --port 8181
```

Ouvrir `http://IP-DE-LA-MACHINE:81` (ou le port choisi). L'interface est **sans
authentification**, pour un réseau local maîtrisé uniquement. Ne pas l'exposer
directement sur Internet. Aucun port de routeur n'est ouvert automatiquement.
L'accès par adresse IP, `localhost`, nom de machine ou `nom-de-machine.local`
est accepté ; un autre nom DNS est refusé pour limiter le DNS rebinding.

La commande copie le binaire vers `/usr/local/bin/jeego`, enregistre
`jeego.service`, l'active au boot et le démarre. La copie de départ peut ensuite
être supprimée. Une réexécution remplace le binaire et l'unité puis redémarre le
service, **en conservant la configuration et l'historique existants**. Les options
`--address`/`--port` ne modifient donc que la configuration initiale.

```bash
sudo jeego status
sudo jeego diagnostic
sudo systemctl status jeego.service
sudo journalctl -u jeego.service -n 100 --no-pager
```

`status` interroge le service par son socket local privé, indépendamment du port
web. `diagnostic` attend la fin de l'opération et renvoie une erreur en cas
d'échec. Le bouton web renvoie immédiatement une tâche lancée (HTTP 202) puis
affiche son résultat. Le diagnostic relève les états de l'hôte et de Docker ;
un Docker absent n'est pas un échec du gestionnaire.

## Configuration et fichiers

| Chemin | Usage |
| --- | --- |
| `/usr/local/bin/jeego` | Binaire autonome installé. |
| `/etc/systemd/system/jeego.service` | Unité systemd embarquée dans le binaire. |
| `/etc/jeego/config.json` | Configuration versionnée, permissions 0600. |
| `/etc/jeego/config.json.last-good` | Dernière configuration ayant permis une écoute valide. |
| `/var/lib/jeego/tasks/*.json` | Historique durable des opérations, permissions 0600. |
| `/run/jeego/` | Verrous interprocessus et socket de contrôle privé. |

Configuration initiale :

```json
{
  "schema_version": 1,
  "web": {
    "address": "0.0.0.0",
    "port": 81
  }
}
```

Pour changer l'écoute, modifier ce fichier puis exécuter
`sudo systemctl restart jeego.service`. L'adresse doit être une IP locale ou
générique valide, le port compris entre 1 et 65535. Une écoute sur `127.0.0.1`
réserve l'accès à la machine ; `0.0.0.0` écoute sur toutes les interfaces IPv4.

En cas de fichier invalide ou de port occupé, le service essaie sa dernière
configuration utilisable, signale le problème dans le web et le journal, et
**conserve le fichier fautif**. Il ne tue pas le service occupant le port. Si les
deux configurations sont invalides, il tente `127.0.0.1:81` en observation seule.
Si aucune écoute n'est possible, l'erreur précise est envoyée au journal.
Le port n'est jamais remplacé silencieusement par un port aléatoire.

Les écritures passent par un fichier temporaire sur le même système de fichiers,
`fsync`, renommage et synchronisation du répertoire. Un historique invalide est
signalé et empêche de nouvelles opérations persistantes ; il n'est pas écrasé.
Le diagnostic permet de localiser le fichier concerné. Avant de l'écarter
manuellement, en conserver une copie pour comprendre l'incident.

## Tâches, reprise et watchdog

Les opérations partagent un verrou système entre CLI et web. Une seconde action
pendant une opération reçoit une erreur explicite (HTTP 409 dans le web).
Fermer le navigateur laisse la tâche du service se terminer. Chaque opération
enregistre son identifiant, son type, ses dates, son étape et son résultat. Son
journal est borné à 100 lignes de 512 octets ; le web affiche les 100 opérations
les plus récentes. Les anciens fichiers de tâches ne sont pas purgés en 0.1.0.

Après interruption, une tâche trouvée en cours sans verrou actif est marquée
« interrompue », sans réexécution automatique. Les reprises métier arriveront
avec les opérations Docker. Une tâche CLI réellement en cours n'est pas
considérée interrompue lors d'un redémarrage du service.

systemd utilise `Restart=always`, avec un délai de 5 secondes et sans limite de
relances. Le watchdog est fixé à 45 secondes. La boucle réelle d'observation
relève l'hôte, teste le statut HTTP et alimente ensuite le watchdog, toutes les
15 secondes sous systemd. Un arrêt ou un blocage de cette boucle coupe le signal.
L'arrêt volontaire reste possible avec `sudo systemctl stop jeego.service`.

## Validation et limites

La CI exécute les tests Go et le détecteur de courses sur des runners natifs
amd64 et arm64, puis construit les deux archives et leurs sommes SHA-256.
Elle teste aussi l'installation du service dans des conteneurs Debian 11/12/13
avec systemd, sans moteur Docker invité : copie fixe, réexécution, configuration
corrompue, arrêt brutal, gel détecté par watchdog et arrêt explicite.
Le conteneur de test Debian 11 utilise l'[archive Debian Security](https://archive.debian.org/debian-security/)
pour ses anciens paquets ; cette adaptation de CI ne modifie aucun dépôt de l'hôte.

Ces tests de conteneurs **ne qualifient pas un reboot matériel ou une VM complète**.
Avant de déclarer le jalon entièrement qualifié, consigner les essais sur hôtes
Debian réels, notamment reboot, disque plein et réseau local. La qualification
de Docker, de l'image Jeedom, de l'USB et du Bluetooth appartient aux jalons
suivants. Le statut « plateforme cible » signifie que le système correspond à
la matrice prévue, sans promettre sa qualification complète.

Le statut Docker est une observation en lecture seule via `/var/run/docker.sock`
avec un délai de deux secondes. Une version accessible n'est pas déclarée
compatible avec le futur déploiement avant sa qualification en 0.2.0.

Pour le développement, on peut utiliser des chemins distincts et un port non
privilégié dans une configuration locale :

```bash
go run ./cmd/jeego run --config /tmp/jeego-dev/config.json \
  --state-dir /tmp/jeego-dev/state --runtime-dir /tmp/jeego-dev/run
```

Créer d'abord ce fichier avec une adresse `127.0.0.1` et un port tel que `8181`.
Utiliser exactement les mêmes chemins pour les autres commandes. Les sockets
Unix sont requis. Les tests ne désactivent ces scénarios que si
`JEEGO_TEST_NO_UNIX=1` est explicitement demandé dans un environnement de
développement qui les interdit ; cette variable n'est jamais définie en CI.

Les tags `v*` déclenchent les mêmes vérifications et préparent une **release de
développement en brouillon** contenant les deux archives et `SHA256SUMS`.
La publication du brouillon reste une action distincte. Aucun tag n'est créé
automatiquement par un push sur `main`.
