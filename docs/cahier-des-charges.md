# Jeego — Cahier des charges

Version du document : **1.4** — 22 octobre 2026.

Statut : périmètre de la V1 validé dans les échanges du projet, à implémenter.
Le [planning des versions](planning-versions.md) définit les étapes de livraison.
Les exigences ci-dessous décrivent le comportement attendu, pas des fonctions
déjà disponibles.

## 1. Objectif

Jeego est un exécutable Go installé directement sur une machine Debian dédiée
à Jeedom. Il prépare l'environnement Docker, déploie une instance Jeedom,
surveille son fonctionnement et permet de maintenir son environnement système.

L'utilisateur doit pouvoir copier le binaire adapté à sa machine puis exécuter :

```bash
sudo ./jeego install service
# Ou, pour préparer également Docker et Jeedom :
sudo ./jeego install full
```

Jeego fournit une interface web de gestion sur le port 81 par défaut. Cette
interface doit rester disponible lorsque Docker est absent ou en panne, ou
lorsque Jeedom ne fonctionne plus.

## 2. Périmètre fonctionnel

| Identifiant | Exigence V1 |
| --- | --- |
| PLAT-01 | Fonctionner sous Debian 11, 12 et 13, en amd64 et arm64. |
| INST-01 | Installer Jeego comme service systemd démarré au boot et relancé après panne. |
| INST-02 | Installer Docker et les prérequis manquants sans détruire une installation existante. |
| INST-03 | Fournir une commande d'installation complète, reprenable après interruption. |
| WEB-01 | Servir une interface embarquée, en français, sur un port configurable, 81 par défaut. |
| DOCK-01 | Déployer Jeedom en réseau host, mode privilégié et avec accès USB. |
| DATA-01 | Conserver durablement les données HTML et MariaDB lors des opérations ordinaires. |
| SUP-01 | Surveiller le conteneur et la santé de Jeedom, avec récupération selon le mode choisi. |
| IMG-01 | Détecter les mises à jour d'image par digest SHA-256. |
| IMG-02 | Remplacer l'image sur demande, y compris forcer une recréation avec le même digest. |
| HOST-01 | Proposer séparément la mise à jour des paquets de l'hôte Debian. |
| WIFI-01 | Gérer le Wi-Fi directement depuis Jeego sur tout hôte équipé et pris en charge ; implémenté en 0.6, qualification réelle à compléter. |
| NET-01 | Configurer l'IPv4 de l'hôte en DHCP ou IP fixe, avec masque, passerelle et DNS, sur toutes les box prises en charge ; implémenté en 0.6, qualification réelle à compléter. |
| BACKUP-01 | Récupérer depuis Jeego les sauvegardes Jeedom locales déjà disponibles ; prévu pour la 0.7. |
| CORE-01 | Afficher la version du Core réellement installé, distincte de la référence Docker ; prévu pour la 0.7. |
| RESET-01 | Réinitialiser Jeedom pour repartir d'une installation vierge. |
| JOB-01 | Exécuter les opérations longues indépendamment de la connexion du navigateur. |
| API-01 | Préparer une API interne versionnée et une future intégration depuis Jeedom. |
| SEC-01 | Préparer l'ajout ultérieur de l'authentification, sans authentification en V1. |
| SELF-01 | Distribuer les binaires dans GitHub Releases et mettre à jour Jeego explicitement avec `jeego update` dès 0.1.1, et depuis le web dès 0.1.2. |

### 2.1. Exclusions explicites

- Mise à jour du Core Jeedom déjà installé ou des plugins.
- Gestion, conservation, réparation ou réinstallation des dépendances des plugins.
- Windows et macOS, y compris pour les versions futures.
- Support initial d'autres distributions Linux, d'autres architectures ou d'autres
  moteurs de conteneurs que Docker Engine.
- Migration automatique d'une installation Jeedom existante vers Docker.
- Pilotage de plusieurs instances Jeedom, de Kubernetes ou d'un Docker distant.
- Migration majeure de Debian, par exemple de Debian 11 vers Debian 13.
- Remplacement d'un système de sauvegarde ou orchestration générale de sauvegardes.
- API publique destinée à Jeedom et authentification : évolutions ultérieures.
- Mise à jour automatique sans commande explicite ; la mise à jour du binaire
  via `jeego update` fait partie du périmètre depuis le jalon 0.1.1.

Le remplacement de l'image met à jour les composants système du conteneur.
Il conserve le code du Core présent dans le volume HTML et ne déclenche pas
l'outil de mise à jour applicative de Jeedom. L'initialisation d'un volume neuf,
à l'installation ou au reset, utilise le Core fourni par l'image retenue.

## 3. Plateformes et prerequis

### 3.1. Matrice cible

| Hôte | amd64 | arm64 | Particularité |
| --- | --- | --- | --- |
| Debian 11 Bullseye | À qualifier | À qualifier | Compatibilité Docker à valider spécifiquement. |
| Debian 12 Bookworm | À qualifier | À qualifier | Installation et fonctionnement à tester. |
| Debian 13 Trixie | À qualifier | À qualifier | Installation et fonctionnement à tester. |

La matrice exprime une cible de compatibilité, pas des résultats de tests acquis.
Les architectures du binaire Jeego et de l'image Jeedom doivent correspondre.
La publication de l'image Jeedom en amd64 et arm64 est un prérequis externe à
valider avant d'annoncer ces deux architectures comme disponibles.

