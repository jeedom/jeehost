# Jeego — Installation et exploitation

Le service autonome, l’interface et la mise à jour CLI/web sont disponibles
depuis la série 0.1.x. La release normale 0.2.0 ajoute l’installation complète
Docker/Jeedom : voir le [guide 0.2](installation-0.2.md), notamment la limite de
l’image ARM64. La 0.2.1 ajoute le choix du canal stable ou bêta dans la CLI et
l’interface web. Le canal stable reste sélectionné par défaut.

## Télécharger ou construire

Les [GitHub Releases](https://github.com/jeedom/jeego/releases/latest) fournissent
`jeego_linux_amd64.tar.gz` (x64), `jeego_linux_arm64.tar.gz` et `SHA256SUMS`.
Les releases `0.x` restent des versions de développement ; leur publication ne
constitue pas une annonce de la stable `1.0.0`.

Tant que le dépôt est privé, le téléchargement nécessite un compte autorisé ou
un token GitHub. Exemple avec [GitHub CLI](https://cli.github.com/), après sa
connexion au compte disposant de l'accès au dépôt :

```bash
gh release download --repo jeedom/jeego \
  --pattern jeego_linux_amd64.tar.gz --pattern SHA256SUMS
```

Choisir **amd64** pour une machine x86-64 (`uname -m` : `x86_64`), ou **arm64**
pour un système ARM 64 bits (`aarch64`). ARM 32 bits n'est pas pris en charge.
Après téléchargement de l'archive et de `SHA256SUMS` :

```bash
# Exemple x64 ; remplacer amd64 par arm64 sur ARM 64 bits.
sha256sum --ignore-missing -c SHA256SUMS
tar -xzf jeego_linux_amd64.tar.gz
./jeego --version
```

Les [exécutions GitHub Actions](https://github.com/jeedom/jeego/actions) conservent
également les artefacts de build pendant 14 jours, pour les branches en cours
de développement. Leur somme par architecture s'appelle `SHA256SUMS-amd64`
ou `SHA256SUMS-arm64`.

Pour compiler depuis les sources : Go **1.26 minimum**, compilateur stable
récent recommandé. Les dépendances Go sont résolues via `go.mod`/`go.sum` ;
aucun Node.js ni CDN n’est requis pour construire le binaire.

```bash
go test -race ./...
go vet ./...
bash scripts/build.sh amd64
bash scripts/build.sh arm64
```

Les binaires distribués utilisent `CGO_ENABLED=0`. Depuis la 0.16, l’intégration
PAM charge les bibliothèques système Debian libc/libdl et libpam via purego ;
ces exécutables ne sont donc plus entièrement statiques. Aucun compilateur ni
serveur SSH n’est nécessaire sur la box. Le détecteur de courses utilise CGO
pendant les tests natifs et n’est pas inclus dans les releases.

## Installer le service

Prévoir une machine **Debian 11, 12 ou 13**, avec systemd actif et un compte root
ou sudo. Docker n'est pas nécessaire à cette étape et n'est jamais installé ou
modifié par cette version.

```bash
sudo ./jeego install service
# Pour choisir l'écoute lors de la première installation :
sudo ./jeego install service --address 0.0.0.0 --port 8181
```

Ouvrir **`https://IP-DE-LA-MACHINE:81`** (ou le port choisi), vérifier le
certificat local puis se connecter avec le compte **root Debian**. Depuis la 0.16,
le port web accepte uniquement HTTPS : il n’y a pas d’écoute HTTP supplémentaire.
Voir le [guide de première connexion, PAM et certificats](authentication.md).
L’accès par IP, `localhost`, nom de machine ou `nom-de-machine.local` est accepté.
Un autre nom DNS doit être déclaré explicitement dans `tls.hostname`.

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
| `/usr/local/bin/jeego.previous` | Binaire précédent conservé lors d'une mise à jour. |
| `/etc/systemd/system/jeego.service` | Unité systemd embarquée dans le binaire. |
| `/etc/jeego/config.json` | Configuration versionnée, permissions 0600. |
| `/etc/jeego/config.json.last-good` | Dernière configuration ayant permis une écoute valide. |
| `/etc/jeego/github-token` | Token facultatif pour un dépôt privé, fichier protégé en 0600. |
| `/var/lib/jeego/update-channel.json` | Canal stable/beta partagé entre CLI et web, écrit atomiquement. |
| `/var/lib/jeego/self-update-worker.json` | État durable de la mise à jour lancée depuis le web. |
| `/etc/jeego/jeedom.json` | Configuration du déploiement Docker/Jeedom (0.2). |
| `/etc/jeego/registry-auth.json` | Identifiants facultatifs du registre, fichier privé 0600 (0.2). |
| `/var/lib/jeego/deployment.json` | Plan et identité du déploiement, écrit atomiquement (0.2). |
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

L'historique des opérations terminées est purgé automatiquement au démarrage,
après chaque opération et toutes les heures lorsque le service tourne. Jeego
conserve au maximum **30 jours**, **500 opérations terminées** et **10 Mio** de
fichiers d'historique ; les plus anciennes sont supprimées en premier dès qu'une
limite est dépassée. L'âge est calculé depuis la fin de l'opération. Les tâches
en cours restent conservées en plus de ces plafonds. La purge partage le verrou
des opérations CLI/web et attend une prochaine tentative si celui-ci est occupé.
Les fichiers invalides ou étrangers sont conservés ; une erreur de purge est
signalée dans le journal du service sans changer le résultat d'une opération.

## Nom d’hôte

Dans **Hôte → Nom d’hôte**, saisissez le nom de la machine puis choisissez
**Enregistrer le nom**. Un nom court ou un nom DNS complet est accepté :
lettres minuscules, chiffres, tirets et points, 64 caractères maximum. Les IP,
espaces, caractères spéciaux et noms localhost sont refusés.

Jeego applique le nom avec `hostnamectl`, immédiatement et pour les prochains
démarrages. Il adapte uniquement les entrées `127.0.1.1` dans `/etc/hosts`, ou
ajoute cette entrée si elle manque, en préservant les autres adresses, alias et
commentaires. En cas d’échec de la commande, les noms précédents et le fichier
hosts sont restaurés ; les éventuelles erreurs de restauration sont signalées.
Le changement partage le verrou des opérations et son résultat est enregistré
dans l’historique. La configuration est désactivée en observation seule.

L’accès par IP reste utilisable. Pour un accès par nom, la résolution DNS ou mDNS
du réseau doit correspondre au nouveau nom ; Jeego ne modifie pas le serveur DNS.
Le serveur web accepte le nouveau nom sans redémarrer Jeego. Le nom utilisé au
démarrage du service reste accepté jusqu’à son prochain redémarrage.

## Tâches, reprise et watchdog

Les opérations partagent un verrou système entre CLI et web. Une seconde action
pendant une opération reçoit une erreur explicite (HTTP 409 dans le web).
Fermer le navigateur laisse la tâche du service se terminer. Chaque opération
enregistre son identifiant, son type, ses dates, son étape et son résultat. Son
journal est borné à 100 lignes de 512 octets ; le web affiche les 100 opérations
les plus récentes. Les anciens fichiers de tâches ne sont pas purgés en 0.1.x.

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

La CI automatique exécute le formatage, `go vet`, les tests Go avec détecteur de
courses, les tests de publication et le parcours web Chromium, puis construit
les archives natives amd64/arm64 et leurs sommes SHA-256. Elle ne lance aucun
déploiement complet pendant les itérations de développement.

La suite de qualification complète est conservée dans le même workflow. Dans
**Actions → CI and Linux binaries → Run workflow**, cocher **Validation complète**
(`full_validation`, désactivé par défaut). Elle ajoute les six combinaisons
Debian 11/12/13 et amd64/arm64 avec systemd, Docker et déploiement Jeedom.
Elle teste aussi le service sans Docker : copie fixe, réexécution, configuration
corrompue, arrêt brutal, gel détecté par watchdog et arrêt explicite. Les tests
de mise à jour CLI/web et de retour arrière s'exécutent dans ces mêmes invités.
La préparation des binaires de test est réservée à ce mode complet.
Le conteneur de test Debian 11 utilise l'[archive Debian Security](https://archive.debian.org/debian-security/)
pour ses anciens paquets ; cette adaptation de CI ne modifie aucun dépôt de l'hôte.

Ces tests de conteneurs **ne qualifient pas un reboot matériel ou une VM complète**.
Avant de déclarer le jalon entièrement qualifié, consigner les essais sur hôtes
Debian réels, notamment reboot, disque plein et réseau local. La qualification
de Docker et du déploiement Jeedom exercée en CI est détaillée dans le
[guide 0.2](installation-0.2.md) ; l'image ARM64, l'USB et le Bluetooth restent
à qualifier. Le statut « plateforme cible » signifie que le système correspond à
la matrice prévue, sans promettre sa qualification complète.

Le statut Docker est une observation en lecture seule via `/var/run/docker.sock`
avec un délai de deux secondes. Une version accessible n'est pas déclarée
compatible avec l'installation sans les contrôles distincts de `install full`.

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

## Mettre à jour Jeego

Depuis un Jeego `0.1.1` ou ultérieur installé en service :

```bash
sudo jeego update --check
sudo jeego update
```

`--check` vérifie les versions sans installer de binaire. Depuis **0.2.1**,
l’option `--channel stable|beta` mémorise également le canal pour les prochaines
commandes et pour le web :

```bash
sudo jeego update --check --channel beta
sudo jeego update
sudo jeego update --check --channel stable
```

Sans `--channel`, le choix mémorisé est repris ; sans préférence enregistrée,
**stable** est utilisé. `stable` utilise la dernière release normale GitHub ;
`beta` sélectionne la version sémantique la plus récente parmi les releases
stables et préversions publiées (`beta`, `rc`, etc.), en ignorant les brouillons
et les tags invalides. Il ne s’agit pas d’installer le contenu brut d’une branche.
Revenir à `stable` ne réinstalle pas une version plus ancienne : une bêta déjà
installée est conservée jusqu’à une stable plus récente.

`update` utilise le même verrou que les autres opérations, télécharge l'archive
correspondant à l'architecture réelle, vérifie SHA-256, l'en-tête ELF et la
version annoncée par le binaire, puis le remplace atomiquement depuis une
release de `jeedom/jeego` du canal choisi. Il ne fait jamais de downgrade automatique.

Le service est redémarré s'il était actif, puis sa version est vérifiée via son
socket privé. Un service arrêté reste arrêté. En cas d'échec du nouveau service,
le binaire précédent est restauré et son redémarrage est tenté, avec une erreur
explicite et un historique consultable. La configuration et les données sont
conservées ; aucun changement de Docker ou de Jeedom n'est exécuté.

Un échec de réseau, de téléchargement ou de validation laisse le binaire et le
service en place. Les sommes SHA-256 garantissent l'intégrité du téléchargement ;
la confiance repose sur le dépôt GitHub et ses droits de publication, sans
signature indépendante supplémentaire.

En cas de coupure brutale pendant le remplacement, le chemin installé contient
soit l'ancien binaire complet, soit le nouveau, et la sauvegarde `.previous`
reste disponible. Si le remplacement est terminé mais que l'ancien service
tourne encore, relancer `jeego update` termine le redémarrage en vérifiant la
sauvegarde. Une tâche interrompue est conservée dans l'historique. Il n'existe
pas de téléchargement automatique périodique ni de mise à jour sans commande.

Le binaire initial `0.1.0` ne contient pas encore cette commande. Pour passer
une première fois à `0.1.1`, télécharger la release puis exécuter
`sudo ./jeego install service`. Les mises à jour suivantes utilisent `jeego update`.

### Depuis l’interface web (0.1.2 et suivantes)

Depuis **0.2.1**, le sélecteur **Canal de mise à jour** propose **Stable** et
**Bêta — préversions incluses**. Changer de canal mémorise le choix et lance une
vérification, sans installer de binaire. La même préférence est utilisée par la
CLI. Une nouvelle vérification est nécessaire si le canal change avant de
confirmer une installation. Le processus indépendant conserve le canal et la
version confirmés pendant son travail.

Dans **Mise à jour de Jeego**, cliquer sur **Vérifier les mises à jour**, puis sur
**Mettre à jour Jeego** si une version est proposée. La vérification seule ne
modifie pas l’installation. L’interface affiche les étapes et le résultat dans
l’activité. Les boutons restent désactivés pendant une opération.

La mise à jour s’exécute dans l’unité systemd indépendante
`jeego-self-update.service` : fermer le navigateur ou redémarrer le service
principal n’interrompt pas son travail. Pendant le redémarrage, la page attend
la reconnexion, puis se recharge automatiquement lorsque la nouvelle version
répond. En cas d’échec du nouveau service, le processus tente de restaurer
l’ancien binaire ; l’erreur reste consultable après reconnexion. Une requête
perdue n’est jamais renvoyée automatiquement.

Cette fonction nécessite l’installation standard en service, avec les chemins
par défaut et `systemd-run`. Elle est désactivée en mode observation seule.
Pour un dépôt privé, le web utilise uniquement **`/etc/jeego/github-token` en
0600**, partagé avec le processus indépendant. La variable d’environnement
et l’option `--token-file` restent propres à la CLI. Aucun secret n’est demandé
ou affiché dans le navigateur. Sans accès à GitHub, la vérification explique
l’erreur et l’installation reste en place.

Depuis `0.1.1`, exécuter une première fois `sudo jeego update` pour obtenir
`0.1.2` et ses boutons. Depuis `0.1.0`, télécharger une release et réinstaller
le service comme indiqué ci-dessus. Les mises à jour suivantes peuvent se faire
depuis le web.

Pour consulter le processus de mise à jour :

```bash
sudo journalctl -u jeego-self-update.service -n 100 --no-pager
```

### Dépôt privé ou public

Un dépôt privé fonctionne avec un token GitHub finement limité au dépôt
`jeedom/jeego`, permission **Contents: Read-only** (et accès accordé par
l'organisation si nécessaire). Le token n'est jamais inclus dans le binaire.

Pour le conserver sur l'hôte, créer un fichier privé puis le remplir dans un
éditeur, afin de ne pas placer le secret dans l'historique shell :

```bash
sudo install -m 0600 /dev/null /etc/jeego/github-token
sudo nano /etc/jeego/github-token
sudo jeego update --check
sudo jeego update
```

Le fichier contient uniquement le token sur une ligne. Une autre destination
peut être donnée avec `--token-file CHEMIN`. La variable `JEEGO_GITHUB_TOKEN`
est également prise en charge, en priorité sur le fichier ; tenir compte du
filtrage des variables par `sudo`. Le token et les URL signées de téléchargement
ne sont pas enregistrés dans les tâches, la configuration ou les erreurs.
Le token n'est pas transmis au CDN lors d'une redirection GitHub.

Un dépôt public et ses assets publics fonctionnent sans token : aucun changement
du binaire n'est nécessaire si la visibilité du dépôt change. Un token ancien
ou révoqué doit être retiré du fichier ou de l'environnement pour revenir au
mode anonyme. Les appels sans token restent soumis aux limites de l'API GitHub.

Références : [API Releases](https://docs.github.com/en/rest/releases/releases#get-the-latest-release)
et [téléchargement des assets](https://docs.github.com/en/rest/releases/assets#get-a-release-asset).

## Publier une version

Incrémenter `VERSION`, ajouter éventuellement `docs/releases/vX.Y.Z.md` puis
pousser sur `main`. Après les tests du code et les builds natifs, la CI crée
le tag du commit testé et publie les deux archives avec
`SHA256SUMS`. Une release déjà publiée n'est jamais écrasée : un autre contenu
nécessite un autre numéro de version.

La matrice Debian complète est temporairement manuelle pendant le développement.
Lorsqu'elle est demandée, sa réussite conditionne également la publication ; un
échec ou une annulation ne sont pas ignorés. La réactiver dans le parcours
automatique pour la qualification de fin de projet.

Le workflow télécharge et vérifie les artefacts, prépare un brouillon, ajoute
les trois fichiers, puis le rend visible en une dernière étape. Un tag existant
qui ne correspond pas au commit testé bloque la publication. Les tags `v*`
doivent correspondre à `VERSION` et passent les mêmes vérifications. Un suffixe
de préversion publie une prerelease, proposée uniquement sur le canal `beta`.

La CI nécessite seulement `GITHUB_TOKEN` avec `contents: write` dans le job de
publication ; aucun token personnel n'est nécessaire pour créer les Releases.
Un test Chromium vérifie les boutons, la progression, la reconnexion, le
rechargement et l’affichage mobile. Le mode **Validation complète** teste aussi
le remplacement d'un vrai service actif et le retour au
binaire précédent face à un exécutable qui répond à `--version` mais refuse de
démarrer, dans chaque conteneur Debian/architecture. Ces deux scénarios sont
également exécutés depuis l’API web avec un véritable processus systemd
indépendant et une API de release TLS locale simulant un dépôt privé.

## Supervision à partir de la 0.3

Les modes, commandes et diagnostics sont documentés dans le
[guide de supervision 0.3](supervision-0.3.md). La migration conserve les données
et adapte la politique Docker existante sans recréer le conteneur.

## Réinitialisation de Jeedom — 0.5

Dans l’accueil, **Réinitialiser Jeedom** demande la saisie de `RESET`. La commande
CLI équivalente est `sudo jeego reset --confirm RESET`. Cette action efface les
fichiers, plugins, réglages, sauvegardes locales et la base SQL ; aucune sauvegarde
automatique n’est créée. La même image locale et le mode précédent sont conservés.
Voir les protections et la reprise dans le [guide 0.5](reset-0.5.md).
