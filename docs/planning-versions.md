# Jeego — Planning des versions

Version du document : **2.2** — 22 octobre 2026.

Le [cahier des charges](cahier-des-charges.md) définit le périmètre fonctionnel.
Ce planning organise sa réalisation en versions successives et testables.
Le socle du jalon `0.1.0` est implémenté ; sa qualification sur hôtes réels reste
à terminer. Le complément `0.1.1` ajoute la distribution et la mise à jour de
Jeego ; `0.1.2` ajoute le parcours web. La `0.2.0` est publiée sur le canal
normal pour permettre les essais de mise à jour ; sa qualification ARM64 et
matérielle reste partielle. La 0.3 implémente la supervision et le pilotage ; sa qualification sur hôtes
réels reste à compléter. La 0.4 implémente la maintenance de l’image et de l’hôte ;
sa qualification réelle reste à compléter. La 0.5 implémente le reset confirmé et sa
reprise ; sa qualification matérielle reste à compléter. La qualification des fonctions suivantes est précisée ci-dessous.
La 0.6 implémente la configuration IPv4 et le Wi-Fi de l’hôte avec retour automatique.
Les adaptateurs ont des restrictions documentées ; leur qualification réelle et
la stabilisation de l’ensemble restent à compléter.
La 0.7 implémente le téléchargement des sauvegardes Jeedom locales existantes
et l’affichage de la version du Core réellement installé.

## 1. Ordre de livraison

Le calendrier est exprimé en jalons de livraison. Les dates seront renseignées
à partir du démarrage effectif du développement et des résultats de qualification,
notamment pour Debian 11 et arm64.

| Ordre | Version | Objectif principal | Dépendance | Statut |
| --- | --- | --- | --- | --- |
| 1 | `0.1.0` | Binaire, service, configuration et interface autonome. | Aucune. | Implémenté — qualification sur hôtes réels à compléter |
| 1 bis | `0.1.1` | Releases GitHub et commande de mise à jour de Jeego. | `0.1.0`. | Implémenté — publication conditionnée à la CI |
| 1 ter | `0.1.2` | Mise à jour depuis le web, suivi et reconnexion. | `0.1.1`. | Implémenté — publication conditionnée à la CI |
| 2 | `0.2.0` | Installation Docker et premier Jeedom avec `install full`. | `0.1.0` et image disponible pour les plateformes ciblées. | Publiée sur le canal normal — image ARM64 et qualification matérielle en attente |
| 3 | `0.3.0` | Supervision, modes et récupération après panne. | `0.2.0`. | Implémenté — tests code/web, qualification réelle et mesures à compléter |
| 4 | `0.4.0` | Mises à jour de l'image et des paquets de l'hôte. | `0.3.0`. | Implémenté — tests code/web, qualification réelle à compléter |
| 5 | `0.5.0` | Reset Jeedom, protections et reprise après interruption. | `0.4.0`. | Implémenté — tests code/web, qualification matérielle à compléter |
| 6 | `0.6.0` | IP fixe/DHCP, Wi-Fi de l’hôte, qualification et stabilisation. | `0.5.0`. | Implémenté — qualification réelle réseau et Wi-Fi à compléter |
| 7 | `0.7.0` | Récupération des sauvegardes Jeedom existantes et affichage de la version du Core. | `0.6.0`. | Implémenté — tests fichiers/HTTP/web, qualification matérielle à compléter |
| 8 | `0.8.0` | Commandes d’arrêt/redémarrage et gestion NTP/fuseau dans Hôte ; services et API locale Jeedom. | `0.7.0`. | Implémenté — tests Go et web, qualification matérielle à compléter |
| 9 | `1.0.0-rc.N` | Candidat stable et validation finale. | `0.8.0` et recette bêta complète. | À faire |
| 9 | `1.0.0` | Première version stable du périmètre défini. | Candidat validé. | À faire |