Le support LTS de Debian 11 s'est terminé le 31 août 2026. Au 22 octobre 2026,
Docker ne liste plus Debian 11 parmi les versions couvertes par sa documentation
d'installation courante. Jeego devra valider et documenter une version Docker
compatible et son mode d'installation, ou réutiliser une installation compatible
déjà présente. Il ne doit pas faire passer Debian 11 pour Debian 12 dans les
dépôts APT, ni annoncer une couverture de sécurité de l'hôte qu'il ne fournit pas.

### 3.2. Contrôles préalables

- Détecter la distribution, sa version, l'architecture, systemd et les droits requis.
- Vérifier les accès aux dépôts de paquets et au registre lors des opérations
  qui nécessitent Internet ; le démarrage normal doit fonctionner hors ligne.
- Vérifier l'espace disque, les ports requis et la disponibilité des stockages.
- Identifier Docker, sa provenance, sa version, son API et son état lorsqu'il existe.
- Vérifier la disponibilité d'une image pour l'architecture réelle de l'hôte.
- Signaler les incompatibilités avant une modification destructive.

L'hôte doit être dédié à Jeedom. Le système de l'image peut différer de celui
de l'hôte ; leur compatibilité doit être vérifiée sur la matrice cible.

## 4. Distribution, service et configuration

### 4.1. Binaire et chemins

- Distribuer un binaire par architecture Linux, avec version et somme de contrôle.
- Embarquer les fichiers web dans le binaire, sans dépendance à un CDN ni à un
  environnement Node.js sur la machine cible.
- Installer le binaire dans `/usr/local/bin/jeego` et le service `jeego.service`.
- Stocker la configuration dans `/etc/jeego/` et l'état durable dans `/var/lib/jeego/`.
- Réserver `/run/jeego/` aux fichiers temporaires et verrous d'exécution.
- Envoyer les journaux au journal système et borner les journaux des opérations.
- Protéger les fichiers contenant des paramètres sensibles contre la lecture
  par des utilisateurs non autorisés.

### 4.2. Service permanent

- `install service` installe, active au boot et démarre le service.
- Copier le binaire à l'emplacement fixe avant d'enregistrer le service : déplacer
  ou supprimer la copie de départ ne doit pas empêcher le prochain démarrage.
- Utiliser systemd pour la relance après sortie inattendue et un watchdog pour
  les blocages. L'émission du signal watchdog doit refléter le fonctionnement
  réel de Jeego ; une tâche indépendante qui continue à répondre ne suffit pas.
- Prévoir un délai entre les relances et une politique évitant que systemd
  abandonne définitivement le service après une courte série d'échecs.
- Conserver la possibilité d'un arrêt volontaire par l'administrateur système.
- Démarrer l'interface même si Docker est absent, arrêté ou inaccessible ;
  l'existence ou le bon fonctionnement de Docker ne conditionne pas le service.
- Gérer les erreurs de configuration et d'état sans écrasement silencieux :
  utiliser le dernier état valide lorsqu'il existe et proposer un diagnostic.
  Sans état valide exploitable, rester en observation et attendre une intervention
  explicite avant toute mutation des ressources Jeedom.

La permanence du service couvre les pannes logicielles récupérables. Elle ne
constitue pas une garantie de disponibilité d'une machine ou d'un disque en panne.

### 4.2.1. Distribution et mise à jour du gestionnaire

- GitHub Releases fournit les archives amd64/arm64 et `SHA256SUMS`, après CI.
- `jeego update` télécharge la dernière release publiée sans marqueur de préversion,
  vérifie son intégrité, sa plateforme et sa version, puis remplace le binaire
  installé atomiquement en conservant une copie du précédent.
- Redémarrer un service actif et vérifier sa version ; restaurer le précédent
  en cas d'échec. Un service arrêté reste arrêté.
- Conserver la configuration et l'historique, partager le verrou d'opération
  avec la CLI et le web, et enregistrer les étapes de la mise à jour.
- `jeego update --check` ne modifie pas l'installation. Aucun downgrade implicite.
- Le web propose la vérification puis l’installation explicite, avec suivi,
  reconnexion et rechargement après redémarrage. Un processus systemd indépendant
  poursuit l’opération et son éventuel retour arrière lorsque le service redémarre.
  Le dépôt privé utilise le fichier de token protégé sur l’hôte.
- Les dépôts privés utilisent un token GitHub Contents en lecture protégé,
  sans inclusion du token dans les binaires ou les journaux ; un dépôt public
  fonctionne sans token.
- Une release publiée n'est pas écrasée ; `VERSION` pilote la publication en CI.

### 4.3. Paramètres

| Paramètre | Règle |
| --- | --- |
| Adresse d'écoute web | Configurable ; accès réseau local prévu en V1. |
| Port web | `81` par défaut ; un conflit est signalé sans arrêter un autre service. |
| Référence d'image | Registre/dépôt/tag configurables ; dépôt prévu : `ghcr.io/jeedom/core`. |
| Digest actif | Enregistré après déploiement et distingué du tag demandé. |
| Stockages Jeedom | Deux volumes Docker nommés et identifiés comme gérés par Jeego. |
| Mode de supervision | Auto par défaut après installation complète ; mode conservé sur disque. |
| Fuseau horaire | Repris de l'hôte ou configuré explicitement. |
| Délais et tentatives | Paramétrables avec valeurs par défaut bornées et documentées. |

