# Installation complète — 0.2

La version `0.2.0` ajoute `jeego install full` et son équivalent web. Elle est
publiée comme release normale pour permettre les mises à jour CLI et web.
La qualification reste partielle : l'image publique ARM64 et les essais
matériels/hôtes réels restent à valider.

## Tester

Télécharger la version dans les
[Releases](https://github.com/jeedom/jeego/releases/latest), vérifier `SHA256SUMS`, puis :

```bash
sudo ./jeego install full
# Choisir l’image et le fuseau lors d'une première installation :
sudo ./jeego install full --image ghcr.io/jeedom/core:4.6.2 --timezone Europe/Paris
```

Pour démarrer depuis le web, installer uniquement le service avec ce binaire,
puis ouvrir l'interface sur le port 81 et cliquer **Installer Docker et Jeedom**.
La section décrit les opérations avant le lancement. Le bouton utilise l'image
configurée sur l'hôte et ne reçoit ni commande arbitraire ni secret du navigateur.
Les étapes et erreurs apparaissent dans **Activité**. Fermer la page n'arrête pas
l'opération. La CLI attend sa fin et renvoie une erreur en cas d'échec.

Depuis 0.3.2, le panneau Jeedom et l'activité affichent la progression de l'image :
nombre de couches détectées, téléchargées et extraites, puis pourcentage et
volume de la couche en cours lorsque Docker les fournit. Il s'agit de la
progression de cette couche, pas d'un pourcentage global ni d'une estimation
de durée. La CLI affiche les mêmes informations en direct sur stderr et garde
le résultat final sur stdout. Les mises à jour sont regroupées toutes les deux
secondes ; la ligne courante est remplacée pour préserver les étapes de
l'installation dans l'historique.

Depuis 0.1.1 ou une version ultérieure, `sudo jeego update` installe la dernière version sur le canal stable.
Depuis 0.1.2, le parcours **Vérifier les mises à jour**, puis **Mettre à jour
Jeego** est également disponible dans le web. La mise à jour du gestionnaire ne
lance pas l'installation Docker/Jeedom ; celle-ci reste une action explicite.
Depuis 0.2.1, le sélecteur web ou `--channel beta` permet d’inclure les préversions ;
le canal stable reste le défaut. Le choix est mémorisé pour CLI et web, sans
downgrade automatique au retour vers stable. Utiliser une machine de test dédiée
pour compléter la qualification.

## Image et plateformes

La référence initiale est **`ghcr.io/jeedom/core:4.6.2`**, issue de
[`infra-semaphore/images/jeedom`](https://github.com/jeedom/infra-semaphore/tree/main/images/jeedom),
avec MariaDB intégrée, initialisation du volume HTML et contrôle de santé.
Le manifeste public consulté le 22 octobre 2026 contient **linux/amd64** et une
attestation, mais **pas linux/arm64**. Le binaire Jeego ARM64 est construit ; son
installation avec cette image est bloquée explicitement tant que la plateforme
n'est pas publiée. Docker peut déjà avoir été préparé à ce stade, mais aucun
volume Jeedom n'est créé. Les tests ARM utilisent une image de test native pour
exercer l'API Docker, les volumes et la reprise ; elle ne remplace pas la
qualification d'un vrai Jeedom ARM64.

L'installation vérifie la plateforme annoncée, enregistre le digest immuable du
manifeste, puis télécharge cette référence pour la plateforme réelle. Elle
contrôle aussi l'architecture et le HEALTHCHECK de l'image locale. Le plan
conserve le digest du manifeste (qui peut être un index multiarchitecture) et
l'identifiant SHA-256 de l'image effectivement utilisée sur la plateforme.
Une reprise ne résout pas de nouveau le tag et ne change donc pas d'image.

## Préparation Docker

Un moteur Linux local compatible est réutilisé avec son API négociée entre
**1.41 et 1.47**. Un moteur trop ancien, imposant une API plus récente, rootless
ou d'une autre architecture est refusé. Un moteur installé mais arrêté fait
l'objet d'une tentative de démarrage explicite ; Jeego ne remplace pas ses paquets.

Sur un hôte sans moteur ni composant Docker installé, Jeego prépare le dépôt APT
Docker officiel si nécessaire, vérifie l'empreinte de sa clé lors de sa création,
puis installe les versions suivantes pour une installation neuve :

| Debian | Suite APT exacte | Docker CE / CLI sélectionnés |
| --- | --- | --- |
| 11 | bullseye | `29.1.3` — voie de compatibilité expérimentale hors support courant Docker |
| 12 | bookworm | `29.8.2` |
| 13 | trixie | `29.8.2` |

`containerd.io` est résolu par APT comme dépendance. Les versions réellement
installées sont consignées dans la CI. Ces versions épinglées ne sont pas une
politique de mise à jour de sécurité automatique. Debian 11 est hors du support
courant documenté par Docker ; Jeego ne prolonge pas le support de l'hôte.
Référence : [installation Docker sur Debian](https://docs.docker.com/engine/install/debian/).

Une installation partielle est complétée au lieu d'être refusée :

- Un dépôt Docker actif dans un fichier `.list` ou `.sources` est réutilisé,
  avec sa clé existante, sans le réécrire ni ajouter un second dépôt. Les entrées
  commentées, désactivées ou présentes dans un fichier de sauvegarde sont ignorées.
- `docker-ce-cli`, `containerd.io` et les paquets Docker partiellement configurés
  n'empêchent plus l'installation. APT installe ou répare les composants manquants
  avec `--fix-broken`, puis Jeego démarre Docker et vérifie son API.
- Si les composants Debian `containerd` ou `runc` sont présents sans composant CE,
  Jeego complète cette famille avec `docker.io`, sans la remplacer par Docker CE.
- Le stockage `/var/lib/docker` et la configuration Docker existants ne sont pas
  purgés ; leur présence ne bloque plus la reprise du moteur. Les contrôles
  d'identité des conteneurs et volumes Jeedom restent appliqués au déploiement.

En cas de reprise ou de dépôt Docker préexistant, APT sélectionne ses versions
candidates : Jeego n'impose pas de retour à une ancienne version du client ou du
runtime. Les autres moteurs (`podman-docker`, Docker Desktop, Moby) restent un
conflit explicite, sans remplacement automatique.

Aucun paquet n'est désinstallé : `--no-remove` fait échouer APT si la résolution
nécessite une suppression. Aucun dépôt étranger n'est réécrit et aucune migration
Debian n'est effectuée. APT attend son verrou jusqu'à 60 secondes, sans supprimer de
fichier de verrouillage. Après un échec APT, vérifier son diagnostic et la
cohérence de dpkg avant de relancer.

## Configuration et ressources

Le service conserve son fichier `config.json` de schéma 1. La configuration
Jeedom est séparée dans `/etc/jeego/jeedom.json`, créée lors du premier plan :

```json
{
  "schema_version": 1,
  "image": "ghcr.io/jeedom/core:4.6.2",
  "timezone": "Europe/Paris",
  "health_timeout_seconds": 600
}
```

Le fuseau initial est repris de l'hôte, avec repli sur UTC. Le délai de santé
peut aller de 30 à 1800 secondes. Une image personnalisée doit avoir une référence
explicite avec tag ou digest, une plateforme compatible, l'initialisation attendue
des volumes et un contrôle de santé Jeedom. `install full` refuse de changer
l'image ou le fuseau d'une installation déjà enregistrée : la mise à jour d'image
appartient au jalon 0.4.0.

| Ressource | Contrat |
| --- | --- |
| `jeego-jeedom` | Un seul conteneur, réseau host, mode privilégié. |
| `jeego-jeedom-html` | Volume local dédié à `/var/www/html`, sans copie implicite du contenu de l'image. |
| `jeego-jeedom-mysql` | Volume local dédié à `/var/lib/mysql`. |
| Labels `io.jeego.*` | Gestionnaire, identifiant d'installation aléatoire et rôle de la ressource. |
| HTTP | Port 80 libre à la création/démarrage ; distinct du port Jeego. |
| Périphériques | `/dev` monté pour les branchements à chaud et les chemins `/dev/serial/by-id` ; `/run/udev` en lecture seule lorsqu'il existe. |
| Arrêt | Délai de 90 secondes, signal prévu par l'image. |
| Redémarrage | En 0.2 : `unless-stopped`. Depuis 0.3 : politique coordonnée avec le mode, voir [supervision](supervision-0.3.md). |
| Journaux Docker | `json-file`, 10 Mio par fichier, 3 fichiers. |
| Espace libre initial | Au moins 5 Gio sur le stockage Docker. |

MariaDB intégrée à cette image utilise un socket Unix avec réseau désactivé.
Jeego n'ajoute pas de port SQL sur l'hôte. Les branchements USB réels, Bluetooth,
découverte réseau, reboot matériel et noyaux des hôtes doivent encore être testés.
Les conteneurs Debian de CI partagent le noyau de leur runner.

Le plan et l'identité des ressources sont écrits atomiquement dans
`/var/lib/jeego/deployment.json`. Les tâches gardent leur format de schéma 1.
Une ressource de même nom sans la bonne identité est refusée. Un autre conteneur,
même arrêté, qui référence les volumes empêche le démarrage. Jeego ne supprime
ni volume ni conteneur pendant cette installation.

## Reprise et erreurs

Relancer la même commande ou **Vérifier / reprendre l'installation** retrouve
les ressources déjà créées. Une installation saine conserve son conteneur et
ses données. Une fois les stockages préparés, leur disparition provoque une
erreur qui demande une restauration ; ils ne sont pas recréés vierges.
Un conteneur déjà enregistré puis supprimé demande aussi une intervention
explicite. Le plan n'est jamais écrasé par une nouvelle installation vide.

Une interruption du gestionnaire laisse la tâche retrouvable dans l'historique.
La reprise est explicite et confronte le plan à Docker, sous le verrou commun
à la CLI, au web et à la mise à jour de Jeego. Il n'y a pas de boucle de réparation
automatique en 0.2. Un état de santé absent, un arrêt, un état unhealthy ou le
dépassement du délai conserve les ressources et signale un échec.

```bash
sudo jeego status
sudo journalctl -u jeego.service -u docker.service -n 100 --no-pager
sudo docker logs --tail 100 jeego-jeedom
sudo docker inspect jeego-jeedom
```

Une réexécution sur une installation complète avec image locale fonctionne sans
accès au registre. Le démarrage normal du gestionnaire ne contacte pas GitHub
ou le registre. Les opérations de mise à jour du Core et les dépendances des
plugins ne sont pas déclenchées par Jeego.

## Registre privé

L'image par défaut est publique. Un autre registre privé peut utiliser
`/etc/jeego/registry-auth.json`, fichier régulier protégé en **0600** :

```json
{
  "username": "COMPTE",
  "password": "TOKEN_DE_LECTURE",
  "serveraddress": "ghcr.io"
}
```

Créer et remplir ce fichier dans un éditeur sur l'hôte ; ne pas placer le secret
dans les arguments de commande. Le registre indiqué doit correspondre à l'image.
Le navigateur et les tâches ne reçoivent pas le secret. Ce fichier est distinct
du token servant à télécharger les Releases GitHub de Jeego.

## Validation de la 0.2.0 et limites

La suite de qualification complète exerce l'installation des paquets et un déploiement natif de test sur les
six combinaisons Debian 11/12/13 et amd64/arm64, avec service systemd et vrai
moteur Docker. Elle teste aussi la vraie image Jeedom sur amd64, la persistance
HTML/SQL, la réexécution et le lancement web. Chromium couvre le parcours visuel.
Les essais utilisent un volume Docker dédié en overlay2 dans des invités
jetables, afin d’éviter la duplication des couches par VFS ; cette configuration de CI n'est jamais appliquée à une machine par l'installateur.

Pendant le développement, cette suite est conservée mais désactivée par défaut.
La lancer dans **Actions → CI and Linux binaries → Run workflow** en cochant
**Validation complète** (`full_validation`). La CI automatique conserve les tests
du code, le parcours web et les builds sur les deux architectures ; la matrice
de déploiement sera réactivée pour la qualification de fin de projet.

Restent requis : publication et qualification de l'image ARM64, essais sur
hôtes réels, accès matériel et validation de l'arrêt/reboot avec données réelles
de test. La qualification complète et les scénarios disque plein/APT interrompu
seront consignés avant d'annoncer le jalon entièrement validé.