Sur demande du 22 octobre, le socle de l'API locale pour Jeedom est anticipé :
clé par installation, listener loopback, catalogue des services et tâches.
Voir le [contrat API](api.md). L'authentification de l'interface web reste postérieure à la V1.
La V1 stable conserve donc le cadre d'usage local maîtrisé et sans exposition
Internet défini dans le cahier des charges.

## 2. Contenu et validation par jalon

### 0.1.0 — Socle Go et gestionnaire autonome

Implémentation initiale : **22 octobre 2026**. Binaires et contrôles automatisés
dans GitHub Actions ; détails et limites dans le [guide d'installation](installation.md).
La validation reboot sur hôtes Debian réels n'est pas encore consignée.

**Livrables**

- Structure du projet Go et séparation service/CLI/HTTP/configuration/tâches.
- Binaires Linux amd64 et arm64, interface web embarquée, aide et version.
- Commandes `jeego install service` et `jeego run`.
- Installation dans les chemins fixes, configuration persistante et journaux.
- Service systemd, démarrage au boot, relance et watchdog.
- Page d'état sur le port 81 configurable, disponible sans Docker.
- Socle de tâches durables et de verrouillage commun à la CLI et au web.
- Structure HTTP préparée pour une API interne versionnée et une future sécurité.

**Validation de sortie**

Le service démarre après reboot, revient après crash et détecte un blocage.
La page reste disponible sans Docker. Déplacer la copie initiale du binaire
ne casse pas le service. Un conflit de port est diagnostiqué et la configuration
est enregistrée sans corruption. Contrôles initiaux sur chaque Debian cible.

Exigences principales : `PLAT-01`, `INST-01`, `WEB-01`, socle `JOB-01`, `API-01`
et `SEC-01`. Recette principale : `REC-02`, `REC-05`, partie de `REC-18`.

### 0.1.1 — Distribution et mise à jour de Jeego

- Binaires amd64/arm64 et `SHA256SUMS` publiés dans GitHub Releases après CI.
- Numéro de version piloté par `VERSION` ; une version publiée n'est pas écrasée.
- `jeego update` et `jeego update --check`, dépôt privé avec token de lecture,
  dépôt public sans token, sélection de la dernière release normale.
- Téléchargement contrôlé, SHA-256, architecture ELF, version du binaire,
  remplacement atomique et sauvegarde du précédent.
- Redémarrage contrôlé, conservation d'un arrêt volontaire, vérification de la
  version réellement servie et restauration en cas d'échec du nouveau service.
- Tests de concurrence, erreurs de téléchargement, intégrité, architecture,
  token/redirections et essais sur les six conteneurs Debian/systemd.

### 0.1.2 — Mise à jour depuis le web

- Vérification explicite et bouton d’installation de la dernière release normale.
- Progression persistante, erreurs visibles et protection contre les doubles lancements.
- Processus systemd indépendant pour survivre au redémarrage du gestionnaire et
  permettre son retour arrière ; reconnexion et rechargement de la page.
- Token du dépôt privé lu dans le fichier protégé de l’hôte, sans saisie dans le web.
- Tests Chromium et parcours web avec service actif et rollback sur les six
  conteneurs Debian/systemd ; bootstrap depuis 0.1.1 par `sudo jeego update`.

### 0.2.0 — Installation complète et déploiement

Développement commencé le **22 octobre 2026**, première préversion
`0.2.0-beta.1`, puis release normale `0.2.0` pour tester la mise à jour du
gestionnaire. CLI/web, préparation Docker, déploiement épinglé et reprise sont
implémentés ; voir le [guide 0.2](installation-0.2.md). La publication sur le
canal normal ne vaut pas qualification complète : l'image ARM64, le matériel
et les hôtes réels restent à qualifier.

**Livrables**

- Détection des prérequis et du moteur Docker existant.
- Procédure d'installation Docker adaptée à Debian 11, 12 et 13.
- Choix documenté des versions Docker validées et de la référence d'image officielle.
- Vérification des manifestes amd64/arm64 de l'image avant installation.
- Commande `jeego install full` et parcours équivalent dans l'interface.
- Volumes HTML/SQL, identité des ressources et refus d'adopter une ressource étrangère.
- Réseau host, privilèges, accès USB, fuseau, arrêt propre et logs bornés.
- Démarrage de Jeedom, attente de la santé et conservation du digest déployé.
- Reprise d'installation après interruption et réexécution sans doublons.

**Validation de sortie**

Un hôte vierge aboutit à un Jeedom sain. Une réexécution conserve ses données.
Un Docker existant compatible est réutilisé ; un moteur incompatible est signalé.
Le déploiement et les accès matériels sont vérifiés avec l'image retenue.
La voie de compatibilité Debian 11 et ses limites sont consignées.

Exigences principales : `INST-02`, `INST-03`, `DOCK-01`, `DATA-01`, `JOB-01`.
Recette principale : `REC-01`, `REC-03`, `REC-04`, `REC-06`, `REC-09`.

### 0.3.0 — Supervision et exploitation quotidienne

Implémentation le **22 octobre 2026**. Voir le [guide de supervision](supervision-0.3.md)
pour les commandes et seuils initiaux. Les mesures de démarrage et essais de reboot
sur hôtes réels restent à consigner ; ils ne sont pas remplacés par les tests simulés.

**Livrables**

- États détaillés du moteur, du conteneur et de la santé Jeedom.
- Modes auto, manuel et maintenance, enregistrés sur disque.
- Démarrage, arrêt, redémarrage et état souhaité cohérents dans la CLI et le web.
- Coordination des politiques Docker avec le mode choisi.
- Période de grâce, confirmation de panne, espacement et limitation des tentatives.
- Diagnostics consultables et action de nouvelle tentative.
- Temporisations et seuils documentés à partir des mesures de démarrage.

**Validation de sortie**

Une panne confirmée est récupérée en auto. Un Jeedom volontairement arrêté,
en manuel ou en maintenance reste dans cet état après reboot. Un démarrage lent,
un échec HTTP isolé ou une perte temporaire du moteur ne créent pas de boucle
agressive. Jeego reste accessible pendant ces incidents.

Exigence principale : `SUP-01`. Recette principale : `REC-06`, `REC-07`, `REC-08`.

### 0.4.0 — Maintenance de l'environnement système

Implémentation le **22 octobre 2026**. Voir le [guide de maintenance](maintenance-0.4.md).
Les tests automatisés couvrent les manifestes multiarchitecture, les protections
des volumes, les interruptions, APT et les parcours web. La qualification réelle
de MariaDB, des arrêts Docker et d’APT sur les six plateformes reste à consigner.

**Livrables**

- Recherche de mise à jour par digest distant adapté à la plateforme.
- Affichage distinct « à jour », « mise à jour disponible » et « contrôle impossible ».
- Téléchargement préalable, digest épinglé, arrêt propre et recréation contrôlée.
- Recréation forcée avec le même digest et réutilisation des volumes existants.
- Suivi de tâche, historique et diagnostics en cas d'échec.
- Rappel de sauvegarde et limites du retour arrière SQL clairement documentées.
- Mise à jour séparée des paquets de l'hôte, gestion des verrous et besoin de reboot.

**Validation de sortie**

La détection fonctionne pour une image multiarchitecture et n'est pas confondue
avec le cache local. Un téléchargement raté laisse l'instance active. Une recréation
conserve HTML, SQL et configuration sans lancer la mise à jour du Core ni gérer
les dépendances des plugins. Un échec après démarrage de la nouvelle image ne
déclenche pas de downgrade automatique de MariaDB. Les mises à jour de l'hôte
restent dans la distribution courante.

Exigences principales : `IMG-01`, `IMG-02`, `HOST-01`, `DATA-01`, `JOB-01`.
Recette principale : `REC-10`, `REC-11`, `REC-12`, `REC-17`.

Le correctif **0.4.1** sépare le démarrage après reboot de l’hôte des récupérations
après panne : une reprise unique par démarrage Linux, sans consommation du budget,
avec préservation des modes, de l’arrêt volontaire et des suspensions existantes.

### 0.5.0 — Réinitialisation et reprise des opérations

Implémentation le **22 octobre 2026**. Voir le [guide de réinitialisation](reset-0.5.md).
Tests automatisés des confirmations, identités, volumes partagés, modes, verrous
et interruptions après mutations Docker, avec parcours web ordinateur/mobile.
La qualification réelle après coupure électrique, notamment sur Luna, reste à faire.

**Livrables**

- Bouton Réinitialiser Jeedom et commande `jeego reset`.
- Présentation des pertes et confirmation explicite avant suppression.
- Contrôle de l'image locale et du digest actif avant destruction des volumes.
- Réinitialisation des seules ressources reconnues, nouvelle installation avec même digest.
- Conservation du gestionnaire, de Docker, de la configuration et du mode précédent.
- Reprise d'un reset confirmé après interruption.
- Validation renforcée des verrous et des reprises pour l'ensemble des mutations.

**Validation de sortie**

Le reset crée un Jeedom vierge, sans changer d'image, et fonctionne hors ligne
si l'image est disponible. Les données étrangères ou partagées sont préservées.
Fermer le navigateur n'interrompt pas la tâche. Après crash ou reboot, aucune
ressource n'est supprimée sans intention confirmée enregistrée, et aucun couple
de conteneurs n'écrit simultanément dans le même stockage MariaDB.

Exigences principales : `RESET-01`, `JOB-01`, `DATA-01`.
Recette principale : `REC-13`, `REC-14`, `REC-15`, `REC-16`.

### 0.6.0 — Configuration IP, Wi-Fi de l’hôte et stabilisation

Implémentation le **22 octobre 2026**, publiée sur le canal normal après CI.
Voir le [guide réseau](network-0.6.md) pour les restrictions des adaptateurs et
les tests automatisés. La recette réelle ci-dessous reste à réaliser.

**Configuration IP sur les box prises en charge — implémentée sous restrictions**

- Panneau Réseau dans Jeego, disponible sur tous les hôtes Debian pris en charge,
  avec affichage des interfaces, du mode DHCP/fixe, des adresses, de la passerelle
  et des DNS ; sous-partie Wi-Fi disponible sur les hôtes équipés.
- Choix de l'interface physique et passage DHCP ↔ IPv4 fixe dans le web et la CLI :
  adresse IP, masque ou préfixe CIDR, passerelle et serveurs DNS.
- Validation des paramètres avant application, affichage de la nouvelle adresse
  d'accès à Jeego et confirmation depuis cette adresse.
- Détection du gestionnaire réseau actif et adaptation à NetworkManager,
  systemd-networkd ou ifupdown, sans migration implicite de gestionnaire ni
  modification des interfaces virtuelles Docker ou des autres interfaces.
- Configuration persistante sur l'hôte après reboot, reset Jeedom ou recréation
  du conteneur, avec conservation des réglages IPv6 existants.
- Application indépendante du navigateur et de Docker/Jeedom, sauvegarde de
  l'ancienne configuration et retour automatique en cas d'échec ou d'absence
  de confirmation avant expiration du délai, y compris après redémarrage de Jeego.
- Diagnostic clair et absence de modification si l'interface ou son gestionnaire
  est ambigu ou non pris en charge ; aucune écriture générique dans les fichiers
  réseau sans identification du gestionnaire qui les utilise.

Périmètre détaillé : exigence `NET-01` du [cahier des charges](cahier-des-charges.md).

**Gestion du Wi-Fi sur les hôtes équipés — implémentée, qualification matérielle à faire**

- Depuis 0.6.1, détection des interfaces Wi-Fi sur tous les hôtes, sans contrôle
  de modèle Luna ; affichage de la radio partagée par plusieurs interfaces.
- Pilotage de NetworkManager directement sur l'hôte par Jeego, indépendant
  de Docker, de Jeedom et du plugin Luna ; aucun second gestionnaire réseau
  dans le conteneur.
- Affichage de l'interface Wi-Fi, de l'état, du SSID connecté, du signal et de
  l'adresse IP ; recherche des réseaux à portée.
- Connexion à un réseau existant, saisie masquée du mot de passe, changement de
  réseau et connexion/déconnexion de l'interface Wi-Fi depuis le web et la CLI.
- Profils conservés par NetworkManager sur l'hôte, reconnexion après reboot
  et préservation de la liaison Ethernet et des profils réseau existants.
- Vérification de NetworkManager et de l'interface Wi-Fi ; diagnostic explicite
  si un prérequis manque, sans reconfigurer automatiquement tout le réseau.
- Modification suivie indépendamment de la page, confirmation de l'accès après
  application et retour automatique à la configuration précédente à expiration
  du délai de validation ou en cas d'échec.
- Secrets exclus des journaux, de l'historique des tâches et des réponses de
  lecture ; mutations coordonnées avec les autres opérations Jeego.

Périmètre détaillé : exigence `WIFI-01` du [cahier des charges](cahier-des-charges.md).

**Qualification et stabilisation**

- Matrice de recette remplie sur Debian 11/12/13 et amd64/arm64.
- Versions Docker, référence d'image et matériels réellement testés consignés.
- Scénarios panne réseau, registre indisponible, disque plein, APT occupé,
  port occupé, configuration invalide et interruptions d'opérations.
- Vérifications des protections de requêtes web et de l'absence de fuite de secrets.
- Vérifications de l'interface sur ordinateur et mobile.
- Documentation d'installation, d'exploitation, de maintenance et de reset.
- Distribution des binaires de test avec sommes de contrôle.

**Validation de sortie**

Sur toutes les box prises en charge, les parcours DHCP → IP fixe → DHCP sont
vérifiés en web et CLI pour chaque gestionnaire réseau annoncé compatible.
L'adresse, le masque, la passerelle et les DNS persistent après reboot. Une
configuration invalide est refusée avant application ; une perte d'accès ou une
absence de confirmation rétablit la configuration précédente. Jeego affiche la
nouvelle URL et reste utilisable sans Docker/Jeedom. Les interfaces Docker, les
autres interfaces physiques et les réglages IPv6 existants sont préservés.

Sur une Luna réelle, le scan, la connexion, le changement de réseau, la
connexion/déconnexion et la persistance après reboot sont vérifiés, y compris
Docker et Jeedom arrêtés. Un mauvais mot de passe, un réseau absent et la perte
d'accès pendant une modification aboutissent à une erreur explicite et au retour
à la configuration précédente. La fermeture du navigateur ou un redémarrage de
Jeego ne laisse pas une modification non validée appliquée définitivement.
Sur les autres hôtes équipés de Wi-Fi et de NetworkManager, les mêmes fonctions
sont proposées. Sur un hôte sans Wi-Fi, la configuration IP des interfaces réseau
prises en charge reste disponible.

Tous les critères de recette applicables passent. Chaque limite matérielle ou
restriction de plateforme est documentée ; aucune combinaison non testée n'est
présentée comme qualifiée. Aucun défaut bloquant connu de perte de données,
reprise, supervision ou suppression de ressources étrangères ne reste ouvert.

Exigences ajoutées : `NET-01` et `WIFI-01`. Recette : `REC-01` à `REC-23`, dans
le périmètre du cahier des charges. La qualification Wi-Fi nécessite des hôtes
réels, dont une Luna ; les tests simulés ne suffisent pas. Les changements d'adresse IP et leur
retour arrière nécessitent des essais réels par gestionnaire réseau pris en charge.

### 0.7.0 — Sauvegardes Jeedom et version du Core

**Livrables — implémentés le 22 octobre 2026**

Voir le [guide sauvegardes et Core](backups-0.7.md). Tests sur fichiers réels,
HTTP, concurrence et Chromium ordinateur/mobile ; qualification Luna à compléter.

- Lister dans Jeego les sauvegardes locales Jeedom déjà présentes, avec leur nom,
  leur date et leur taille, et permettre de télécharger l'archive choisie.
- Afficher clairement l'absence de sauvegarde ou l'impossibilité d'accéder aux
  fichiers, sans créer de sauvegarde ni lancer de restauration implicitement.
- Permettre la récupération sans exiger que Jeedom ou son interface fonctionne,
  sous réserve que les données locales de l'instance soient accessibles.
- Limiter la lecture aux archives de l'instance gérée ; refuser les chemins ou
  liens sortant du stockage reconnu et coordonner les lectures avec le reset.
- Afficher sur l'accueil la version du Core réellement installé, distincte du
  tag et du digest Docker, et la rendre disponible dans `jeego status`.
- Lire la version en observation seule ; afficher « indisponible » si elle ne
  peut pas être déterminée, sans la déduire du tag de l'image.

**Validation de sortie**

Une sauvegarde existante se télécharge sans modifier ni supprimer son original,
y compris lorsque Jeedom est arrêté ou ne répond plus et que son stockage reste
accessible. L'absence d'archive, un fichier inaccessible et un chemin étranger
produisent un résultat explicite. Un reset concurrent ne conduit pas à servir
une archive tronquée comme un téléchargement réussi. La version affichée suit
celle du Core installé, y compris après une mise à jour faite dans Jeedom sans
changement d'image Docker.

Ce jalon ne crée pas de système de sauvegarde et n'ajoute ni restauration ni mise
à jour du Core. Exigences : `BACKUP-01` et `CORE-01`. Recette : `REC-24`, `REC-25`.

### 1.0.0-rc.N puis 1.0.0 — Première stable

- Geler le périmètre fonctionnel et corriger les anomalies de la bêta.
- Valider un candidat sur une installation complète et sur une mise à niveau
  depuis la dernière bêta, avec configuration et données conservées.
- Publier les notes de version, les binaires et leurs sommes de contrôle.
- Documenter les versions qualifiées et les limites connues, notamment Debian 11,
  l'absence d'authentification et le périmètre des mises à jour.

La stable `1.0.0` est publiée après validation du candidat. Elle n'ajoute pas de
mise à jour du Core, de gestion des dépendances de plugins ou de nouveau système
d'exploitation au périmètre.

## 3. Évolutions après la V1

| Cible indicative | Évolution | Condition |
| --- | --- | --- |
| `1.0.x` | Corrections, robustesse et compatibilité dans la matrice annoncée. | Préserver données, configuration et contrats existants. |
| `1.1.0` | Couche de sécurité : initialisation de l'accès, authentification, sessions et protection des opérations sensibles. | Concevoir l'accès web et les futurs droits API ; qualifier avant tout élargissement d'exposition. |
| `1.2.0` | Extensions de l'API Jeedom au-delà du socle local déjà implémenté : nouveaux droits et opérations. | S'appuyer sur l'authentification et préciser les droits d'accès. |
| À planifier | Outils de diagnostic supplémentaires. | Définir le besoin après retour d'exploitation de la V1. |

Les mises à jour du Core et la gestion des dépendances de plugins restent
hors périmètre. Windows et macOS restent exclus. Toute extension nécessite une
décision explicite et une mise à jour du cahier des charges.

## 4. Règles de livraison

- Chaque jalon doit être utilisable et vérifiable sur son périmètre ; les versions
  `0.x` restent des versions de développement.
- Une fonctionnalité n'est terminée que si son comportement d'échec et son impact
  sur les données sont vérifiés, en plus du cas nominal.
- Les changements d'état sur disque doivent préserver les configurations des
  versions précédentes ou fournir une migration documentée et testée.
- Une version ne peut pas élargir discrètement le périmètre : aucune mise à jour
  du Core, intervention sur les dépendances de plugins ou migration majeure de l'hôte.
- Les dates et l'état des jalons sont mis à jour à mesure des livraisons effectives.
- Le développement de chaque version, la création de tags et la publication de
  binaires constituent des travaux distincts de cette rédaction documentaire.