La version 0.2 choisit `ghcr.io/jeedom/core:4.6.2` et des versions Docker
épinglées, détaillées dans le [guide 0.2](installation-0.2.md). L’image ARM64
et la qualification sur hôtes réels restent des conditions de validation du jalon. Un tag de développement ne doit pas être choisi implicitement.
Une modification du port doit être vérifiée avant son application ; en cas
d'échec de l'écoute, conserver la configuration utilisable précédente.

## 5. Installation

### 5.1. `jeego install service`

1. Vérifier les prérequis du service et les privilèges nécessaires.
2. Installer le binaire, les répertoires, la configuration et l'unité systemd.
3. Activer et démarrer Jeego.
4. Afficher l'adresse de l'interface et le résultat de chaque étape.

Cette commande n'installe pas Docker et ne crée pas Jeedom. Une seconde
exécution conserve la configuration et l'état existants.

### 5.2. `jeego install full`

1. Installer le service, ou réutiliser celui déjà présent.
2. Détecter et préparer les prérequis système manquants.
3. Installer Docker si nécessaire, ou vérifier la compatibilité du moteur existant.
4. Activer le démarrage de Docker au boot et vérifier son fonctionnement.
5. Résoudre l'image configurée pour la plateforme, puis la télécharger.
6. Créer ou retrouver les volumes et le conteneur identifiés comme gérés par Jeego.
7. Démarrer Jeedom et attendre le résultat du contrôle de santé.
8. Enregistrer le digest actif et activer la supervision automatique après succès
   pour une première installation ; conserver le mode et l'état souhaité existants
   lors d'une réexécution ou d'une reprise.

La CLI et l'interface utilisent la même logique d'installation. Les étapes
sont enregistrées sur disque. Une reprise reconnaît les éléments déjà créés
sans créer de doublons ni initialiser de nouveau des données existantes.

Un conflit de nom avec un conteneur ou un volume non géré est une erreur
explicite ; Jeego ne doit pas l'adopter ou le supprimer automatiquement.
Une installation Docker compatible existante est réutilisée. Une installation
incompatible est signalée avant toute suppression ou remplacement de paquets.

## 6. Contrat de déploiement Docker

- Utiliser Docker Engine local, de préférence par son API avec négociation de version.
- Déployer une seule instance Jeedom, identifiée par son nom et des labels de gestion.
- Configurer le réseau `host`, le mode privilégié et l'accès aux périphériques USB.
- Rendre les branchements USB à chaud utilisables et les chemins stables
  `/dev/serial/by-id` visibles ; ces comportements doivent être testés réellement.
- Vérifier le fonctionnement des besoins réseau et matériel retenus, notamment
  découverte réseau et Bluetooth lorsque le matériel est disponible.
- En réseau host, vérifier les conflits de ports ; le port HTTP de Jeedom et
  le port de gestion de Jeego doivent rester distincts.
- Persister `/var/www/html` et `/var/lib/mysql` dans deux volumes dédiés.
- Utiliser l'initialisation et la base MariaDB prévues par l'image officielle.
- Appliquer une politique de redémarrage Docker cohérente avec le mode de supervision.
- Respecter l'arrêt propre des services et de MariaDB ; délai initial cible :
  90 secondes, à confirmer avec l'image.
- Borner et faire tourner les logs Docker pour éviter une croissance sans limite.

Une opération ordinaire de démarrage, redémarrage ou remplacement d'image
réutilise exactement les mêmes volumes. Jeego ne propose pas de purge générale
de Docker et ne manipule pas les ressources non identifiées comme siennes.

## 7. Supervision et modes

### 7.1. Responsabilités

| Élément | Responsable principal |
| --- | --- |
| Démarrage et relance de Jeego | systemd et watchdog. |
| Fonctionnement du moteur Docker | Service système Docker ; Jeego affiche et diagnostique son état. |
| Relance d'un conteneur qui sort | Politique Docker, coordonnée avec l'état souhaité enregistré par Jeego. |
| Détection d'un conteneur actif mais Jeedom indisponible | Contrôle de santé de l'image et surveillance par Jeego. |
| Installation, mise à jour, reset | Opérations exclusives gérées par Jeego. |

En cas de panne du moteur, Jeego continue d'afficher son état et permet une
tentative de démarrage/réparation explicite. Il ne réinstalle pas Docker
automatiquement et ne redémarre pas tout le moteur pour un simple échec HTTP.

### 7.2. Modes persistants

| Mode | Comportement |
| --- | --- |
| Auto | Jeedom est souhaité démarré. Récupération automatique après panne confirmée. |
| Manuel | Observation et actions explicites ; aucune récupération automatique. |
| Maintenance | Suspend la récupération pendant une opération ou une intervention. |

Le mode, l'état souhaité et la politique Docker doivent rester cohérents,
y compris après reboot. En mode manuel, la politique Docker ne doit pas relancer
un conteneur volontairement arrêté. Le bouton Arrêter en mode auto doit aussi
changer l'état souhaité, afin de respecter l'arrêt demandé.

Le passage en maintenance pour une opération mémorise le mode précédent.
L'opération rétablit ce mode après succès ; un échec nécessitant une intervention
laisse un état explicite et empêche une relance concurrente dangereuse.

### 7.3. Détection et récupération

- Distinguer absent, arrêté, démarrage en cours, sain, dégradé et en erreur.
- Exploiter le contrôle de santé de l'image, qui vérifie notamment SQL, HTTP et cron.
- Appliquer une période de grâce au démarrage et pendant les opérations attendues.
- Confirmer la panne sur plusieurs observations avant une récupération.
- Coordonner les actions avec Docker pour ne pas redémarrer un conteneur déjà
  en cours de relance ou d'installation.
- Espacer les tentatives et conserver le motif et le résultat de chaque essai.
- Après des échecs répétés, limiter la cadence ou suspendre les essais avec un
  état d'échec visible et une action permettant de réessayer.

Les seuils seront établis et documentés lors de la version `0.3.0`, à partir
des temps de démarrage et des contrôles de l'image ; ils ne sont pas des promesses
de délai de réparation fixées par ce document.

## 8. Maintenance et mises à jour

### 8.1. Deux opérations distinctes

| Action | Cible | Effet attendu |
| --- | --- | --- |
| Mettre à jour l'hôte | Paquets Debian et Docker installés sur l'hôte. | Mettre à jour dans la distribution courante, avec résultat et éventuel besoin de reboot. |
| Mettre à jour l'image | Composants système contenus dans l'image Jeedom. | Télécharger une image officielle puis recréer le conteneur avec ses volumes existants. |

Les deux actions sont déclenchées explicitement. La V1 ne télécharge pas et
n'applique pas une mise à jour en arrière-plan sans demande utilisateur.
Une vérification périodique de disponibilité peut seulement informer l'utilisateur.

### 8.2. Mise à jour de l'hôte

- Afficher les paquets concernés et exécuter une mise à jour compatible avec
  la distribution courante, en respectant les verrous APT/dpkg.
- Installer les seuls prérequis manquants lorsque cela suffit à l'installation.
- Préserver les configurations existantes et signaler les étapes nécessitant
  une intervention ; ne pas accepter silencieusement une suppression critique.
- Prévenir de l'interruption possible de Docker et de Jeedom avant l'opération.
- Afficher un redémarrage requis lorsqu'il est détecté. Un reboot doit être une
  action explicite, avec reprise de Jeego et de l'état souhaité au boot.
- Conserver les journaux et l'état d'une mise à jour interrompue ; ne pas annoncer
  un retour arrière garanti pour une mise à jour de paquets de l'hôte.

### 8.3. Détection de nouvelle image

- Résoudre le tag distant et le manifeste adapté à l'architecture réelle.
- Comparer le digest distant au digest effectivement déployé, pas seulement
  à l'image présente dans le cache local Docker.
- Distinguer digest d'index multiarchitecture, digest de manifeste de plateforme
  et identifiant local d'image ; comparer des identifiants de même nature.
- Épingler le digest choisi pour toute l'opération, même si le tag change ensuite.
- Afficher image, plateforme, digest actif, digest disponible et date du contrôle.
- En cas d'erreur réseau ou d'accès au registre, afficher « vérification impossible »
  plutôt que « à jour » et conserver l'instance active.

### 8.4. Remplacement contrôlé

1. Vérifier la place disponible et télécharger complètement la nouvelle image
   pendant que l'instance actuelle continue de fonctionner.
2. Enregistrer l'opération, l'ancien digest, la configuration et les volumes utilisés.
3. Passer en maintenance et arrêter proprement l'instance.
4. Recréer le conteneur avec le nouveau digest et les mêmes volumes.
5. Vérifier la santé et enregistrer le nouveau digest seulement après succès.
6. Rétablir le mode et l'état souhaité, puis afficher le résultat.

Le bouton Forcer permet de retélécharger/vérifier l'image et de recréer le
conteneur même si le digest est inchangé. La mise à jour n'écrase pas le volume
HTML et n'exécute aucune mise à jour du Core ou des dépendances de plugins.

En cas d'échec du téléchargement, l'instance actuelle reste active. En cas
d'échec après démarrage de la nouvelle image, conserver les données, les deux
digests et les diagnostics. **Aucun retour automatique à une ancienne MariaDB
sur des fichiers potentiellement migrés.** Revenir à une image antérieure peut
nécessiter une restauration cohérente de SQL et des fichiers Jeedom.

Une sauvegarde cohérente avant remplacement est une précondition à documenter
et à rappeler dans l'interface ; Jeego n'ajoute pas en V1 un moteur général de
sauvegarde/restauration ni une garantie de rollback des données. Une suppression
d'image ancienne doit préserver l'image active et toute opération en cours.

## 9. Réinitialisation de Jeedom

### 9.1. Résultat attendu

Le bouton **Réinitialiser Jeedom** et la commande correspondante créent une
installation vierge à partir du **digest de l'image actuellement déployée**.
Le reset est indépendant de la recherche de mises à jour et doit fonctionner
sans accès au registre lorsque l'image est déjà présente localement.

| Supprimé | Conservé |
| --- | --- |
| Conteneur Jeedom et ses deux volumes de données. | Binaire Jeego, service systemd et configuration Jeego. |
| Code/configuration Jeedom persistants, plugins, historiques et base SQL. | Installation et configuration de Docker sur l'hôte. |
| Sauvegardes et journaux stockés dans les volumes Jeedom supprimés. | Référence et digest de l'image active, réglages réseau et fuseau horaire. |
| État temporaire de cette instance. | Mode de supervision à rétablir et ressources Docker extérieures à Jeego. |

Les sauvegardes conservées hors des volumes Jeedom ne sont pas concernées.
La version du Core après reset est celle embarquée dans l'image active ; elle
peut donc différer de celle de l'installation supprimée.

### 9.2. Déroulement et protections

1. Afficher précisément ce qui sera perdu et demander une confirmation explicite,
   par exemple la saisie de `RESET` ; en CLI, demander une confirmation équivalente.
2. Vérifier le digest actif et la présence locale de l'image avant toute suppression.
3. Enregistrer durablement l'intention de reset et le mode précédent.
4. Passer en maintenance et arrêter proprement le conteneur.
5. Vérifier les identités et labels du conteneur et des volumes avant suppression ;
   un stockage partagé ou non reconnu bloque l'opération.
6. Supprimer ces seules ressources puis recréer les volumes et le conteneur.
7. Laisser l'image initialiser Jeedom, vérifier sa santé et rétablir le mode précédent.

Le reset ne fait pas de sauvegarde automatique préalable : l'utilisateur est
informé de son caractère destructif et peut sauvegarder avant de confirmer.
Après interruption du reset, Jeego reprend uniquement l'opération explicitement
confirmée et enregistrée ; il ne transforme jamais une panne ordinaire en reset.
Un échec d'initialisation conserve les diagnostics et laisse la gestion accessible.

## 10. Interface et commandes

### 10.1. Interface web

- Tableau de bord : état de Jeego, Docker et Jeedom, mode choisi, tâche en cours.
- Installation : prérequis, étapes et résultat, avec reprise après erreur.
- Instance : démarrer, arrêter, redémarrer et changer de mode ; afficher la version
  du Core réellement installé à partir de la 0.7.
- Images : référence, digests, contrôle de mise à jour, mise à jour et recréation forcée.
- Hôte : état système, mises à jour des paquets et redémarrage requis.
- Réseau : sur toutes les box prises en charge, état des interfaces et passage
  DHCP/IP fixe avec adresse, masque, passerelle et DNS ; implémenté en 0.6, qualification réelle à compléter.
- Sauvegardes : lister et télécharger les archives Jeedom locales existantes,
  si disponibles ; prévu pour la 0.7.
- Journaux : installation, maintenance, santé et récupération, sans secrets affichés.
- Configuration : adresse/port web et paramètres d'exploitation.
- Réinitialisation : action destructive identifiable et confirmation dédiée.
- Wi-Fi : panneau disponible selon les interfaces Wi-Fi présentes, implémenté en 0.6, qualification réelle à compléter ; état, scan et connexion
  gérés sur l'hôte même lorsque Docker ou Jeedom est arrêté.

Les étapes, l'état courant et les erreurs doivent rester compréhensibles sans
connaissance de Docker. Une tâche continue après fermeture de la page et son
avancement est retrouvé à la reconnexion. L'interface doit rester utilisable
sur mobile et sur ordinateur.

### 10.2. Contrat minimal de CLI

| Commande | Fonction attendue |
| --- | --- |
| `jeego --help`, `jeego --version` | Aide et version du binaire. |
| `jeego update`, `jeego update --check` | Mettre à jour Jeego via GitHub Releases, ou vérifier sans modification. |
| `jeego install service` | Installer et démarrer uniquement le gestionnaire. |
| `jeego install full` | Installer le service, les prérequis, Docker et Jeedom. |
| `jeego run` | Exécuter Jeego au premier plan, notamment depuis systemd. |
| `jeego status` | Afficher les états de Jeego, Docker, Jeedom et de la tâche en cours ; inclure la version du Core à partir de la 0.7. |
| `jeego start`, `jeego stop`, `jeego restart` | Piloter l'instance en respectant son état souhaité. |
| `jeego image check` | Vérifier la disponibilité d'une nouvelle image. |
| `jeego image update` | Appliquer une nouvelle image ; option de recréation forcée. |
| `jeego reset` | Réinitialiser après confirmation explicite. |
| `jeego network status` | Consulter les interfaces et leur configuration IP sur tous les hôtes pris en charge ; implémenté en 0.6, qualification réelle à compléter. |
| `jeego network set` | Choisir une interface et appliquer DHCP ou IPv4 fixe avec masque, passerelle et DNS ; implémenté en 0.6, qualification réelle à compléter. |
| `jeego wifi status`, `jeego wifi scan` | Sur tout hôte équipé et pris en charge, consulter l'état et rechercher les réseaux ; implémenté en 0.6, qualification réelle à compléter. |
| `jeego wifi connect`, `jeego wifi disconnect` | Sur tout hôte équipé et pris en charge, connecter/changer de réseau ou déconnecter le Wi-Fi ; implémenté en 0.6, qualification réelle à compléter. |

Les options détaillées et les commandes de configuration seront précisées dans
l'aide au fil des versions. Toutes les mutations doivent partager les mêmes
verrous, règles et opérations que l'interface. La CLI renvoie un code de sortie
non nul en cas d'échec et distingue « opération terminée » de « opération lancée ».

### 10.3. Wi-Fi de l’hôte — implémenté en 0.6, qualification réelle à compléter

L'exigence `WIFI-01` ajoute la gestion du Wi-Fi directement à Jeego, qui
s'exécute sur l'hôte équipé de Wi-Fi. Cette fonction est implémentée ; voir le [guide réseau](network-0.6.md) pour
les restrictions et la qualification restante.

- Détecter les interfaces Wi-Fi présentes sans condition de modèle matériel,
  de nom d’hôte, de marqueur logiciel ou d’architecture. Le panneau web, la CLI
  et les mutations utilisent les mêmes capacités réelles de l’interface.
- Identifier la radio partagée par plusieurs interfaces lorsque disponible ;
  ne pas présenter chaque interface logique comme une carte physique distincte.
- Piloter le NetworkManager de l'hôte depuis Jeego, par son API D-Bus ou par
  `nmcli` avec arguments séparés et délais bornés. Aucun partage D-Bus avec
  le conteneur ni fonctionnement du plugin Luna ne doit être nécessaire.
- Vérifier la présence du service et de l'interface Wi-Fi ; afficher la cause
  d'indisponibilité sans modifier le gestionnaire réseau ou la liaison Ethernet
  implicitement.
- Afficher en tête de la page les connexions actives, leurs adresses IP et les vitesses
  de liaison disponibles ; distinguer une interface activée d’une connexion établie.
- Afficher interface, état de connexion, SSID actif, signal et adresse IP ;
  permettre le scan des réseaux, la connexion à un point d'accès existant,
  le changement de réseau et la connexion/déconnexion de l'interface Wi-Fi.
- Confier la persistance des profils et la reconnexion après reboot à
  NetworkManager sur l'hôte. Préserver les profils existants et Ethernet ;
  aucune suppression globale de profils ni désactivation réseau globale.
- Garder ces fonctions utilisables lorsque Docker est absent ou arrêté ou que
  Jeedom est indisponible ; une recréation du conteneur ou un reset Jeedom ne
  modifie pas la connexion Wi-Fi de l'hôte.
- Masquer la saisie du mot de passe dans le web et la CLI. Prévoir en CLI une
  saisie interactive masquée ou un fichier protégé, sans mot de passe dans les
  arguments du processus. Ne jamais exposer le secret dans les journaux,
  l'historique des tâches, les erreurs ou les réponses de lecture.
- Avant une modification susceptible de couper l'accès, conserver la
  configuration précédente et armer un retour automatique avec un délai borné.
  Confirmer l'accès à Jeego après application ; sans validation ou en cas
  d'échec, rétablir la configuration précédente. La fermeture du navigateur ou
  le redémarrage de Jeego ne doit pas annuler ce mécanisme.
- Suivre l'opération dans les tâches Jeego, avec les mêmes verrous que les
  autres mutations. Une perte d'accès temporaire ne vaut pas réussite ; afficher
  le réseau et l'adresse permettant de retrouver l'interface à la reconnexion.

Cette extension ne vaut pas compatibilité générale du plugin Luna en Docker ;
ses autres fonctions matérielles ou de récupération restent à traiter séparément.

### 10.4. Configuration IP de l'hôte — implémentée en 0.6, qualification réelle à compléter

L'exigence `NET-01` s'applique à toutes les box et à tous les hôtes Debian
pris en charge par Jeego, sans restriction au modèle Luna. Elle est implémentée sous les restrictions détaillées dans le [guide réseau](network-0.6.md),
avec qualification réelle à compléter.

- Afficher les interfaces physiques, l'interface actuellement utilisée, les
  adresses, le mode DHCP ou fixe, la passerelle et les DNS. Faire choisir
  explicitement l'interface à modifier.
- Permettre dans le web et la CLI le passage de DHCP à une IPv4 fixe et le
  retour en DHCP. En mode fixe, renseigner adresse IPv4, masque ou préfixe
  CIDR, passerelle et serveurs DNS ; valider syntaxe et cohérence avant toute
  modification.
- Détecter le gestionnaire qui contrôle l'interface : NetworkManager,
  systemd-networkd ou ifupdown. Prévoir un adaptateur par gestionnaire et
  documenter les combinaisons réellement qualifiées. Si la configuration
  est ambiguë ou non prise en charge, la conserver et produire un diagnostic.
  Ne pas installer ou activer un gestionnaire concurrent, ni migrer le
  réseau implicitement.
- Enregistrer les réglages persistants sur l'hôte, dans le format de son
  gestionnaire réseau, pour survivre au reboot, à une recréation du conteneur
  et au reset Jeedom. Cette fonction ne dépend ni de Docker ni de Jeedom.
- Limiter les modifications à l'interface physique sélectionnée et aux routes/DNS
  nécessaires ; préserver les autres interfaces, les réseaux virtuels Docker,
  les profils existants et les réglages IPv6. La sélection d'un réseau Wi-Fi
  est disponible sur tout hôte équipé dans le périmètre `WIFI-01`.
- Présenter le changement et la future URL de Jeego avant application ; signaler
  l'interruption attendue de l'accès à l'adresse actuelle.
- Conserver la configuration précédente et armer un retour automatique avec un
  délai borné avant application. L'utilisateur confirme le nouvel accès depuis
  la nouvelle adresse ; en l'absence de validation ou en cas d'échec, rétablir
  l'ancien réglage, y compris les routes et DNS. Ce mécanisme doit rester
  effectif si le navigateur se ferme ou si Jeego redémarre.
- Utiliser les tâches et verrous communs aux autres mutations, notamment Wi-Fi
  et maintenance hôte. Conserver un résultat explicite à la reconnexion ;
  une coupure HTTP ne doit pas être interprétée comme une réussite.

### 10.5. Récupération des sauvegardes — prévue pour la 0.7

- Lister les sauvegardes locales Jeedom existantes de l'instance gérée, avec nom,
  date et taille ; télécharger l'archive sélectionnée depuis l'interface Jeego.
- Ne pas exiger que l'interface ou le Core Jeedom réponde : la récupération doit
  rester possible si les fichiers locaux sont accessibles, même Jeedom arrêté.
- Indiquer explicitement « aucune sauvegarde disponible » ou la cause d'un accès
  impossible. Cette fonction ne crée pas d'archive et ne restaure pas Jeedom.
- Accéder aux archives en lecture seule, sans modifier ni supprimer les originaux.
  Restreindre les accès au stockage reconnu de l'instance ; refuser les chemins
  arbitraires et les liens permettant de sortir de ce périmètre.
- Coordonner les téléchargements avec les opérations modifiant ou supprimant le
  stockage, notamment le reset ; un transfert interrompu ou incomplet doit être
  signalé comme tel.

### 10.6. Version du Core — prévue pour la 0.7

- Afficher la version du Core réellement présent dans les données Jeedom sur
  l'accueil et dans `jeego status`, séparément du tag/digest de l'image Docker.
- Actualiser cette information après une mise à jour faite depuis Jeedom, même
  si l'image Docker n'a pas changé. Sa lecture ne doit lancer aucune mise à jour.
- Si la version ne peut pas être lue, afficher un état indisponible explicite ;
  ne pas substituer la version du tag Docker à celle du Core installé.

## 11. Architecture et robustesse

- Séparer CLI, service, interface HTTP, tâches, installation Debian, accès Docker
  et supervision pour éviter de dupliquer la logique métier.
- Préférer l'API Docker avec négociation de version ; les commandes système
  nécessaires sont exécutées avec arguments séparés et durées bornées.
- Réserver l'exécution de commandes aux opérations prévues, sans terminal web
  ni transmission arbitraire de commandes depuis le navigateur.
- Enregistrer atomiquement configuration et état ; versionner leur format.
- Empêcher plusieurs instances de Jeego de gérer simultanément les mêmes ressources.
- N'autoriser qu'une opération de mutation à la fois : installation, démarrage,
  arrêt, mise à jour d'image, maintenance hôte, modification réseau/Wi-Fi ou reset ;
  les lectures restent possibles.
- Enregistrer l'identifiant, les paramètres nécessaires, les étapes, les dates,
  le résultat et les erreurs de chaque opération longue.
- À la reprise, confronter l'état enregistré à Docker et au système avant d'agir.
- Ne jamais exécuter deux conteneurs Jeedom sur les mêmes données MariaDB,
  y compris pendant une mise à jour ou une reprise après crash.
- Gérer les erreurs de registre, d'espace disque, d'APT, d'API Docker et d'initialisation
  sans réinitialisation de données et sans indisponibilité volontaire de l'interface.
- Un échec de contrôle ou de lecture n'autorise jamais une suppression.

## 12. API et sécurité

L'interface peut utiliser une API interne sous `/api/v1`. Les routes et réponses
doivent être structurées et permettre l'ajout ultérieur d'une authentification
centralisée. Ce préfixe n'est pas encore un engagement de compatibilité pour
une intégration externe depuis Jeedom.

Prévoir les domaines futurs : statut hôte/Docker/Jeedom, santé, image/digest,
supervision et progression des tâches. Les endpoints exposés à Jeedom et leurs
droits seront définis lors d'une version ultérieure.

La V1 est volontairement **sans authentification**, pour un réseau local maîtrisé.
L'accès à cette interface donne des droits d'administration sur la machine.
L'authentification ne bloque pas la livraison de la V1 et figure dans le planning
ultérieur. Dès la V1 :

- Valider les entrées et protéger les requêtes de modification contre les appels
  provenant d'un autre site ; une simple politique CORS ne suffit pas.
- Garder la possibilité de restreindre l'adresse d'écoute et de filtrer l'accès
  au niveau de l'hôte ; ne pas ouvrir automatiquement de port sur le routeur.
- N'autoriser aucun changement d'état via un simple lien HTTP GET.
- Masquer les secrets dans l'interface, les erreurs et les journaux.
- Préparer un point de contrôle des droits commun aux routes pour les versions futures.

Ces protections ne constituent pas une authentification des utilisateurs du LAN.
La V1 n'est pas destinée à une exposition directe sur Internet.

## 13. Critères de recette

Les scénarios destructifs sont réalisés sur des machines et données de test.

| Test | Résultat attendu |
| --- | --- |
| REC-01 — Plateformes | Binaire et installation validés sur les six combinaisons Debian/architecture, avec version Docker consignée. |
| REC-02 — Service seul | Le service et le web démarrent sans Docker ; la copie d'origine du binaire peut être déplacée. |
| REC-03 — Installation complète | Sur un hôte vierge, une commande aboutit à un Jeedom sain et persistant. |
| REC-04 — Réexécution | Relancer l'installation préserve données/configuration et ne crée aucun doublon. |
| REC-05 — Reboot/crash Jeego | Jeego revient après reboot ou arrêt brutal ; un blocage est détecté par watchdog. |
| REC-06 — Docker indisponible | L'interface reste accessible et distingue moteur arrêté, absent ou incompatible. |
| REC-07 — Supervision | Une panne confirmée est récupérée en auto ; un arrêt volontaire et les modes manuel/maintenance sont respectés, y compris au reboot. |
| REC-08 — Santé | Démarrage lent et échec isolé de contrôle ne créent pas de boucle de redémarrage. |
| REC-09 — USB/réseau | Accès matériel, chemins stables et branchement à chaud vérifiés ; découverte réseau et Bluetooth documentés selon le matériel testé. |
| REC-10 — Digests | Détection correcte pour même digest, nouveau digest et image multiarchitecture ; indisponibilité du registre distincte de « à jour ». |
| REC-11 — Image | Remplacement et recréation forcée préservent fichiers HTML, SQL et configuration ; aucune mise à jour du Core n'est exécutée. |
| REC-12 — Échec de mise à jour | Échec du téléchargement sans arrêt de l'instance ; échec d'initialisation diagnostiqué sans destruction ni downgrade automatique de SQL. |
| REC-13 — Reset | Confirmation obligatoire ; nouvelle installation vierge avec même digest, image locale utilisable hors ligne, Jeego/Docker/configuration conservés. |
| REC-14 — Périmètre du reset | Données étrangères, volumes partagés et chemins non reconnus ne sont jamais supprimés. |
| REC-15 — Interruption | Fermeture du navigateur et redémarrage de Jeego pendant une tâche : résultat retrouvé ou reprise maîtrisée, sans double écriture SQL. |
| REC-16 — Concurrence | Double clic, deux navigateurs ou CLI concurrente ne déclenchent pas deux mutations incompatibles. |
| REC-17 — Hôte | Mise à jour dans la distribution actuelle, verrou APT respecté, besoin de reboot affiché et absence de migration majeure implicite. |
| REC-18 — Erreurs et exposition | Port occupé, configuration invalide, disque plein et requête web externe produisent des erreurs maîtrisées, sans suppression de données ni fuite de secrets. |
| REC-19 — Détection Wi-Fi | Le Wi-Fi Jeego est disponible selon les interfaces présentes, sur Luna comme sur les autres hôtes ; sans interface Wi-Fi ou sans gestionnaire compatible, aucun changement n’est exécuté. Les radios partagées sont identifiées lorsqu’elles sont exposées par le pilote. |
| REC-20 — Wi-Fi autonome | Sur un hôte Wi-Fi réel, scan, connexion/changement de réseau et connexion/déconnexion fonctionnent depuis le web et la CLI avec Docker/Jeedom arrêtés ; reconnexion après reboot, profils et Ethernet préservés, aucun secret exposé. |
| REC-21 — Échec Wi-Fi | Mauvais mot de passe, réseau absent, perte d'accès, fermeture du navigateur et redémarrage de Jeego pendant la validation aboutissent à un état explicite et au retour à la configuration précédente en l'absence de validation. |
| REC-22 — Configuration IP | Sur Luna et hôtes non Luna, web/CLI permettent DHCP → IPv4 fixe → DHCP avec masque, passerelle et DNS ; validation par gestionnaire réseau annoncé compatible, persistance après reboot, fonctionnement sans Docker/Jeedom et préservation des autres interfaces, des réseaux Docker et d'IPv6. |
| REC-23 — Échec de changement IP | Paramètres invalides refusés avant application ; nouvelle URL affichée ; absence de confirmation, perte d'accès, fermeture du navigateur ou redémarrage de Jeego déclenchent le retour à l'ancienne configuration réseau, routes et DNS compris. |
| REC-24 — Récupération des sauvegardes | En 0.7, les archives locales existantes sont listées et téléchargeables sans modification des originaux, y compris Jeedom arrêté si les données sont accessibles ; absence, erreur de lecture, chemin étranger et reset concurrent sont gérés explicitement. |
| REC-25 — Version du Core | En 0.7, la version réellement installée est affichée sur l'accueil et dans le statut, y compris après une mise à jour du Core indépendante de l'image ; une lecture impossible n'est pas remplacée par le tag Docker. |

La vérification des dépendances de plugins et de leur réinstallation ne fait
pas partie de cette recette. La qualification de l'image Jeedom elle-même reste
une responsabilité de son propre processus de construction/publication.

## 14. Sources techniques de référence

Sources vérifiées le 22 octobre 2026 ; les versions effectivement qualifiées
doivent être consignées lors du développement.

- [Installation Docker sur Debian](https://docs.docker.com/engine/install/debian/).
- [Cycle de vie Debian 11](https://www.debian.org/releases/bullseye/).
- [Redémarrage des conteneurs Docker](https://docs.docker.com/engine/containers/start-containers-automatically/).
- [Réseau host Docker](https://docs.docker.com/engine/network/drivers/host/).
- [Digests et images multiplateformes](https://docs.docker.com/dhi/explore/security-concepts/digests/).
- [Services systemd et watchdog](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html).
- [NetworkManager et son API D-Bus](https://networkmanager.dev/docs/api/latest/NetworkManager.html).
- [Commandes nmcli](https://networkmanager.dev/docs/api/latest/nmcli.html).
