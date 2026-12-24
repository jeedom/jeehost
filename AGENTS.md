# Guide de développement de Jeehost

Ce fichier s’applique à l’ensemble du dépôt. Le mettre à jour lorsqu’un fichier
important change de place ou de responsabilité. Tous les chemins de code indiqués
ci-dessous sont relatifs à la racine du dépôt.

## Projet et architecture

Jeehost est le gestionnaire **de l’hôte Debian** qui installe et pilote Jeedom sous
Docker, ses services associés et la configuration de la box. Ce dépôt contient
un exécutable Go avec son interface Vue 3 en TypeScript compilée par Vite et embarquée. Les
sources sont dans `frontend/`, les ressources distribuées dans `internal/web/static/`.
La version de Go requise figure dans `go.mod` ; le build web utilise Node 24 et `npm ci`.
Les cibles actuelles sont Debian 11/12/13 avec systemd, Linux amd64 et arm64.

Le code de Jeedom, de son image Core et du plugin MQTT2 appartient à d’autres
dépôts. Les Dockerfile de `.github/tests/` sont des fixtures de tests.

- `cmd/jeehost` lance la CLI ; `internal/app` assemble le service et ses contrôleurs.
- `internal/web` expose l’interface humaine ; `internal/integration` expose l’API machine.
- Les opérations Jeedom/services sont dans `internal/deploy`. Les commandes hôte
  et réseau sont dans `internal/host`, `internal/provision` et `internal/network`.
- `internal/tasks`, `internal/lock` et `internal/atomicfile` fournissent le suivi,
  l’exclusion entre processus et la persistance utilisés par ces opérations.

## Points d’entrée, configuration et service

| Fichier | Rôle |
| --- | --- |
| `cmd/jeehost/main.go` | Entrée du binaire, gestion des signaux et transmission à la CLI. |
| `internal/cli/cli.go` | Dispatch des commandes, aide, installation, lancement du service, état, contrôles et mise à jour de Jeehost. |
| `internal/cli/maintenance.go` | Commandes de maintenance de l’image Jeedom et des paquets hôte. |
| `internal/cli/network.go` | Commandes IP et Wi-Fi, confirmation ou annulation d’un changement réseau. |
| `internal/cli/reset.go` | Réinitialisation de Jeedom et reprise d’un reset. |
| `internal/cli/api.go` | Activation de l’API dans une installation existante et rotation manuelle de clé. |
| `internal/app/services.go` | Conservation du dernier relevé pendant une opération sur le service concerné ; les erreurs Docker réelles remplacent normalement le cache. |
| `internal/app/observation.go` | Activité web partagée et cadence de collecte : cinq minutes au repos, cadence normale avec un navigateur ; supervision et retour réseau indépendants. |
| `internal/app/network_logs.go` | Journalisation structurée des tâches réseau/4G et Jeedom, sans leurs entrées privées ; les jalons et résultats sont persistés avant notification. |
| `internal/app/app.go` | Assemblage des contrôleurs, serveurs HTTP et socket locale ; observation périodique, reprises au démarrage et arrêt du service. |
| `internal/config/config.go` | Configuration, valeurs par défaut, validation, dernière configuration valide et ouverture de l’écoute web. |
| `internal/service/install_linux.go` | Installation du binaire, de la configuration et de l’unité systemd ; `RestartTimeout` dépasse `TimeoutStartSec` (test de cohérence avec l’unité). |
| `internal/service/jeehost.service` | Unité systemd embarquée : utilisateur, répertoires, redémarrage et watchdog. |
| `internal/service/control_linux.go` | Client HTTP commun du socket root `control.sock` (CLI, bouton Luna, worker de mise à jour). |
| `internal/service/notify_linux.go` | Notifications systemd et cycle de vie : le watchdog dépend de l’observation et d’un véritable contrôle HTTP. |
| `internal/buildinfo/buildinfo.go` | Métadonnées version/commit/date injectées à la compilation par le script de build. |

## Jeedom, Docker et services associés

`internal/deploy/` porte les règles métier. `internal/docker/` est le client du
moteur Docker et des registres ; éviter d’y placer des décisions propres à Jeedom.

| Fichier | Rôle |
| --- | --- |
| `internal/deploy/state.go` | Réglages Jeedom, noms des ressources, structures et validation des états, identités et labels de propriété. |
| `internal/deploy/manager.go` | Installation Jeedom sur un moteur Docker déjà accessible, création des volumes et du conteneur, spécification Docker et vérification de l’installation. Définit l’interface `Engine` injectable dans les tests. |
| `internal/deploy/legacy_image.go` | Lecture des identités de déploiements historiques uniquement ; aucune déclaration locale utilisée pour une nouvelle installation. |
| `internal/deploy/docker.go` | Installation/réparation explicite du seul moteur Docker via le provisionneur existant ; aucun état, volume ou conteneur Jeedom créé. |
| `internal/deploy/observe.go` | Rapport d’installation, état du conteneur, ressources, version du Core et lecture des identifiants de registre. |
| `internal/deploy/control.go` | Démarrer, arrêter, redémarrer, réessayer et changer le mode ; intention persistée, politique Docker, contrôle du stockage et attente de santé. |
| `internal/deploy/supervise.go` | Décision de récupération automatique et tentatives bornées, confirmation des pannes, délais et suspension. La grâce protège uniquement un conteneur encore en cours d’exécution, jamais une sortie déjà constatée. |
| `internal/deploy/boot_linux.go` | Détection d’un nouveau démarrage Linux et reprise distincte d’une récupération après panne. |
| `internal/deploy/version.go` | Sélection d’un tag ou digest dans le dépôt configuré ; première installation et remplacement. |
| `internal/deploy/storage.go` | Mesure Docker images/volumes, estimation minimale hors couches partagées, gain mesuré après nettoyage, protection des images actives et plans persistés, aperçu révisé et nettoyage confirmé sans volumes. |
| `internal/deploy/image_history.go` | Deux images précédentes par conteneur, validation, retour par digest exact et protection contre le nettoyage ; historique conservé dans les états Jeedom et services. |
| `internal/deploy/image.go` | Vérification et remplacement de l’image, recréation forcée, plan de remplacement persistant et reprise. |
| `internal/deploy/image_updates.go`, `image_update_targets.go` | Contrôle global périodique des images, politiques par service/Jeedom, ancienneté observée des manifestes de plateforme, planification locale et sélection exacte des digests automatiques. |
| `internal/deploy/image_transition.go` | Trois modes de changement d’image, sauvegarde/restauration PHP, copie privée temporaire hors volumes, validation gzip/tar et phases de réinitialisation liées au plan image. |
| `internal/deploy/host.go` | Maintenance APT orchestrée avec l’état de Jeedom et restitution de son mode après intervention. |
| `internal/deploy/rescue.go`, `repair.go`, `rescue_archive.go`, `rescue/`, `internal/web/rescue.go` | Diagnostic Jeedom, actions de secours et retour arrière. Conserver les sondes PHP hors du démarrage du Core, les actions prédéfinies et le rapport sans sortie brute. |
| `internal/deploy/reset.go` | Reset destructif HTML/SQL, validation de l’identité des volumes, étapes persistées et reprise, sans contrôle des autres consommateurs. |
| `internal/deploy/local_linux.go` | Lecture de la version du Core et accès aux sauvegardes locales dans le volume reconnu ; ouverture confinée et vérification de révision. |
| `internal/deploy/accounts.go` | Liste des comptes à la demande et génération de mots de passe via `jeecli.php` dans le conteneur reconnu ; tâches sans secret et contrôle de l’identité de l’installation. |
| `internal/deploy/disk.go` | Mesure des volumes persistants via Docker en arrière-plan chaque minute avec un navigateur, cinq minutes au repos ; validité liée à la cadence du relevé, contrôle des labels pour les volumes gérés et mesure des volumes Docker montés par les conteneurs externes, hors montages hôte. |
| `internal/deploy/services.go` | Catalogue commun UI/API, validation des requêtes et conservation des descriptions installées. |
| `internal/deploy/service_catalog.go`, `internal/deploy/services/*.json` | Format JSON strict, catalogue machine Redis/ZeroTier/Cloudflared/VS Code et extensions locales, paramètres typés/secrets, interfaces web, ports et génération des spécifications Docker. |
| `internal/deploy/service_catalog_builtin.go` | Décodage/validation unique des seuls JSON embarqués et copies profondes indépendantes pour chaque appelant ; aucune mémorisation des fichiers locaux. |
| `internal/deploy/service_registration.go` | Déclarations transmises par Jeedom pour ses plugins et le client FRP, validation des montages et droits, persistance privée et protection de la propriété d’un service. |
| `internal/deploy/service_runtime.go` | Cycle de vie générique multi-conteneur : plans persistés, réseau privé, volumes, contrôle des ports, reprise, observation et journaux par conteneur. |
| `internal/deploy/service_ports.go` | Correspondances éditables par conteneur, validation et résolution des ports, accès locaux réservés par la description. |
| `internal/deploy/external.go` | Découverte des conteneurs existants, regroupement Compose, révisions, actions web, recréation via les fichiers Compose et journaux bornés. |
| `internal/deploy/external_recreate.go` | Remplacement des conteneurs indépendants, plan privé, reprise et restauration de l’ancien conteneur en cas d’échec. |
| `internal/deploy/api.go` | Vérification de la clé au démarrage Linux courant ; création du conteneur Jeedom avec `JEEHOST_API_URL` et `JEEHOST_API_KEY`. |
| `internal/deploy/api_boot.go` | Rotation automatique de clé après reboot, notamment pour les images disque clonées, avec reprise et budget de tentatives. |
| `internal/docker/client.go` | API locale Docker, négociation de version, conteneurs, volumes, images et opérations moteur. |
| `internal/docker/network.go` | Réseaux privés étiquetés, aliases DNS et structures de publication des ports des services. |
| `internal/docker/details.go` | Projection explicite de la configuration Docker pour le web, noms des variables sans valeurs ; lecture séparée d’une seule valeur par ID/index/nom, sans commandes, labels, sorties de santé ni options de journaux. |
| `internal/deploy/container_details.go`, `internal/web/container_details.go` | Lecture privée au clic par ID Docker complet, sous verrou partagé et délai de cinq secondes, sans cache, tâche ni extension de l’API machine. |
| `internal/docker/snapshot.go` | Configuration complète pour recréer un conteneur indépendant, volumes anonymes réutilisés et filtrage des métadonnées réseau dynamiques. |
| `internal/docker/registry.go` | Résolution des références et manifestes par plateforme. |
| `internal/docker/pull_progress.go` | Progression par couche et estimation globale du téléchargement et de l’extraction de l’image Jeedom. |
| `internal/docker/storage.go` | Mesure `/system/df` et suppression d’une image par ID sans force ni suppression des parents. |
| `internal/docker/stats.go` | Statistiques CPU et mémoire des conteneurs. |
| `internal/docker/stats_history.go` | Compteurs CPU partagés entre les clients éphémères du même moteur pour les lectures `one-shot` ; historique concurrent borné à 512 conteneurs, expiration après six minutes pour couvrir la collecte au repos. |
| `internal/docker/logs.go` | Extraits Docker bornés en lignes, octets et durée ; décodage multiplexé et TTY. |
| `internal/docker/exec.go` | Exécution à arguments séparés comme www-data ; sortie multiplexée bornée, contrôle stderr/code de sortie et erreurs sans contenu de commande. |
| `internal/logs/logs.go` | Tampon de fin borné et format commun des extraits système/Docker : 300 lignes et 256 Kio. |
| `internal/logs/export.go` | ZIP de support, masquage heuristique, fins de fichiers/gzip, 5 Mo après masquage par entrée et borne globale. |
| `internal/apikey/apikey.go` | Génération, persistance privée et comparaison de clé ; lien avec l’installation, la génération et le `boot_id`. |

## Interface web et API machine

Les deux serveurs utilisent `/api/v1` mais ont **des écouteurs et protections
séparés**. Leurs routes ne sont pas interchangeables.

| Fichier | Rôle |
| --- | --- |
| `internal/auth/sessions.go`, `pam_linux.go` | Sessions privées persistées, expiration absolue 24 h, limitation des tentatives, changement de mot de passe et worker PAM natif isolé ; aucun mot de passe stocké. |
| `internal/auth/root_access_linux.go` | Diagnostic local du premier accès : root verrouillé/sans mot de passe, sans exposer shadow ni modifier le compte ; utilisé par l’installation CLI. |
| `internal/auth/recovery.go` | Demande de récupération éphémère liée au navigateur, appui physique bref et autorisation consommable une seule fois. |
| `internal/luna/button_linux.go`, `internal/cli/luna.go` | Identification des images Debian Luna par le compatible `jeedom,luna`. Sur le système d’usine, identification par combinaison Device Tree relevée et empreinte exacte du script constructeur connu, ou profil root explicite ; hook Alimentation et événements réservés au socket Unix root. |
| `internal/luna/input_linux.go` | Lecteur evdev de l’entrée physique gpio-keys de l’image Debian, appui sur Alimentation daté par le noyau. |
| `internal/luna/ring_linux.go` | Anneau TM1929 de l’image Debian identifiée par le compatible exact `jeedom,luna`. Le service pilote les six segments même sans navigateur et suit la progression de la tâche `install-full`, y compris lorsque la CLI effectue le téléchargement. Cette détection est indépendante de celle du bouton de récupération. |
| `internal/sshkeys/keys.go` | Ajout de clés publiques nommées, génération Ed25519 avec téléchargement privé unique et suppression limitée aux clés Jeehost ; contenu préexistant préservé. |
| `internal/web/recovery.go`, `sshkeys.go`, `frontend/src/controllers/access.ts` | Parcours navigateur de récupération physique et de gestion des clés SSH, sans tâche ni secret persistant. |
| `internal/webtls/tls.go` | Autorité locale par machine, certificats stables/renouvelés avec les adresses, certificats personnels, empreintes et contrôle HTTPS avec certificat épinglé. |
| `internal/webtls/redirect.go` | Détection HTTP/TLS sur le même port, redirection GET/HEAD vers HTTPS, lectures bornées et fermeture des connexions en attente. |
| `internal/console/console_linux.go` | PTY root et WebSocket authentifié, tickets à usage unique, contrôle de flux borné et fermeture avec la session. |
| `internal/web/auth.go` | Connexion/déconnexion/PAM, cookie sécurisé, protection de toutes les routes privées et accès Unix root séparé. |
| `internal/web/cookies.go` | Politique commune des cookies privés de session/récupération et rejet des cookies dupliqués. |
| `frontend/src/composables/session.ts`, `frontend/src/controllers/console.ts` | Session réactive, connexion, changement du mot de passe root, révocation visuelle, copie commune des secrets par geste utilisateur et terminal xterm.js. |
| `internal/web/server.go` | Routes web, réponse d’état, fichiers statiques embarqués, protections Host/Origin/CSRF et handlers d’installation, de contrôle et de mise à jour. |
| `internal/web/tasks.go` | Démarrage commun des tâches HTTP ; les tâches utilisent le contexte du service. |
| `internal/web/storage.go` | Analyse du stockage à la demande et nettoyage confirmé lié à la révision de l’aperçu. |
| `internal/web/maintenance.go` | Routes de maintenance de l’image et des paquets hôte. |
| `internal/web/image_updates.go` | Contrôle global des images et réglages automatiques par cible depuis le web root, protégés par les tâches/verrous communs. |
| `internal/host/hardware_linux.go` | Type de machine, inventaire matériel à la demande via procfs/sysfs : CPU/fréquences, RAM/swap, disques et USB avec ports et nœuds Linux ; aucun processus ni sondage actif. |
| `internal/web/host.go` | Inventaire matériel privé et routes de changement du nom d’hôte, d’arrêt/redémarrage, état de l’heure, configuration NTP/fuseau et synchronisation. |
| `frontend/src/components/HostRebootSchedule.vue` | Réglage du redémarrage planifié dans Hôte et aperçu de l’échéance calculée par la box. |
| `internal/web/network.go` | Routes réseau et Wi-Fi, confirmation depuis le nouvel accès, annulation et scan. |
| `internal/web/reset.go` | Route de reset avec confirmation et identité de l’installation. |
| `internal/web/services.go` | Catalogue, actions et journaux des services décrits depuis l’interface humaine. |
| `internal/web/external.go` | Actions confirmées et journaux des déploiements existants ; routes réservées à l’interface humaine. |
| `internal/web/logs.go` | Route web de lecture à la demande des sources système/Docker autorisées, quatre lectures simultanées au maximum. |
| `internal/logs/levels.go` | Logger Jeehost, seuil fourni par la politique de conservation et priorités journald. |
| `internal/service/journal_linux.go` | Stockage persistant, limite du journal système et coupure du transfert vers syslog, appliqués au démarrage et après mise à jour de Jeehost. |
| `internal/deploy/logs.go` | Lecture des journaux du conteneur Jeedom reconnu, sous verrou partagé. |
| `internal/deploy/log_export_linux.go` | Collecte groupée des conteneurs reconnus et fichiers `log/` Jeedom, sous verrou ; ouvertures par FD avec `openat`/`O_NOFOLLOW`, sans configuration ni liens. |
| `internal/web/log_export.go`, `docs/logs.md` | Téléchargement privé `GET /api/v1/logs/download`, un ZIP temporaire masqué à la fois ; nettoyage après transfert, limites et manifeste. |
| `internal/web/backups.go` | Liste et téléchargement des sauvegardes existantes, avec verrou de lecture pendant le transfert. |
| `internal/web/accounts.go` | Routes web comptes/mot de passe ; résultat secret rendu uniquement à la requête initiale, jamais dans l’état ou l’historique. |
| `frontend/src/App.vue`, `views/*.vue`, `components/*.vue` | Structure Vue des neuf vues et composants partagés de navigation, connexion, mot de passe, confirmations et notifications. |
| `frontend/src/composables/api.ts`, `navigation.ts`, `feedback.ts` | Requêtes HTTP et répétitions bornées, navigation réactive par hash/clavier, confirmations annulées au changement de session et notifications éphémères. |
| `frontend/src/controllers/operations.ts`, `access.ts`, `console.ts` | Contrôleurs des parcours existants, conservés pour les formulaires, les listes dynamiques et les API natives. Montage unique après les composants Vue ; pas de remontage au changement d’onglet. |
| `frontend/src/composables/latest.ts` | Requête annulable « dernière réponse seule » (`LatestRequest`) : annulation à la fermeture/fin de session et réponses tardives ignorées. |
| `frontend/src/composables/http.ts` | Transport JSON et erreur HTTP typée communs à la session et aux opérations ; affichage partagé des erreurs sans conversion de type dans les contrôleurs. |
| `frontend/src/controllers/metrics.ts` | Historique, requêtes annulables, cadence de lecture et graphiques uPlot ; le contrôleur principal pilote rafraîchissement, visibilité et fin de session. |
| `frontend/src/controllers/content.ts`, `frontend/src/composables/format.ts` | Mises à jour natives qui préservent les sélections et formateurs partagés sans recréer les `Intl`. |
| `frontend/src/styles/{fonts,tokens,components,header,modern,pro}.css` | Valeurs de base et rôles sémantiques des templates Moderne/Pro (clair/sombre), composants partagés, mises en page mobile et menu latéral Pro sur grand écran. |
| `frontend/index.html`, `frontend/vite.config.ts` | Entrée web et build IIFE/runtime-only : aucun CDN, `eval`, compilation de template à la volée ou assouplissement CSP. |
| `internal/web/static/{index.html,app.js,style.css,theme.js}` | Sorties générées et suivies dans Git ; ne jamais les modifier directement. La CI les reconstruit et refuse un écart. |
| `frontend/src/theme.ts` → `internal/web/static/theme.js` | Thème Clair/Sombre/Automatique dans Hôte → Apparence, préférence locale au navigateur, application avant CSS et suivi des changements système/onglets. |
| `frontend/public/` | Symbole SVG de Market UI, polices locales Lato et Raleway et licences OFL. Vite les copie dans `internal/web/static/`. Garder les chemins explicites de `staticPath` et les ressources des tests navigateur dans `.github/tests/branding.mjs` à jour. |
| `internal/web/static/jeedom-logo.png`, `internal/web/static/jeedom-symbol.png` | Ressources graphiques embarquées. |
| `internal/integration/server.go` | API machine authentifiée Bearer : informations, catalogue, installation et actions de services, journaux et suivi des tâches. |
| `internal/integration/sync.go`, `docs/sync.md` | `GET /api/v1/sync` pour le Core. Lire exclusivement les observations en mémoire, sans réveiller les mesures accélérées. Tester le curseur, les reprises et la portée des champs publiés. |
| `internal/integration/metrics.go` | Lecture de l’historique des métriques pour Core UI depuis le stockage commun au web et à l’API machine. |
| `internal/integration/management.go` | Gestion Core UI de l’image Jeedom et des services du catalogue. Projette les champs utiles, réutilise les tâches de déploiement et exclut l’arrêt de Jeedom. Les conteneurs Docker existants et projets Compose exposent leurs journaux par conteneur et, selon leurs capacités, la mise à jour d’image et le redémarrage avec une révision vérifiée. Les réglages automatiques s’appliquent par conteneur indépendant ou par projet Compose. |
| `internal/integration/settings.go` | Réglages hôte, heure, redémarrage planifié, mises à jour automatiques de Debian, réseau et 4G sur l’API machine locale. |
| `internal/logaccess/`, `internal/integration/machine_logs.go` | Catalogue commun aux vues Jeehost et Core UI, à partir des sources hôte et des conteneurs observés. L’API machine résout le catalogue avant lecture, masque les données reconnues et partage les limites de concurrence et la construction de l’archive avec le web. Toutes ses routes de journaux (extraits, services, conteneurs Docker, paginées ou non) passent par `machineLogSnapshot` et prennent un des quatre emplacements de lecture. |
| `internal/integration/update.go` | État, vérification et lancement de la mise à jour de Jeehost sur le canal configuré, via le contrôleur partagé avec le web. |
| `internal/host/work_linux.go` | Tâches de nom d’hôte et de réglage de l’heure partagées par le web et l’API machine. |

Les actions web refusées avec HTTP 409 et `code: operation_busy` sont renvoyées
au plus deux fois, à trois secondes d’intervalle, avec les mêmes entrées confirmées
et un jeton CSRF relu à chaque essai. Ce code désigne uniquement le refus avant
exécution dû à une autre opération. Les autres conflits, erreurs réseau et délais
expirés ne sont jamais rejoués. Un changement de session ou l’annulation de la
requête arrête les tentatives. `.github/tests/request-checks.mjs` couvre ce contrat
avec des minuteries simulées, sans parcours navigateur.

L’interface web est servie en **HTTPS** sur `0.0.0.0:81`. Une requête HTTP GET/HEAD
sur ce même port reçoit une redirection 308 vers HTTPS, avec chemin et requête
conservés. Aucun handler applicatif ni authentification en clair ; les autres
méthodes et les hôtes non autorisés sont refusés. PAM vérifie
le compte root Debian ; les sessions web expirent au bout de 24 h sans renouvellement
par le polling. Host/Origin/CSRF restent des protections complémentaires. L’API
machine écoute par défaut sur `127.0.0.1:82`, avec une clé distincte. Le réseau
hôte du conteneur Jeedom lui permet de joindre cette boucle locale.

L’API machine expose les opérations de réglage existantes sous `/api/v1` :

| Routes | Contrat |
| --- | --- |
| `GET/POST /host/hostname` | Lecture actuelle et réglage avec `{"hostname":"jeedom-maison"}`. |
| `GET/POST /host/time` | État de l’heure, `?zones=1` pour la liste des fuseaux ; réglage avec `timezone` et `servers`. |
| `POST /host/time/setup`, `POST /host/time/sync` | Préparation explicite de Chrony et synchronisation forcée, corps `{}`. |
| `GET/POST /host/reboot-schedule` | Lecture et enregistrement du planning commun à Core UI et Jeehost ; champs `enabled`, `frequency`, `day` et `time`. |
| `GET/POST /host/unattended-upgrades` | Lecture de `enabled`, `active`, `editable`, `frequency`, `frequency_editable`, `lists_overdue`, `run_overdue`, `reboot_required`, `restart_check_available` et, si disponibles, `last_update`, `last_run` et `updated`. Le POST reçoit `{"enabled":true}`, `{"enabled":false}`, `{"frequency":"monthly"}` (ou `weekly`, `daily`) ou `{"install_diagnostic":true}` et lance la tâche `host-unattended-upgrades` commune au web et à l’API machine. |
| `GET /network/status`, `GET /network/pending` | Relevé réseau ou seule transaction publique courante (`pending` vaut `null` au repos). |
| `POST /network/internet-check` | Corps `{"enabled":true}` ou `{"enabled":false}`. Change le contrôle Internet commun aux interfaces Jeehost et Core UI. Sans sondes, la 4G configurée prend le relais en l’absence de route Ethernet ou Wi-Fi client. |
| `POST /network/apply` | IPv4/DNS, Wi-Fi client et actions hotspot. L’action `hotspot` accepte les réservations DHCP `reservations: {profile, entries}` du profil courant, dont une liste vide pour les retirer. Même limite de 16 Kio et même transaction que sur le web. |
| `POST /network/confirm`, `POST /network/cancel` | Corps `{"id":"…","local_ip":"…"}` pour confirmer, `{"id":"…"}` pour rétablir. |
| `POST /network/setup`, `POST /network/setup/cancel`, `POST /hotspot/install` | Préparations explicites et annulation de la préparation réseau, corps `{}`. |
| `POST /wifi/scan` | Corps `{"interface":"wlan0"}`. Résultats dans le relevé réseau. |
| `GET /cellular/status`, `POST /cellular/{action}` | État 4G et actions `install`, `power`, `configure`, `disable` ; corps `{}` sauf pour `configure`. |

Les actions asynchrones renvoient HTTP 202 et l’URL de tâche dans `Location`.
Pour la confirmation réseau, le serveur appelant renseigne `local_ip` depuis
l’adresse locale de sa connexion entrante. Ne jamais la prendre dans un corps
navigateur, dans `Host` ou dans des en-têtes de proxy. Elle doit être assignée à
la machine et correspondre à la vérification habituelle de la transaction.
La confirmation et l’annulation utilisent le même retour arrière que l’interface
web. La lecture de la clé hotspot reste réservée au web root.

Pour la mise à jour de Jeehost, `GET /api/v1/update/status` lit la version et
l’état courant, `POST /api/v1/update/check` reçoit `{}` et
`POST /api/v1/update` reçoit `{"version":"…"}`. Le suivi se fait via le statut
et le reçu persistant du processus de mise à jour après redémarrage du service.

Pour une modification d’interface, suivre ensemble le handler Go, les composants
Vue identifiés par leurs `id` et leur utilisation dans `frontend/src/controllers/`.
Les vues restent montées lorsqu’elles sont masquées pour conserver les saisies,
sélections, formulaires dynamiques et la console. Le shell, la session, la navigation
et les confirmations sont réactifs ; les sous-arbres natifs des contrôleurs ne doivent
pas recevoir de bindings Vue concurrents. Étendre ces parcours en composants Vue
implique de retirer aussi leurs écritures DOM du contrôleur, sans doubler les requêtes.
Le contenu est
embarqué avec `go:embed` : il faut reconstruire le binaire pour distribuer un
changement HTML/CSS/JS. La politique CSP exclut les scripts et styles inline non autorisés. Le HTML
reçoit un nonce aléatoire par réponse pour les feuilles dynamiques de xterm.js ;
ne jamais ajouter `unsafe-inline`. Les dépendances terminal sont embarquées et
épinglées ; `scripts/vendor-terminal.py` reproduit leur import et le correctif nonce.

Les réglages Hôte utilisent deux piles indépendantes (`host-layout` /
`settings-stack`), sans alignement des cartes entre colonnes ni hauteur imposée.
Sur mobile, les piles passent en une colonne.

L’apparence est indépendante de l’état serveur et des opérations : ne pas désactiver
ses sélecteurs pendant une tâche. Moderne est le template par défaut ; le mode
automatique est le défaut d’affichage. Les accès au
stockage navigateur restent facultatifs. Les composants et canvas utilisent les
variables de palette de `style.css` ; `jeehost-theme` redessine les graphiques sans
relancer leur lecture. Le script externe précoce reste dans la liste des ressources
publiques, sans assouplir la CSP. `theme-checks.mjs` est un contrôle Node léger ;
les vérifications visuelles dans `host-ui.mjs` et `metrics-ui.mjs` restent manuelles.

Les icônes utilisent **Material Design Icons** (`@mdi/js`, version exacte dans
`frontend/package.json` et son lock), comme Market UI et Core UI. Les imports
nommés et la sélection explicite sont dans `frontend/icons.ts` ; les clés gardent
les noms natifs MDI, sans alias. Pour ajouter une icône, importer son tracé et
l’ajouter à l’objet `icons`, puis utiliser `data-icon="mdiPencilOutline"` dans
un template ou `node.dataset.icon = 'mdiPencilOutline'` dans un contrôleur.
Les actions des services passent par `appendServiceAction`.

Le plugin `jeehost-mdi-icons` de `frontend/vite.config.ts` génère la feuille
virtuelle `virtual:mdi-icons.css`, importée par `frontend/src/main.ts`. Les seuls
tracés sélectionnés deviennent des masques SVG remplis, intégrés une seule fois
dans `style.css`. Pas de catalogue complet, police, CDN, requête par icône ni
code MDI dans le JavaScript distribué. Ce rendu décoratif sans DOM supplémentaire
préserve les mises à jour `setText` et `textContent` ; ne pas ajouter de
surveillance du DOM ni de style inline (CSP). La licence de
`frontend/third-party/mdi-LICENSE.txt` est incluse dans la feuille distribuée.

Employer les mêmes actions que Market UI/Core UI : `mdiPencilOutline`,
`mdiTrashCanOutline`, `mdiPlus`, `mdiCheck`, `mdiClose`, `mdiRefresh`.
Garder les libellés et noms accessibles (un bouton sans texte doit avoir
`aria-label`), les dimensions et les couleurs existantes (`currentColor`). Un
pictogramme isolé non interactif porte `aria-hidden="true"`. Les onglets, les
contrôles Jeedom, les connexions réseau et les liens des services utilisent ce
même rendu. Les logos Jeedom restent des images de marque.

Les rendus périodiques utilisent `setText` et `setChildren` pour conserver les
nœuds inchangés et différer les seuls contenus sélectionnés. Les mises à jour
différées sont remplacées par la dernière valeur, puis appliquées à la
désélection ; le polling et l’état des contrôles restent actifs.
`setText` court-circuite aussi les contrôles de sélection pour un texte inchangé
et annule alors une éventuelle ancienne valeur différée.
Les minuteries de rafraîchissement s'arrêtent lorsque la page est masquée ou la
session fermée, et un retour à la page déclenche un relevé immédiat. La supervision
serveur reste indépendante. Les formateurs `Intl` sont réutilisés ; l'horloge et
le décompte réseau ne sont actualisés chaque seconde que dans leur onglet actif.

Seul un GET web authentifié de `/api/v1/status` renouvelle l'activité de collecte
pendant trente secondes. Les sondes publiques, le socket root et l'API machine
ne la renouvellent pas. Le retour d'un navigateur réveille les collecteurs sans
multiplier les requêtes par onglet. Sans consultation, CPU/RAM, états Docker et
réseau restent collectés toutes les cinq minutes, comme les volumes.
La supervision Jeedom, le retour automatique réseau et le watchdog conservent
leurs échéances indépendantes. Les horodatages réels et les compteurs CPU/RX/TX
restent utilisables avec cette cadence ; l’historique des métriques persiste un
relevé toutes les cinq minutes sur 24 h. Le cache disque expire après la cadence
du relevé plus une minute
et une erreur de collecte ne réutilise pas une ancienne taille.

L’observation applicative appelle `ObserveServiceCatalog` pour partager un seul
chargement entre catalogue et états des services. Ne pas mémoriser les descriptions
locales entre les relevés : elles restent relues, et les services installés gardent
leur description persistée. Les actions revalident toujours leur état sous verrou.
Seul le catalogue immuable embarqué est décodé/validé une fois. Toujours passer par
`loadServiceManifests` pour en obtenir une copie profonde ; ne jamais exposer ni
modifier les originaux de `builtinServiceManifests`. Tout nouveau champ mutable
doit être copié dans `cloneServiceManifest` et couvert par le test d’indépendance.

`GET /api/v1/services/{service}` sur l’API machine appelle directement l’observateur
du service avec le contexte de la requête et un délai de cinq secondes. Ce résultat
sert à choisir installer/configurer/démarrer : ne pas utiliser le relevé périodique
qui peut précéder une tâche terminée. Un verrou occupé reste un état `busy`, sans
repli sur un ancien état installé ou non installé. Les lectures globales restent
des relevés de télémétrie et ne réveillent pas la collecte web.

Les statistiques Docker utilisent `stream=false&one-shot=true` (API 1.41 minimum).
Le CPU est normalisé sur la capacité totale de l’hôte : 100 % pour tous les cœurs,
dans les mesures hôte, Jeedom, services et API. Le compteur système Docker inclut
déjà tous les cœurs ; ne pas multiplier le ratio par `cpu_count`. Les jauges
utilisent directement `cpu_percent`, sans nouvelle division côté navigateur.
`Manager.New` partage un `StatsHistory` entre ses clients Docker. La RAM est disponible
au premier relevé ; le CPU requiert deux relevés successifs par ID. Les compteurs
expirés, remis à zéro ou désordonnés ne doivent jamais donner un faux zéro. Aucune
ancienne réponse CPU/RAM ne remplace une erreur de lecture courante.

Les comptes Jeedom sont lus uniquement au clic sur « Réinitialiser un mot de
passe », jamais dans `Observe`, au démarrage ou pendant le rafraîchissement web.
Le nouveau mot de passe ne doit figurer ni dans les tâches, ni dans le stockage
navigateur. Fermer le dialogue efface l’affichage ; une réponse perdue exige une
nouvelle action explicite. Le CLI gère le hash selon la version du Core ; ne pas
écrire directement dans SQL. Son code de sortie peut être nul en cas d’erreur :
une réinitialisation réussie n’émet rien sur stdout/stderr.

`internal/passwordgen/password.go` est le générateur commun des mots de passe
Jeedom et root (récupération physique/remplacement du mot de passe usine).
Format : trois blocs de cinq caractères alphanumériques, séparés par des tirets,
avec au moins une minuscule, une majuscule et un chiffre. Utiliser `crypto/rand`
sans biais ; ne pas appliquer ce format aux jetons, clés API ni secrets internes
des services et ne pas modifier les mots de passe existants.

Les boutons « Lire les journaux » des cartes Services ouvrent l’onglet Logs avec
la source correspondante. Les conteneurs externes sont proposés dans le sélecteur
et utilisent leur route de journaux existante, toujours liée à leur ID Docker.
Ne pas réintroduire de lecteurs ou de polling propres aux cartes Services.

Un service non installé n’a pas de carte : « Ajouter un service » ouvre le
sélecteur et le formulaire d’installation. Une observation temporairement occupée
ne doit pas faire disparaître une carte connue. Les groupes additionnent le CPU
normalisé de leurs membres, borné à 100 %. La RAM est rapportée à la limite
Docker ; le disque reste une taille.
Les sauvegardes attendent la fin des opérations et réessaient automatiquement
après un conflit de verrou HTTP 409. Annuler les lectures devenues obsolètes
pour qu’une réponse tardive ne remplace pas l’état courant.

La source Logs `network` réunit les unités fixes Jeehost/NetworkManager/ModemManager/systemd-resolved ; elle figure aussi dans `hote/network.log` du ZIP. Les événements de tâches réseau/4G et Jeedom sont journalisés après persistance, sans entrées privées ni progression transitoire. Les diagnostics du moniteur sont dédupliqués indépendamment du rafraîchissement web.

L’onglet Logs ouvre un extrait borné et le renouvelle toutes les deux secondes
en direct. Remonter arrête le direct. Le haut du lecteur charge et insère la
page précédente en préservant la position de lecture. Revenir en bas reprend
la lecture des dernières lignes. Le lecteur ne lance aucun flux serveur
persistant.
Les lectures s’arrêtent aussi hors de l’onglet ou quand la page est masquée.
Ne jamais utiliser `CombinedOutput`, `ReadAll` ou charger un fichier entier pour
ces lectures : journalctl sélectionne les dernières entrées et les lecteurs
bornent aussi les octets (y compris les longues lignes), la durée et la concurrence.
Les routes existantes activent la pagination avec `paged=1` et acceptent le
`previous_cursor` de la réponse dans `before`. Journald utilise ses curseurs
natifs. Docker utilise sa borne temporelle inclusive et compte les entrées au
même instant déjà affichées, avec une lecture en flux bornée.

Le logger de Jeehost suit le seuil de conservation dès le démarrage et pendant
la journalisation détaillée temporaire. Les messages reçoivent une priorité
journald explicite. Les lecteurs et exports continuent de lire toutes les entrées
disponibles. L’installation standard pose les limites de journald après READY.
L’API machine annonce `retention_supported` dans `GET /api/v1/logs/sources`. Les routes machine et web de conservation partagent la même politique journald et le même verrou.

Le panneau **Journaux → Conservation** utilise les GET/POST web privés de
`/api/v1/logs/retention`. La durée (heures) et le plafond (Mio) sont
enregistrés dans `journal-retention.json` avant application.
Le seuil `MaxLevelStore` vaut `notice` par défaut. Les anciens clients peuvent omettre `level` pour garder le seuil actuel. `POST /api/v1/logs/retention/verbose` accepte un booléen `enabled`. Le serveur fixe l’échéance UTC, la conserve au redémarrage et retire le drop-in temporaire de `/run/systemd/journald.conf.d/` à l’expiration (`internal/service/journal_verbose_linux.go`).
Un changement de politique redémarre journald, transfère le journal temporaire
sur disque, puis déclenche sa rotation. Enregistrer le résultat après les
commandes pour reprendre une application interrompue. Le fichier séparé
`zz-jeehost-syslog.conf` passe après le `syslog.conf` fourni par Debian. Les
surcharges locales triées après chaque fichier restent prioritaires.

Le moteur Docker installé par Jeehost et les conteneurs gérés utilisent la
rotation `json-file` à trois fichiers de 10 Mio. Écrire la configuration du
moteur avant l’installation des paquets, qui peuvent démarrer Docker. Conserver
les autres réglages de `daemon.json` et laisser une politique de journalisation
explicite prioritaire.

## Hôte, NTP, réseau et installation Docker

| Fichier | Rôle |
| --- | --- |
| `internal/host/host_linux.go` | Observation de Debian, de l’architecture, de systemd, du disque et de l’accessibilité Docker. |
| `internal/host/logs_linux.go` | Lecture de journalctl à arguments fixes, sortie bornée sans CombinedOutput, délai et annulation liés à la requête. |
| `internal/host/resources_linux.go` | Échantillonnage CPU/RAM de l’hôte à partir de `/proc`. |
| `internal/host/control_linux.go` | Contrôleur injectable de commandes hôte ; arrêt/redémarrage normal programmé par systemd. |
| `internal/host/reboot_schedule.go` | Planification du redémarrage à l’heure locale, sous le verrou commun, avec persistance de la tentative avant la demande à systemd. |
| `internal/host/hostname_linux.go` | Validation du hostname, application immédiate/persistante avec hostnamectl, mise à jour ciblée de `/etc/hosts` et restauration en cas d’échec. |
| `internal/host/time_linux.go` | Gestion Chrony uniquement : inventaire passif, activation explicite avec désactivation des concurrents, réglages NTP/fuseau et synchronisation confirmée par une nouvelle référence Chrony puis waitsync. Repli sur les fichiers système pour le fuseau. |
| `internal/network/types.go` | Requêtes, validation IP/Wi-Fi, états privés et rapports publics, exécution bornée des commandes réseau. |
| `internal/network/manager.go` | Transaction réseau persistante, application, confirmation, annulation et retour automatique après interruption ou expiration. |
| `internal/network/deadline.go` | Échéances de confirmation réseau et de vérification NetworkManager gardées en mémoire avec l’horloge monotone ; la valeur murale persistée sert seulement après redémarrage du processus (saut NTP sans RTC). |
| `internal/network/inspect.go` | Détection des interfaces, du gestionnaire réseau et de la configuration ; lecture NM groupée état/profil/DNS/passerelle, scan Wi-Fi et vérification de la cible. |
| `internal/network/nmcli.go` | Commandes NM et décodage multiligne commun aux interfaces, priorités et hotspot ; lectures groupées de profils sans cache, avec rejet des champs attendus manquants. |
| `internal/network/adapters.go` | Application NetworkManager uniquement ; restauration de compatibilité des anciennes transactions ifupdown/networkd. |
| `internal/network/setup_*.go` | Préparation opt-in de NetworkManager, import ponctuel des anciens formats simples, masques concurrents, état privé, annulation et validation/retour après reboot. |
| `internal/network/luna_wifi_linux.go` | Le moniteur réseau vérifie toutes les cinq minutes les erreurs de mise sous tension du Wi-Fi SDIO sur Luna identifiée par le matériel, sans dérogation par profil manuel. Revalider la puce et toutes ses interfaces sous verrou. Les tentatives sont conservées dans `/run/jeehost/luna-wifi.json` avec l’horloge monotone. `/var/lib/jeehost/luna-wifi-reset.json` n’existe que pendant une réinitialisation : retrouvé après un reboot, il suspend les essais jusqu’à 24 h d’uptime, car un pilote figé redémarre la box (`kernel.hung_task_panic=1`, à ne jamais désactiver). L’écriture sysfs est bornée à 45 s pour libérer le verrou commun. Le diagnostic Wi-Fi reste indépendant du secours 4G. |
| `internal/network/interfaces.go` | Lecture des adresses des interfaces système. |
| `internal/network/link.go` | Connexions actives, informations de liaison, signal et vitesses de liaison Ethernet/Wi-Fi disponibles. |
| `internal/network/hotspot_clients.go` | Clients associés via iw, noms/IP des seuls baux DHCP valides et voisins de l’interface ; lecture passive bornée, sans historique ni scan. |
| `internal/network/hotspot_password.go` | Lecture explicite de la clé du seul profil hotspot Jeehost encore activé, sous verrou partagé ; réutilisation lors d’une modification sans nouvelle clé. |
| `internal/network/hotspot_security.go` | Détection de la version du supplicant ; WPA3 AP exige au moins 2.10, sinon choix masqué et activation refusée avant lecture de clé ou mutation. |
| `internal/network/traffic.go` | Débits réellement reçus/envoyés par interface, par différences des compteurs `/proc/net/dev` ; historique partagé, identité ifindex, échantillonnage léger à chaque observation hôte sans relancer les commandes réseau. |
| `internal/network/dns.go` | Lecture des adresses DNS observées et des contributions resolvconf ; les DNS actifs IPv4/IPv6 restent distincts des DNS IPv4 configurés dans les profils. |
| `internal/provision/docker_linux.go` | Préparation du moteur Docker sur Debian et reprise d’une installation partielle ; commandes et dépendances injectables. |
| `internal/provision/maintenance_linux.go` | Plan APT, contrôle de la distribution des dépôts et mise à jour sans migration majeure Debian. |
| `internal/provision/unattended_linux.go`, `unattended_history_linux.go`, `unattended_schedule_linux.go` | Suivi APT avec alerte après 3 jours pour les dépôts et 3 jours, semaines ou mois pour les correctifs selon le calendrier local `apt-daily-upgrade.timer.d/zz-jeehost.conf`, prioritaire sur `unattended_frequency` de l’image. Créneau stable par machine, mensuel à la première activation sur Debian. Les installations déjà actives gardent leur calendrier. `monitorUpdates` dans `internal/app/observation.go` publie les alertes et lance `needrestart -b` une fois par heure hors du cycle de supervision. Aucune relance automatique. Le web et l’API machine partagent la lecture à la demande et la tâche exclusive `HostUnattendedWork` de `internal/deploy/host.go`. |
| `internal/provision/cellular_linux.go` | Installations opt-in des listes fixes 4G et NetworkManager, sans démarrage NM ici ni suppression de paquet. |
| `internal/provision/chrony_linux.go` | Installation opt-in de Chrony via le mainteneur APT commun ; seuls les paquets NTP concurrents listés peuvent être remplacés, sans purge ni autoremove. Les autres installations conservent leur interdiction de suppression. |
| `internal/cellular/` | ModemManager JSON, identité modem/SIM, profil GSM privé et possédé, contrôle Internet lié à l’interface et bascule supervisée via les tâches. |
| `internal/nmutil/` | Primitives communes réseau/4G : échappement keyfile, UUID v4, capture bornée des sorties de commandes et contrôle `rp_filter` (valeur illisible refusée, mode strict 1 bloquant). |
| `internal/web/cellular.go`, `internal/cli/cellular_linux.go` | Routes 4G privées et lecture confinée des fichiers secrets de la CLI ; commandes `jeehost cellular` via le socket root. |

## Tâches, verrous et fichiers sur la box

| Fichier de code | Rôle |
| --- | --- |
| `internal/tasks/tasks.go` | Cycle de vie persistant des tâches, progression, historique, reprise des tâches interrompues et verrou commun des mutations. |
| `internal/tasks/history_linux.go` | Cache de décodage de l'historique, borné à 500 entrées/10 Mio ; vérification inode/taille/mtime/ctime à chaque lecture, copies indépendantes des résultats, sans cache des erreurs. |
| `internal/tasks/retention.go` | Purge des tâches terminées sous le verrou commun : 30 jours, 500 opérations et 10 Mio ; déclenchée au démarrage, après exécution et chaque heure par `internal/app`. |
| `internal/tasks/power.go` | Demande d’arrêt/redémarrage et blocage temporaire des nouvelles opérations pendant son exécution programmée. |
| `internal/lock/lock_linux.go` | Verrous `flock` partagés entre CLI, web et autres processus ; modes exclusif et lecture partagée. |
| `internal/atomicfile/atomicfile.go` | Écritures atomiques durables et lecture stricte des petits fichiers JSON. |

Les chemins suivants sont les valeurs de l’installation standard. Les tests et
le mode développement peuvent utiliser d’autres répertoires.

| Chemin sur l’hôte | Contenu / code responsable |
| --- | --- |
| `/etc/jeehost/config.json` et `.last-good` | Écoutes web/API et dernière configuration valide ; `internal/config`. |
| `/etc/jeehost/jeedom.json` | Réglages de déploiement ; `internal/deploy/state.go`. |
| `/etc/jeehost/registry-auth.json` | Identifiants privés du registre Core ; `internal/deploy/observe.go`. |
| `/etc/jeehost/github-token` | Jeton facultatif de téléchargement des releases ; `internal/update/github.go`. |
| `/var/lib/jeehost/deployment.json` | État de l’installation et des opérations Jeedom en cours ; `internal/deploy`. |
| `/var/lib/jeehost/tasks/*.json` | Historique et progression ; `internal/tasks`, avec rétention automatique des tâches terminées. |
| `/var/lib/jeehost/api-key.json` | Secret API privé, mode 0600 ; `internal/apikey`. |
| `/var/lib/jeehost/api-boot.json`, `/var/lib/jeehost/boot.json` | Suivi de rotation au reboot et de démarrage ; `internal/deploy`. |
| `/etc/jeehost/services.d/*.json` | Extensions locales de descriptions de services, relues à l’observation et à l’action. |
| `/var/lib/jeehost/services/*.json` | Description installée, paramètres, identités, images précédentes et plan générique en attente ; `service_runtime.go`. |
| `/var/lib/jeehost/external-recreate.json` | Plan de remplacement indépendant, configuration et secrets privés en 0600 ; supprimé après réussite ou restauration. |
| `/var/lib/jeehost/image-check.json`, `/var/lib/jeehost/host-check.json` | Derniers contrôles d’image et de paquets ; `internal/deploy`. |
| `/var/lib/jeehost/container-image-policies.json`, `/var/lib/jeehost/container-image-checks.json` | Politiques opt-in, échéance du contrôle global, premiers relevés des digests et blocages après échec des images ; `internal/deploy/image_updates.go`. |
| `/var/lib/jeehost/compose-image-overrides/*.json` | Images exactes et référence de suivi des seuls services Compose sélectionnés automatiquement ; fichiers privés durables car Compose mémorise leurs chemins. |
| `/var/lib/jeehost/network-pending.json` | Transaction réseau avec données de restauration ; `internal/network`. Ne pas l’exposer comme rapport public. |
| `/var/lib/jeehost/network-setup.json` | Sauvegarde privée des fichiers/unités et progression de migration NetworkManager ; ne pas exposer les images de fichiers. |
| `/var/lib/jeehost/cellular.json` | Configuration privée 4G, identité modem/SIM, secrets et intentions interrompues ; `internal/cellular`. Ne jamais exposer cet état en HTTP. |
| `/var/lib/jeehost/cellular-recovery.json` | Budget privé des reconnexions Internet 4G, persisté avant déconnexion, indépendant de la configuration compatible avec les anciens binaires. |
| `/var/lib/jeehost/automatic-update.json` | Activation, boot Linux, dernier/prochain contrôle et versions bloquées ; `internal/update/automatic.go`. |
| `/var/lib/jeehost/luna-wifi-reset.json` | `boot_id` de la réinitialisation Wi-Fi Luna en cours, effacé à la fin ; `internal/network/luna_wifi_linux.go`. |
| `/var/lib/jeehost/self-update-worker.json` | Suivi du worker de mise à jour ; `internal/update/web.go`. |
| `/run/jeehost/service.lock`, `/run/jeehost/operation.lock` | Unicité du service et exclusion des opérations. |
| `/run/jeehost/control.sock` | Accès local réservé à root, utilisé notamment par `jeehost status` ; `internal/app` et `internal/cli`. |
| `/run/jeehost/host-power-pending.json` | Demande d’arrêt temporaire, effacée avec `/run` au reboot ; `internal/tasks/power.go`. |
| `/var/lib/jeehost/host-reboot-schedule.json` | Fréquence, réglages et dernière date de tentative du redémarrage planifié ; `internal/host/reboot_schedule.go`. |
| `/var/run/docker.sock` | API du moteur local ; `internal/docker`. |

Le schéma 2 enregistre les noms physiques des conteneurs, volumes et réseaux
dans `resources`. Les fichiers `internal/deploy/resources.go` et
`internal/deploy/service_resources.go` convertissent la v1 en mémoire. Seule
une écriture normale sous verrou enregistre cette conversion. Avant de revenir
à un binaire v1, restaurer un état v1 cohérent avec les ressources Docker.
Conserver les conventions historiques lors des futures migrations. Chercher
par ID et vérifier labels, image et montages avant toute opération. Le nom
sert à la création et à la reprise si Docker a perdu la réponse de création.

`internal/deploy/service_observation.go` sépare les lectures par service.
`mutation_busy` indique une écriture en cours sur l’hôte. Seul le service
concerné renvoie `observation_busy`, avec `operation` et, si disponibles,
`last_status` et `observed_at`. Toutes les écritures restent sérialisées.
Les champs `volumes` et `jeedom_paths` de l’état du service recensent les volumes
préparés et les chemins relatifs dans le stockage Jeedom.

## Repères pour modifier une fonctionnalité

| Besoin | Commencer par |
| --- | --- |
| Ajouter une action Jeedom | `internal/deploy/control.go`, puis `internal/cli/cli.go` et les routes/rendus de `internal/web`. |
| Ajouter un service associé | Déclarer les services machine dans `internal/deploy/services/` ou `/etc/jeehost/services.d/`. Un plugin fournit son JSON via `POST /api/v1/services/{id}/definition`. Le moteur, les routes et formulaires restent génériques. |
| Étendre l’API machine | `internal/integration/server.go` et ses tests. Conserver les opérations métier partagées avec la CLI/web. |
| Modifier hostname, NTP ou alimentation | `internal/host`, `internal/web/host.go`, `internal/tasks/power.go` et le bloc Hôte de l’interface. Pour le hostname, préserver l’accès web via le nouveau nom dans `internal/web/server.go`. |
| Modifier IP/Wi-Fi | `internal/network`, puis `internal/web/network.go`, `internal/cli/network.go` et l’onglet Réseau. |
| Modifier sauvegardes/version Core | `internal/deploy/local_linux.go`, `internal/web/backups.go` et le rendu Accueil. |
| Modifier la mise à jour de Jeehost | `internal/update` ; ne pas confondre avec `internal/deploy/image.go`, qui remplace l’image de Jeedom. |

## Comportements à préserver

- Date et heure utilise uniquement Chrony. Les lectures ne changent aucun paquet
  ni service. `POST /api/v1/host/time/setup` installe le paquet s’il manque, valide
  sa configuration, arrête/désactive les services NTP concurrents puis active Chrony
  au démarrage. L’action est protégée par la session/CSRF et le verrou commun.
  Un service absent, arrêté, masqué, non activé au boot ou concurrent impose ce
  parcours explicite avant les réglages/synchronisations. Le statut synchronisé
  vient de Chrony, jamais du seul indicateur global de timedatectl. Une configuration
  enregistrée ou un service activé ne prouve pas une nouvelle synchronisation.
- Docker s’installe dans Services via `POST /api/v1/docker/install` et la tâche
  `docker-install`, avec les mêmes protections et verrous que les autres mutations.
  Accueil renvoie vers Services tant que Docker n’est pas accessible ; l’installation
  Jeedom reste une seconde action explicite. `install full` et sa route historique
  `/api/v1/install/full` installent uniquement Jeedom : ne pas y réintroduire APT
  ni le démarrage implicite du moteur. Une installation Docker partielle peut être
  reprise depuis Services, avec progression et erreur locales.
- Faire passer les mutations par les tâches et le verrou commun ; conserver le
  contexte du service pour une opération acceptée par HTTP. Une déconnexion du
  navigateur ne doit pas l’annuler.
- Préserver les validations d’identité, labels, volumes et montages
  avant de modifier une ressource Docker. Un nom correspondant
  seul ne suffit pas à prouver qu’une ressource appartient à Jeehost.
  Pour les services du catalogue, `validateOwnedContainer`
  contrôle uniquement la propriété : nom, labels, ID enregistré, image
  épinglée et volumes de données nommés à leur cible. Utilisateur, commande,
  réseau, ports, redémarrage, journaux, permissions, environnement, montages
  hôte et tmpfs peuvent dériver sans bloquer les actions ; une recréation
  rétablit la description enregistrée. Le broker hôte historique se déduit
  de l’état (`network` absent), jamais du conteneur observé.
- Le partage des données Jeedom et des services avec d’autres conteneurs est
  autorisé, y compris via un montage de la racine hôte. Ne pas rechercher ni bloquer
  ces consommateurs lors du démarrage, de la reprise, des maintenances ou du
  reset. Les contraintes natives de Docker sur les volumes occupés restent
  applicables ; ne pas supprimer les conteneurs tiers pour les contourner.
- Persister les plans nécessaires avant les mutations interrompables ; une
  reprise doit conserver la cible choisie et les données déjà recréées.
- Distinguer mode `auto`, arrêt volontaire, `manual` et `maintenance` ; ne pas
  réactiver une récupération en contournant l’intention enregistrée.
- Ne pas supprimer les fichiers de verrou : les processus doivent continuer à
  partager le même inode. Utiliser les primitives existantes.
- Conserver le retour réseau automatique pour les changements à confirmer sous
  120 secondes après application, y compris après interruption. Seule la première
  activation du hotspot est enregistrée sans confirmation après contrôle du profil
  et de son IPv4 ; conserver son plan de restauration jusqu’à cet enregistrement.
  Ne pas publier les secrets Wi-Fi de la transaction.
- Garder les clés et identifiants hors des images Docker, états publics et journaux.
  La clé API dépend du `boot_id` ; un redémarrage de Jeehost seul ne doit pas être
  confondu avec celui de Linux. Les lectures d’état ne créent pas de clé.
- La sélection de version garde le dépôt configuré ; un digest est un manifeste du registre, pas un ID Docker local. Les deux images précédentes sont conservées par digest et protégées du nettoyage ; une recréation sans changement d’image ne remplit pas l’historique. Le retour remplace le conteneur et conserve les données actuelles. Le nettoyage conserve toute image référencée par un conteneur (même arrêté), un service encore installé ou un plan de remplacement. Un service retiré conserve ses références pour reconnaître ses images, sans les réserver contre le nettoyage. Il ne supprime jamais de volume et ne force pas Docker.
- L’API machine authentifiée enregistre les descriptions du Core et des plugins au format
  `ServiceManifest` dans le répertoire d’état privé. Les montages sont limités
  aux dossiers déclarés du plugin et à D-Bus en lecture seule avec un utilisateur
  non privilégié. Les descriptions machine et les plans déjà déployés gardent
  leur propre source. `apply_definition: true` applique la description déclarée
  lors de `update` ou `configure`, après confirmation et sous verrou.
- Les déploiements existants sont distincts de ce catalogue : uniquement dans
  l’interface humaine, identifiés par ID et révision avant mutation. Ne jamais
  les convertir implicitement depuis Compose. Exclure les ressources Jeehost et
  préserver les contrôleurs Swarm/Kubernetes et tâches ponctuelles. Compose
  utilise ses fichiers locaux d’origine avec des arguments séparés, le moteur
  local explicite, sans build, suppression d’orphelins ni suppression de volumes.
  Une recréation indépendante conserve une copie privée de la configuration,
  réutilise les volumes anonymes et garde l’ancien conteneur jusqu’à réussite.
  Les vérifications et téléchargements d’images externes utilisent le login
  Docker du compte du service, limité au registre de l’image. Les identifiants
  dédiés au Core restent séparés de ceux des conteneurs externes.
- Conserver les confirmations des opérations destructives et les verrous pendant
  les téléchargements. Un reset efface aussi les sauvegardes locales du volume.
- Les changements d’image web/CLI proposent `direct`, `backup` (défaut) et
  `restore`. Les recréations internes de clé API gardent leur comportement sans
  sauvegarde. Aucune détection de montée/descente Debian. Le plan image conserve
  le mode choisi, sa cible, le SHA-256 de la sauvegarde et l’identité des nouveaux
  volumes ; la reprise ne réinitialise jamais une seconde fois les volumes créés.
  `restore` exige l’identité confirmée de l’installation. La sauvegarde PHP doit
  réussir et son archive contenir le SQL et la version du Core avant effacement.
  La copie privée dans `image-backups/` est synchronisée hors des volumes et
  conservée en cas d’échec ; elle est retirée après succès, la sauvegarde locale
  restant téléchargeable. `ExecMaintenance` a un délai distinct des comptes ;
  `flock` et `timeout` bornent aussi le processus dans le conteneur après une
  déconnexion. Les sorties PHP et chemins retournés ne vont jamais dans les logs.
  Les tests de transitions utilisent un moteur et des archives simulés ; le
  parcours `images-ui.mjs` vérifie le choix par défaut et le dialogue mobile.
- Réutiliser les points d’injection (`Engine`, `Runner`, chemins, horloge) pour
  les tests ; ne pas exécuter de vraie commande d’arrêt, modification réseau ou
  suppression de volumes pendant un test unitaire.

## Tests et validation

**La CI automatique doit rester courte pour accélérer les pushes et les releases,
en particulier sur AMD64.** Y conserver les contrôles légers, les tests Go et
les builds/smoke tests natifs. Tous les tests longs (parcours Chromium/WebKit,
race detector et qualification Debian/systemd/Docker) doivent rester dans le
mode manuel `workflow_dispatch` avec `full_validation: true`. Ne pas réactiver
ces suites sur chaque push ou publication lors d'un ajout de fonctionnalité.
Pour une correction, lancer ponctuellement les seuls tests concernés ; ne pas
alourdir durablement le chemin de publication standard.

L’inventaire réseau distingue les fichiers systemd (`list-unit-files`) de leur
état d’exécution (`list-units`). Ne jamais passer un modèle non instancié comme
`ifup@.service` ou `wpa_supplicant@.service` à `systemctl show` : cela fait échouer
le relevé. `show` est réservé aux unités concrètes dont le mode d’activation
n’apparaît pas dans la liste des fichiers. Les fixtures doivent refuser ces
modèles et conserver les instances actives pour la détection et la restauration.
Les deux listes systemd sont filtrées sur les seuls gestionnaires réseau ; les
motifs de modèles doivent inclure leurs instances. Ne pas refaire un inventaire
global à chaque relevé : son coût peut épuiser le délai partagé sur Luna.
Les erreurs d’inventaire conservent la cause assainie du runner, notamment une
expiration du contexte ; aucun argument ni sortie de commande ne doit y figurer.

Les modifications réseau utilisent NetworkManager uniquement. L’installation
explicite depuis Réseau emploie une liste fixe de paquets, prépare les profils
et désactive/masque les autres gestionnaires. Ne jamais les arrêter à chaud
pendant la préparation : une connexion héritée ou un gestionnaire concurrent
actif impose un reboot annoncé avant/après. Protéger APT par les masques NM
persistant et temporaire ; importer uniquement les formats simples identifiés,
conserver les fichiers d’origine et le retour de compatibilité des anciennes
transactions. L’état privé de migration est persisté avant chaque mutation ;
annulation et validation locale au premier boot restaurent l’ancien réseau en
cas d’échec. Les fichiers modifiés par un tiers sont conservés.
`internal/network/setup_profiles.go` vérifie les profils keyfile persistants
avant de considérer une interface comme déjà migrée. Un état NM « managed » ou
un profil dans `/run` ne suffit pas. Importer les anciennes IP fixes, créer un
profil DHCP pour un Ethernet sans source ni profil, conserver les profils
inactifs compatibles et refuser un remplacement ambigu avant toute mutation.
Les modifications IP/Wi-Fi, la 4G et les mises à jour automatiques attendent la
fin de la migration.
Ne pas masquer le supplicant global ni systemd-resolved. La 4G exige ensuite
NetworkManager actif, sans installation implicite pour détecter le matériel. Distinguer prise en
charge absente, service indisponible et aucun modem reconnu.
Le bouton d’alimentation Luna est masqué dès qu’un modem est détecté, indépendamment
de la configuration du secours ou de l’état radio. `PowerWork` revérifie la
détection avant de toucher les contrôles matériels, y compris pour une requête
ancienne ou une invocation CLI.
Les dépendances ne sont installées que par une action explicite, sous verrou
commun. Seul le
profil GSM Jeehost peut être modifié parmi les profils mobiles ; ses empreintes avant/après permettent la
reprise, un fichier modifié par un tiers est conservé. Le PIN reste hors argv,
logs et états publics, avec intention persistée avant une tentative : aucun
nouvel essai automatique après échec/interruption. Le moniteur reste actif sans
navigateur, suspend les mutations pendant un retour réseau/mise à jour Jeehost,
et teste DNS/HTTPS via l’interface visée. Trois échecs avant bascule ; deux minutes
de retour stable. `docs/cellular.md` décrit les limites et la qualification
matérielle encore nécessaire. `.github/tests/cellular-ui.mjs` et `logs-ui.mjs` font partie de la
validation Chromium manuelle (`full_validation`). Les tests Go emploient exclusivement des commandes simulées.

Les tests Go sont à côté du code dans les fichiers `*_test.go`. Les tests
`systemd_integration_test.go` complètent les tests unitaires et nécessitent
l’environnement et les variables prévus par la CI.

Pour une modification de code, sélectionner les tests concernés puis les
vérifications adaptées à son impact. Commandes communes depuis la racine :

```bash
gofmt -w cmd internal
go vet ./...
go test -race -count=1 -timeout=90s ./...
python3 .github/tests/test_release.py
python3 .github/tests/test_operational_scripts.py
```

Les parcours navigateur sont dans `.github/tests/` :

| Script | Couverture |
| --- | --- |
| `vue-ui.mjs` | Montage Vue et entrée unique, modale réelle, Échap/focus, annulation au changement de session, notification, contrastes AA des rôles et navigation clavier/mobile. |
| `ui.mjs` | Interface générale, supervision, mises à jour, reconnexion, historique et maintenance. |
| `network-ui.mjs` | IP, Wi-Fi, validation du nouvel accès, connexions actives et débits mesurés RX/TX (unités, trafic nul et mesures indisponibles). |
| `backups-ui.mjs` | Version Core et téléchargement des sauvegardes. |
| `rescue-ui.mjs` | Diagnostic, rapport, confirmations de réparation et restauration, mode arrêté, reprise et affichage mobile. |
| `accounts-ui.mjs` | Chargement des comptes uniquement au clic, confirmation, génération, effacement du secret, erreurs et rendu mobile. |
| `images-ui.mjs` | Choix tag/digest, saisies préservées, mesures de stockage et nettoyage confirmé sur ordinateur/mobile. |
| `container-images-ui.mjs` | Vérification globale, réglages automatiques indépendants, défaut désactivé/48 h, saisies préservées, erreurs, blocage d’une image et mobile ; qualification manuelle uniquement. |
| `container-info-ui.mjs` | Configuration Docker au clic par ID, Jeedom/services/membres Compose, erreurs/reprise, mobile et révocation ; qualification manuelle uniquement. |
| `catalog-ui.mjs` | Formulaires générés, ports, versions et journaux par conteneur, entrées conservées pendant le polling, confirmations et mobile. |
| `services-ui.mjs` | Cycle de vie des services, métriques, journaux, déploiements existants, regroupements Compose, confirmations et affichage mobile. |
| `logs-ui.mjs` | Direct, lecture figée, annulation/reprise, sources, mémoire bornée, ZIP réel, erreurs/reprise de l’export, révocation et mobile. |
| `host-ui.mjs` | Nom d’hôte, conservation des saisies, erreurs/reprise, heure, NTP/fuseau, synchronisation et commandes d’alimentation. |
| `selection-ui.mjs` | Sélection conservée pendant le polling, report des changements sélectionnés, désélection, contrôles actifs, listes réseau/historique, mobile, formateurs réutilisés et pause/reprise selon la visibilité. |
| `clipboard-checks.mjs` | Vérification commune des boutons root/Jeedom par collage réel, API présente mais refusée, repli moderne, échec explicite et réponse tardive après effacement. |

Ces scripts servent eux-mêmes les fichiers statiques avec une API simulée.
Ils nécessitent Node, Playwright et un navigateur Chromium ; fournir
`PLAYWRIGHT_MODULE` (chemin du module Playwright) et `CHROME_PATH` (exécutable),
puis lancer par exemple `node .github/tests/host-ui.mjs`.
La préparation exacte des dépendances est dans `.github/workflows/ci.yml`.
Les scripts `access-ui.mjs` et `accounts-ui.mjs` acceptent aussi `BROWSER=webkit`
avec WebKit installé par Playwright. La copie d'un secret reste dans le clic :
sélection et copie synchrones, puis API moderne si nécessaire, sans attendre
une promesse avant la tentative de repli. Le succès est affiché uniquement après
une copie acceptée ; aucun accès de lecture au presse-papiers n'est demandé.

Les tests utilisant des sockets Unix ou systemd peuvent être bloqués dans un
environnement restreint. Distinguer cette limitation d’un échec fonctionnel et
indiquer les vérifications réellement effectuées. Les commandes système simulées
et les parcours web ne remplacent pas une qualification sur box réelle.
Pour un changement de documentation seul, vérifier les chemins et le diff.

## Build, mises à jour et releases

| Fichier | Rôle |
| --- | --- |
| `VERSION` | Version à publier ; source du script de build et de la CI. |
| `scripts/build.sh` | Build Linux sans CGO (liaison système via purego pour PAM), injection version/commit/date, archives amd64/arm64 et sommes de contrôle dans `dist/`. |
| `.github/workflows/ci.yml` | Contrôles communs et tests Go sur amd64, cache Go, builds et vérification des exécutables natifs amd64/arm64, puis publication. Les tests race sur les deux architectures, les parcours Chromium/WebKit et la matrice Debian complète sont déclenchés manuellement avec `full_validation`. |
| `.github/scripts/release.sh` | Vérification des archives/checksums et de la cible du tag ; publication après dépôt des deux archives. Ne remplace pas une release déjà publiée. |
| `internal/update/github.go` | Lecture des releases GitHub, jeton, téléchargement borné et checksums. |
| `internal/update/version.go` | Analyse et comparaison des versions. |
| `scripts/check-version.go` | Validation commune à la compilation et à la publication, avec le parseur des mises à jour. |
| `internal/update/automatic.go`, `docs/automatic-updates.md` | Planification persistante au démarrage Linux et chaque semaine, option web, contrôle stable après 48 h, journal des contrôles, blocage durable avant remplacement et revalidation par le worker. |
| `internal/update/channel.go` | Canal stable/bêta mémorisé et partagé entre CLI et web. |
| `internal/update/update.go` | Installation du nouveau binaire, validation, redémarrage et restauration du précédent si nécessaire. |
| `internal/update/web.go` | Contrôleur web et suivi persistant du worker détaché. |
| `internal/update/detached_linux.go` | Lancement du worker dans une unité systemd indépendante de Jeehost. |
| `internal/update/systemd_linux.go` | Accès systemd au service Jeehost et vérification de version. |

Build local : `bash scripts/build.sh amd64` ou `bash scripts/build.sh arm64`.
Un simple `go build` conserve les valeurs de développement de `internal/buildinfo`.

La publication sur `main` est automatique **après succès de la CI**, selon
`VERSION`. Pour une nouvelle release demandée, mettre à jour `VERSION` ; GitHub
génère les notes lors de la publication. Pour une correction de
code ou de documentation sans demande de release, ne pas incrémenter la version
systématiquement. Ne pas déplacer un tag déjà publié. Suivre la branche et le
mode de livraison demandés par l’utilisateur.

## Scripts d’installation et documentation

| Chemin | Rôle |
| --- | --- |
| `install.sh` | Installateur Debian du service Jeehost seul. Vérifier les prérequis, conserver les téléchargements bornés du même tag public, le SHA-256 et le contrôle ELF amd64/arm64. Docker et Jeedom restent à la demande sur Debian vierge. |
| `README.md` | Commande Bash pour Debian vierge. Télécharger entièrement le script avant exécution. La commande et le script sont testés dans `.github/tests/test_operational_scripts.py`. |
| `docs/installation.md` | Images Jeedom, installation Debian et première connexion. Orienter les utilisateurs de Luna vers le flasheur avec la variante Jeehost. |
| `docs/services.md`, `docs/lns.md` | Utilisation des services et premiers accès à ChirpStack. |
| `docs/network.md`, `docs/cellular.md`, `docs/hotspot.md` | Configuration réseau, secours 4G et partage Wi-Fi. |
| `docs/maintenance.md`, `docs/automatic-updates.md` | Entretien et mises à jour de Jeehost. |
| `docs/backups.md`, `docs/supervision.md`, `docs/reset.md` | Sauvegardes, pilotage et réinitialisation de Jeedom. |
| `docs/troubleshooting.md` | Diagnostic et réparations depuis Jeehost quand l’interface Jeedom est indisponible. |
| `docs/authentication.md`, `docs/history.md`, `docs/logs.md` | Accès, suivi des ressources et aide au diagnostic. |
| `internal/deploy/testdata/redis-replica.json` | Exemple multi-conteneur validé par `TestServiceExampleManifestIsValid`. |

Le README et `docs/` s’adressent aux utilisateurs débutants : expliquer les
fonctions et les actions dans l’interface, avec des textes courts. Garder les
précautions utiles sur les données et l’accès réseau. Ne pas y ajouter de détails
d’implémentation, de planning, de récapitulatifs de versions ni de notes de release.
Les repères techniques de maintenance restent dans ce fichier et près du code.

Les logos embarqués proviennent de `jeedom/core/core/img` :
`logo-jeedom_Light.png` pour `jeedom-logo.png` et
`logo-jeedom-sans-nom-couleur-512x512.png` pour `jeedom-symbol.png`.
Le vert principal est `#94CA02` ; conserver le contraste des textes et boutons.

`dist/` et le binaire local `jeehost` sont des sorties de compilation ignorées par
Git. Ne pas les ajouter au dépôt.

### Développement de l’interface Vue

`npm --prefix frontend ci --ignore-scripts --no-audit --no-fund`, puis
`npm --prefix frontend run build` vérifie les types avec `vue-tsc --noEmit` puis reconstruit les quatre ressources embarquées.
`npm --prefix frontend run typecheck` lance uniquement la vérification stricte (y compris les imports et paramètres inutilisés) des
sources `.ts`, des composants Vue et de la configuration Vite. Les contrats JSON
partagés sont dans `frontend/src/types/api.ts`, les identifiants DOM des vues dans
`frontend/src/controllers/dom.ts` et les API navigateur/terminal dans `frontend/src/globals.d.ts`.
Effectuer ce build avant `go build` ou `bash scripts/build.sh amd64|arm64` après
une modification frontend. Node et npm ne sont nécessaires qu’au développement ;
la box utilise toujours le seul binaire Go. Les dépendances web et leur lock sont
épinglés. Le thème externe précoce et les ressources xterm restent embarqués séparément.

Les confirmations des contrôleurs utilisent `await confirmAction(message)` ;
inclure le nom de la cible et les conséquences dans le message. Le dialogue natif
Vue garde le focus, place Annuler en premier et restaure le focus à sa fermeture.
Ne pas réintroduire `window.confirm`, ni mettre un secret dans une notification.
`.github/tests/confirmations.mjs` pilote les vrais boutons du dialogue pour les
fixtures navigateur. Ces parcours restent en validation manuelle complète.

Les sélecteurs Hôte → Apparence sont indépendants : Thème (Moderne/Pro) et Mode
d’affichage (Clair/Sombre/Automatique). `jeehost-theme` conserve la préférence locale
existante ; `jeehost-template` enregistre `moderne` ou `pro`. Les deux attributs racine
sont appliqués avant CSS, suivis entre onglets et utilisables sans stockage.
Changer de template ne remonte aucune vue, ne réinitialise aucune saisie et ne
relance aucune lecture API. L’événement `jeehost-theme` redessine aussi les canvas
lorsque le template change. Pro utilise une navigation latérale verticale au-dessus
de 860 px ; garder les flèches haut/bas, le défilement et `aria-orientation` cohérents.
Sur petit écran, les deux templates conservent la navigation basse. Les couleurs
textuelles et de focus sont ajustées pour le contraste ; les actions destructives
restent en contour rouge, leur confirmation utilise un fond rouge.



Les services génériques ont une description enregistrée : ne pas appliquer un
fichier modifié à des conteneurs actifs lors d’une lecture. Retirer puis
réinstaller permet d’adopter la nouvelle description tout en conservant les
volumes. Une reprise réutilise le plan exact et ses images. Les deux images
précédentes de chaque conteneur et les cibles en attente sont protégées du
nettoyage tant que le service reste installé. Le champ `removed` distingue
un retrait d’une création interrompue.
Une réinstallation peut télécharger les images nettoyées et conserve les volumes.
Un volume manquant après préparation exige une intervention explicite.
Les paramètres ordinaires sont publics. Les valeurs de type `secret` restent
dans les plans privés en 0600 et l’environnement Docker, jamais dans les états
web/API. Seule la révélation explicite d’une variable dans la fiche conteneur
retourne sa valeur à la requête initiale authentifiée. Les champs UI secrets sont vides, masqués, omis à la configuration
lorsqu’ils restent vides, puis effacés après succès/fermeture/déconnexion. Une
valeur obligatoire manquante est refusée après fusion sous verrou.
Le Core livre `core/config/jeehost-frp-client.json` et déclare `frp-client`
avec l’identité `owner: core`. Cette identité peut aussi déclarer d’autres services. L’image publique GHCR utilise le réseau hôte,
un utilisateur non privilégié et le certificat du relais embarqué. Le paramètre
historique `ca-file` reste masqué pour conserver la lecture des anciens plans.
Une action `configure` avec `apply_definition: true` adopte le certificat
embarqué en conservant l’identité du service et les paramètres transmis par le Core.
`ServiceParameter.Hidden` est une métadonnée de présentation : le filtre commun
des formulaires l'applique sans branche par service. Pour les services installés,
`Services()` reprend les libellés, `hidden`, `pattern` et le texte d'aide du
catalogue courant pour les paramètres de mêmes identifiant et type, sans
modifier les paramètres privés, les montages ni les plans enregistrés. Un champ
obligatoire caché exige une valeur par défaut utilisable.
`serviceWithParameterMetadata` est partagé avec `ServiceWork` : seule une
configuration explicite, sans plan en attente, adopte les nouvelles règles de
validation dans le plan candidat, après revalidation sous le verrou des tâches.
Ne pas remplacer la spécification Docker enregistrée, les valeurs par défaut,
les choix ni les identifiants privés ; les autres actions gardent le plan existant.
Le secret DNS est un paramètre secret transmis uniquement par environnement.
Le paramètre `relay` accepte de 1 à 16 FQDN séparés par des virgules, avec espaces
facultatifs autour des virgules, transmis intact dans `FRP_RELAY`. Le client
assure la bascule et la conservation du relais actif ; les erreurs TLS, les
refus et les affectations perdues restent bloquants. Mettre à jour les relais
avant l’image multi-relais. Une ancienne installation accepte désormais la liste
dans son formulaire et lors d'une configuration explicite, sans retrait du
service ; les lectures et mises à jour d’image n’écrivent pas cette migration.
`restart_policy` accepte `no`, `on-failure` ou `unless-stopped`. Tous les services
du catalogue, FRP inclus, utilisent le défaut `unless-stopped` : reprise après
crash/reboot et respect d'un arrêt volontaire. Le client FRP gère les pannes avec
backoff et bootstrap conditionnel, sans reprendre une affectation perdue. Un refus
permanent est enregistré dans son état privé : les relances Docker ne retentent
alors aucune connexion. Les plans existants gardent leur politique : retirer puis
réinstaller le service adopte celle du catalogue courant.
Ne pas déduire la publication du tunnel de l'état Running de Docker.
Les descriptions locales de confiance peuvent fixer le point d’entrée, les
permissions NET_ADMIN/SYS_ADMIN, `/dev/net/tun`, un montage de `/` sous `/host` et
la désactivation du HEALTHCHECK ; ces choix sont reconnus à chaque action.
Les métadonnées `web` déclarent un port HTTP interne ; les liens utilisent les
ports réellement observés et ouvrent un nouvel onglet avec noopener/noreferrer.
Une description déjà installée peut recevoir cette métadonnée depuis le
catalogue courant sans réécriture du plan ni modification de ses conteneurs.

Les requêtes `install` et `configure` peuvent fournir `ports`, indexé par
identifiant de conteneur. Une clé remplace ses correspondances éditables ; un
tableau vide les supprime, une clé omise les conserve. Les plans persistants
conservent ces choix. `local_ports` dans le JSON réserve des accès TCP sur
127.0.0.1 ; une publication équivalente sur toutes les interfaces suffit aussi.

Les publications Docker observées ne servent pas à reconnaître un conteneur
géré : une modification des ports hors Jeehost n’est pas un conflit et une
recréation rétablit les correspondances enregistrées. Le contrôle des ports
libres lit les publications réelles des conteneurs en cours d’exécution.

Les cartes de services utilisent toutes `serviceCardFrame` et
`renderServiceFrame` dans `frontend/src/controllers/operations.ts`, y compris les conteneurs externes
et les membres Compose. Les contrôles sont dérivés du catalogue et des capacités,
sans branche de présentation par identifiant de service. L’adaptation MQTT2
fournit le même tableau `containers` et un `setup_hint` lorsque la configuration
préalable est nécessaire. Les descriptions de catalogue ne sont pas affichées
sur les cartes ni dans le dialogue d’installation.

Toutes les actions des cartes passent par `appendServiceAction`. Les liens des
interfaces web sont des icônes seules, sans fond ni bordure, placées dans l'en-tête
à côté de l'état ; conserver leur libellé accessible et leur ouverture dans un
nouvel onglet. Les commandes restent dans l'ordre Démarrer, Arrêter, Redémarrer,
journaux, puis dépliage des conteneurs. Arrêter utilise un fond rouge commun à
tous les services, conteneurs externes et projets Compose. La géométrie des
boutons d'action est commune ; les variantes de couleur ne changent pas leur taille.
Les actions avancées restent dans « Images et configuration », dans l’ordre
Recréer, Mettre à jour, Retirer. Ne pas déduire le placement d’un bouton de la
présence d’un autre bouton ni d’un identifiant de service. L’ordre DOM reste
l’ordre visuel et clavier. `catalog-ui.mjs` et `services-ui.mjs` vérifient ce
rendu dans la validation Chromium manuelle, y compris les services simples et LNS.

Les images des services sont dans l’attribut `title` du nom du conteneur, avec
le digest épinglé lorsqu’il est connu ; ne pas réintroduire de ligne d’image.
`serviceMembersDisclosure` ajoute le même bouton « Conteneurs (N) » aux services
multi-conteneurs et projets Compose. Les membres sont initialement masqués ; le
polling ne réinitialise ni `hidden` ni `aria-expanded`. Les commandes et totaux
du groupe restent visibles. Déplier est une action d’interface locale, sans appel
API ni blocage par le verrou des mutations Docker.

Une contention du verrou d’observation n’est pas une panne Docker : conserver
le dernier relevé et ses mesures avec `observation_busy`, désactiver les actions
et reprendre les relevés après l’opération. Ne jamais convertir cette attente
en alerte rouge ni remplacer un service actif par un bouton Démarrer. Les vraies
erreurs restent visibles. Le cache côté application conserve ce comportement
après rechargement du navigateur.

## Organisation web et matériel

- `#depannage` utilise `/api/v1/jeedom/rescue` en session humaine. Les interventions
  passent par le verrou des tâches. Une réparation de fichiers interrompue garde
  son plan dans `host_change.repair`. Seul le retour arrière peut le lever.
  La restauration locale reprend le plan de remplacement d’image existant.
  Pour réinstaller le Core, lire sa version dans le volume. La version envoyée par le client sert uniquement à détecter une confirmation périmée.
  Si l’image ne correspond pas, vérifier la même version dans l’archive
  officielle avant l’arrêt. Monter la source en lecture seule et inclure
  les deux fichiers Composer dans le retour arrière avec `vendor`.
- Accueil contient Jeedom, ses images et données ; Services contient Docker et
  son stockage ; Hôte contient le système, ses réglages et les mises à jour de
  Jeehost. `#historique` affiche les métriques ; `#evenements` garde
  les opérations.
- `GET /api/v1/host/hardware` est une lecture privée à la demande, autorisée en
  observation seule. Aucun inventaire USB ou disque physique dans le polling.
  Les valeurs absentes restent indisponibles ; les ports USB sont ceux de sysfs.
- Smart et Atlas utilisent les marqueurs firmware de `jeedom/core`, fonction
  `getHardwareName` ; une carte Odroid/Rockchip générique ne prouve pas la box.
  L’affichage Luna réutilise la qualification du bouton de récupération.
- La validation manuelle complète vérifie aussi la fiche matériel et les changements
  de pages avec `host-ui.mjs`, `ui.mjs` et `images-ui.mjs` sur Chromium.

## Authentification et console

- Le web humain exige une session PAM root sur toutes les routes privées, y compris
  sauvegardes et montée WebSocket. Les fichiers de connexion, la santé sans détails
  et le certificat public restent accessibles. Ne jamais accepter la clé API
  machine comme session humaine ni exposer une commande shell dans cette API.
- Avant de servir les clients, le démarrage standard appelle
  `auth.Manager.RetireFactoryPassword` uniquement avec une récupération Luna
  opérationnelle. PAM vérifie le mot de passe usine et le revérifie pour le
  remplacer ; pas de reset privilégié. Secret aléatoire jamais exposé ni persisté,
  sessions révoquées ; un compte personnalisé/verrouillé est préservé. Les erreurs
  sont journalisées sans secret et ne désactivent pas la récupération physique.
- Une connexion au mot de passe usine ouvre seulement une session de changement
  de mot de passe. La restriction est persistée et imposée dans le garde HTTP,
  y compris pour les GET privés et WebSocket ; ne pas la limiter à l'interface.
  `IsFactoryPassword` reconnaît `Mjeedom96` et `jeedom`, également refusés comme
  nouveau mot de passe. Le retrait au démarrage Luna teste ces deux valeurs
  uniquement avec une récupération physique opérationnelle. Le schéma de
  sessions 3 invalide les anciennes sessions, dont celles ouvertes avec `jeedom`
  avant l'ajout de sa restriction ; une nouvelle authentification est nécessaire.
- Les routes publiques de récupération physique utilisent leur propre cookie
  Secure/HttpOnly et leur jeton CSRF. Ne jamais y accepter une session web ou une
  clé machine comme preuve d'appui. La route bouton exige le socket Unix root,
  même lorsqu'une session web valide est fournie. Les demandes ne sont pas persistées.
  Une demande terminée sans usage (expiration, annulation, autorisation non
  consommée) bloque toute nouvelle demande, quel que soit le client, pendant le
  double de sa durée d'attente : un hôte du LAN ne peut pas garder une demande
  ouverte en permanence. Création, approbation et remplacement sont journalisés
  sans jeton ni mot de passe.
- Le compatible exact `jeedom,luna` identifie l’image Debian native pour la 4G, la batterie et l’anneau.
  La récupération native exige en plus un lecteur ouvert sur gpio-keys. Seul un
  appui bref entièrement postérieur à la demande est admissible. L’anneau est violet fixe
  pendant cette attente. Dans `internal/luna/input_linux.go`, le relâchement sélectionne
  la tâche hôte de redémarrage (5 à moins de 10 s) ou d’arrêt (10 à moins de 30 s).
  Après 30 s ou perte du flux physique, le geste est annulé. Les indications temporaires
  de l’anneau préservent le dernier état de supervision et la progression du téléchargement.
  Sur le firmware d’usine, la détection automatique exige le modèle RK3328 EVB et les deux valeurs `compatible` relevées,
  plus l'empreinte exacte du script constructeur Luna connu. Les propriétés Rockchip
  sont génériques et ne suffisent jamais seules. Le profil root explicite reste
  disponible ; un profil présent invalide/non sûr interdit le repli automatique.
  Le script de référence dans `internal/luna/testdata` n'est jamais exécuté en test.
  La qualification des événements et du parcours physique sur box reste à réaliser.
- Les mutations des clés SSH exigent une réauthentification PAM et un verrou
  dédié. Ne pas modifier la configuration sshd, enregistrer de clé privée,
  importer d'options authorized_keys ou supprimer des clés gérées hors Jeehost.
  Le parcours `.github/tests/access-ui.mjs` complète `auth-ui.mjs` avec les cas
  mot de passe usine, récupération et téléchargement/import/suppression de clés.
- Aucun port HTTP distinct : le port web existant redirige uniquement les accès
  HTTP GET/HEAD vers HTTPS. `web.AllowedHost` partage la validation Host avec le
  garde HTTPS ; ne pas utiliser les en-têtes Forwarded pour construire la cible.
  Ne jamais ouvrir le port 80 réservé à Jeedom ni traiter de connexion en clair.
  Les clients et tests systemd locaux utilisent le socket root, ou une vraie session
  HTTPS ; ne jamais ajouter de désactivation de l’authentification en production.
- Les cookies sont Secure/HttpOnly/SameSite Strict. Les fichiers privés
  `web-sessions.json` et `tls/identity.json` dans le state-dir sont en 0600.
  Les sessions sont hachées au stockage, liées à la machine et invalidées lors
  d’un changement du fichier shadow. Un redémarrage de Jeehost conserve leur échéance.
- PAM s’exécute via la commande interne `_pam` avec un protocole JSON stdin borné,
  uniquement pour root. Ne jamais placer les secrets dans argv, env, tâches ou logs.
  La politique `/etc/pam.d/jeehost` existante est conservée. Le compte root n’est
  jamais activé implicitement.
- Le terminal est local, ouvert seulement au premier accès à Console, réutilisé
  entre onglets, fermé à la révocation, à l’expiration ou à la fermeture de la page.
  Une console par session, quatre par serveur ; blocs de sortie acquittés après
  rendu xterm et 2 000 lignes de défilement navigateur. Aucun historique Jeehost.
- `.github/tests/auth-ui.mjs` utilise le vrai serveur TLS/session/PTY avec une
  fixture PAM factice distincte du binaire distribué. Ce parcours ordinateur/mobile
  fait partie de la validation complète manuelle, comme les autres parcours navigateur.
  `docs/authentication.md` décrit le parcours utilisateur de connexion et de récupération.

## Historique des métriques

- `internal/metrics/store.go` persiste les relevés dans `/var/lib/jeehost/metrics/`,
  toutes les cinq minutes, au plus 288 fichiers privés de 256 000 octets chacun.
  La borne inclut un temporaire atomique : moins de 74 Mo, donc moins de 100 Mo.
  Aucun WAL ni historique secondaire. Un relevé trop grand est refusé avant écriture.
- `internal/app/metrics.go` réutilise les observations brutes : hôte, Jeedom,
  services du catalogue et projets Compose regroupés. Ne pas historiser le cache
  UI conservé pendant un verrou. Un membre manquant invalide le total concerné ;
  seul un conteneur observé arrêté vaut zéro. Les volumes sont déjà dédupliqués.
  Les débits RX/TX des interfaces du rapport réseau sont ajoutés
  au même relevé borné, sans sondage supplémentaire. Un débit ancien, futur,
  absent ou une interface déconnectée donne une lacune ; zéro reste une mesure.
  L’observation de l’hôte lit aussi la capacité sysfs de la batterie Luna et
  conserve les valeurs valides dans le même relevé.
- La purge tourne au démarrage et aux échéances via la boucle existante, même
  sans navigateur ou pendant un défaut Docker. Chaque lecture/écriture purge
  aussi les relevés expirés et ceux devenus futurs après un recul d’horloge.
- `internal/web/metrics.go` expose `GET /api/v1/metrics?target=…` sur le web privé,
  et `internal/integration/metrics.go` expose la même lecture sur l’API machine
  authentifiée pour Core UI. Les deux lisent le même stockage, sans renouveler
  l’activité de collecte.
- `frontend/src/controllers/metrics.ts` utilise uPlot embarqué pour les trois
  graphiques de ressources et les courbes RX/TX par interface de la cible Hôte.
  Les séries réseau sont alignées sur les points de ressources, y compris les
  anciens relevés sans réseau et les interfaces disparues. Le repère temporel est
  commun ; inspection par survol, appui ou flèches sur un graphique.
  Requête au plus par minute uniquement dans l’onglet visible ; annulation à la
  sortie, au masquage et à la déconnexion. Aucune archive dans le navigateur.
- `.github/tests/metrics-ui.mjs` valide graphiques, RX/TX, migration, trous, vrais
  zéros, regroupement, inspection par survol/appui/clavier, erreurs/reprise et
  mobile ; il fait partie de la validation complète manuelle.
- `docs/history.md` décrit les unités, la conservation et les limites du disque.

## Mises à jour automatiques

Les automatismes des images Docker sont distincts de ceux du binaire Jeehost.
`RunImageUpdates` fonctionne sans navigateur, après READY : contrôle global toutes
les six heures, nouvelle tentative après une heure en cas d’erreur. Les politiques
restent désactivées par défaut, heure hôte 03:00 et attente 48 h, indépendantes
pour Jeedom, chaque service du catalogue, chaque conteneur indépendant et chaque
projet Compose. L’ancienneté commence au premier relevé du même ensemble de
manifestes de plateforme et de la même identité installée ; un changement remet
le délai à zéro. Ne jamais comparer les seuls index multi-architectures.
Les cartes affichent seulement un résumé et un bouton Configurer ; un dialogue
commun reprend les champs et actions existants, sans écraser les saisies pendant
le polling. Annuler, fermer ou changer de session abandonne les modifications.
Un remplacement manuel rend l’ancien relevé obsolète : le statut web réconcilie
les digests connus avec la sélection persistée sans Docker ni registre. Une
sélection identique au dernier manifeste est courante ; sinon `stale` est neutre,
sans fausse erreur. Les vraies erreurs du registre sur une identité inchangée
restent visibles. Ce rendu ne réécrit jamais le cache du planificateur.
Les nouveaux fichiers ont leur propre schéma strict : aucune réécriture des états
historiques. Une politique illisible suspend les mutations automatiques.

Les tâches planifiées respectent le verrou, les arrêts volontaires, les plans en
attente, la migration réseau, une confirmation réseau et le worker Jeehost. La
fenêtre de démarrage est de dix minutes dans le fuseau de l’hôte ; les services
admissibles sont traités dans une seule tâche, un par un, même si un téléchargement
dépasse cette fenêtre. Revalider le registre sous verrou puis figer les seuls
digests ayant attendu le délai via `resolveUpdateImage`, sans changer les tags
suivis. Le chemin Jeedom impose `direct`, sans sauvegarde ni reset.
Bloquer durablement l’empreinte avant téléchargement : échec/interruption ne
retente jamais cette image sans intervention manuelle. Les paramètres, secrets
et spécifications Docker ne figurent jamais dans le cache public des contrôles.

Compose garde ses fichiers d’origine. Les seuls services sélectionnés reçoivent
un fichier privé de surcharge avec leurs digests et le label de référence suivie.
Conserver ce fichier après l’action : son chemin est mémorisé dans les labels
Compose. Exclure uniquement ce chemin Jeehost connu de la prochaine lecture de la
configuration d’origine ; ne pas suivre son digest comme tag et ne pas effacer
le fichier tant que des conteneurs le référencent. Les tests utilisent des
moteurs/commandes simulés ; les parcours navigateur restent manuels.

- La boucle dédiée démarre après READY et ne dépend pas du navigateur. Le boot ID
  Linux et la prochaine échéance sont persistés ; un redémarrage de Jeehost seul
  ne recrée pas le contrôle de boot. Le délai initial est de cinq minutes, puis
  les contrôles reviennent chaque sept jours (reprise réseau après une heure).
- Utiliser le worker systemd existant, le verrou commun et les tâches ; ne pas
  relancer Jeehost depuis sa propre unité. La préférence bêta suspend les mises à
  jour automatiques sans changer de canal ni installer de préversion.
- Le worker revalide activation, canal stable, cible, date de publication et
  blocage avant téléchargement, puis avant remplacement. La version est bloquée
  durablement AVANT le remplacement ; seule une installation réussie lève le
  blocage de cette tentative. Un crash ou un rollback laisse la protection active.
- Le fichier de politique reste séparé des anciens états ; erreur de lecture ou
  schéma invalide suspend les automatismes. Les réglages automatiques restent
  privés au web root, protégés par CSRF et le verrou commun.


## Priorités Internet et hotspot

- `internal/netprobe/probe_linux.go` lie les requêtes DNS et HTTPS à l’interface testée. Les priorités Ethernet/Wi-Fi restent vérifiées en IPv4. La 4G accepte IPv4 ou IPv6 et utilise les DNS des deux familles. Ne jamais valider un accès à travers un autre.
- Les lectures de plusieurs propriétés d’un profil passent par `nmProfile`, en une commande sans secrets. Garder les noms des propriétés et rejeter toute réponse incomplète : un champ absent n’est pas une route vide. Ne pas mémoriser les profils entre les contrôles ; les changements externes doivent être revérifiés.
- `internal/network/priority_settings.go` lit les quatre priorités IPv4/IPv6 réellement appliquées via `GetAppliedConnection` et le JSON typé de `busctl` (fourni par systemd), sans secrets ni état persistant. La route IPv4 active reste contrôlée séparément. Ne pas utiliser les réglages du profil enregistré ni un cache RAM comme preuve : un redémarrage de Jeehost ne crée aucune tâche si les valeurs sont déjà correctes ; une dérive DNS seule reste corrigée. Une lecture incomplète/incohérente bloque la décision sans écriture ni faux secours 4G.
- `internal/network/priority.go` choisit Ethernet puis Wi-Fi client ; la 4G consomme le même résultat par `PrimaryInternet`. La boucle réseau reste indépendante du navigateur et fonctionne sans modem. Les changements passent par les tâches/verrous, uniquement après préparation NM ; `device modify` ajuste les métriques/DNS en mémoire sans réécrire les profils. Conserver trois échecs/deux minutes de retour stable et reconnaître les reconnexions. Les profils/routages complexes restent protégés. Avant une mutation de priorité, relire l’inventaire et les générations sous verrou ; une erreur d’écriture doit aussi apparaître dans le rapport consommé par la 4G.
- `internal/network/hotspot.go` détecte AP/WPA2 via NM, sur tout matériel admissible sans branche Luna. Installation opt-in de `dnsmasq-base`/`nftables` par le mainteneur APT commun ; aucune installation au relevé. La création exige l’absence de profil Wi-Fi client actif OU en autoconnect, sur toutes les radios. Le bouton explicite désactive leurs reconnexions sans supprimer les réglages. Toute connexion Wi-Fi client est refusée tant qu’un hotspot est activé.
- `internal/network/hotspot_radio.go` isole les seules interfaces partageant le chemin physique `phy80211` du hotspot, avant son activation. `network-hotspot-radio.json` conserve les états managed initiaux ; `96-jeehost-hotspot-radio.conf` empêche leurs scans après reboot. Recharger uniquement la configuration NM, sans redémarrage. La transaction porte le retour avant/après ; arrêt et rollback restaurent les états initiaux, y compris non géré. Le moniteur adopte les hotspots existants et répare les interruptions sans tâche répétée à l’état stable. Ne pas modifier une autre radio, un matériel remplacé ou une configuration éditée par un tiers. Les journaux réseau incluent le supplicant et ses instances.
- Les actions `hotspot`, `hotspot-stop`, `wifi-disable` utilisent la transaction réseau existante et sa reprise. La première activation du hotspot est conservée sans confirmation uniquement après contrôle du profil actif et de son IPv4. Un changement de SSID/clé conserve l’ancien profil pour restauration et exige une confirmation ; arrêt et désactivation client gardent aussi leur confirmation. Les 120 secondes commencent après application, distinctes des 90 secondes d’activation NM. Les anciennes valeurs autoconnect/connexions actives sont privées et persistées avant mutation. Confirmation possible depuis Ethernet ou la CLI locale. SSID/clé dans un keyfile 0600 ; jamais de clé dans argv, rapports publics, tâches ou logs.
- `internal/network/hotspot_firewall.go` ajoute deux sauts précis dans `DOCKER-USER` vers une chaîne privée `JEEHOST-HS-*`, limitée au sous-réseau/interface du hotspot. Le match `state` évite de dépendre de `xt_comment`/`xt_conntrack` sur les noyaux embarqués ; la chaîne et ses règles sont retirées sans flush. Les anciennes règles à commentaire sont migrées uniquement si leur marqueur de propriété exact est présent. Ne jamais vider les règles, modifier une politique globale ou réécrire la configuration Docker. Un contrôle interrompu ne vaut pas un pare-feu prêt. Retirer les règles à l’arrêt/rollback et réparer les règles manquantes après reboot/Docker. NetworkManager reste responsable du DHCP/DNS/NAT.
- `frontend/src/controllers/operations.ts` affiche les capacités, dépendances manquantes, blocage Wi-Fi et confirmation. Distinguer application et attente de confirmation, puis rafraîchir après une tâche réseau terminée ; le `checked_at` d’un relevé empêche le cache d’écraser un état plus récent, mais la transaction en attente reste toujours lue en direct. Les mots de passe sont effacés après soumission, sortie de Réseau ou déconnexion ; le polling préserve la saisie. Le parcours manuel `cellular-ui.mjs` couvre aussi le hotspot sur ordinateur/mobile. Maintenir la CI automatique courte ; ne pas y ajouter les parcours navigateur ni de qualification matérielle.
- Le hotspot propose WPA2 (`wpa-psk`, PMF désactivé) et WPA3 (`sae`, PMF requis), avec RSN/CCMP ; aucun repli silencieux. La sécurité est relue dans le profil public, jamais la clé. Toutes les priorités `connection.autoconnect-priority` doivent rester dans -999..999 ; Jeehost utilise 999. La lecture terse NM conserve les espaces des SSID.
- Le choix WPA3 du hotspot exige `wpa_supplicant >= 2.10` (correctif SAE du mode AP absent en 2.9) ; une version absente ou illisible le masque aussi. `wpa3_available`/`wpa3_reason` décrivent cette restriction sans bloquer WPA2 ni changer un profil WPA3 existant. La même condition est revérifiée côté serveur avant lecture de la clé et mutation. La compatibilité matérielle reste à qualifier ; ne pas appliquer ce seuil au Wi-Fi client ni installer un paquet automatiquement.
- `internal/network/keyfile_integration_test.go`, `.github/tests/nm-keyfiles.py` et `check-nm-keyfiles.sh` valident hors ligne les profils générés avec libnm Debian 11/12/13. Cette qualification reste exclusivement manuelle (`full_validation`). Relever les paramètres relus : un parseur peut remplacer une valeur invalide par un défaut sans faire échouer `verify()`.
- `docs/hotspot.md` documente le parcours et les limites : capacités déclarées par le pilote, partage IPv4, forfait 4G et qualification réelle encore nécessaire.
- Le hotspot utilise un seul formulaire dans le résumé, sans fond coloré : les valeurs passent en champs au même emplacement, puis Annuler restaure la lecture seule. Ne pas réafficher un deuxième formulaire ni un compteur de clients dans la configuration ; le seul compteur est dans la carte Connexions. La confirmation réseau/hotspot est globale, avant les onglets, avec décompte actif quel que soit l’onglet. Ne pas proposer de lien Réseau dans la confirmation du hotspot ; conserver le lien vers une nouvelle IP pour les autres changements.
- Le web root peut révéler la clé enregistrée via `POST /api/v1/hotspot/password`, avec session/CSRF et UUID du profil affiché. La lecture utilise `nmcli --show-secrets` sous verrou partagé pour le seul hotspot possédé et activé, jamais le polling, l’API machine, une tâche ou un journal. La clé reste dans le keyfile NM 0600, sans copie persistée par Jeehost. Un champ vide lors d’une modification conserve cette clé sous verrou après revalidation ; une création sans clé est refusée avant mutation et un changement WPA2/WPA3 revérifie sa compatibilité. Le navigateur ne lit la clé qu’au clic, l’efface au masquage/sortie/déconnexion/masquage de page/changement de profil et ignore les réponses tardives. Les réglages Wi-Fi sont dans le panneau de l’interface ; les interfaces du hotspot et de sa radio partagée sont exclues du sélecteur IP/DNS.
- Le hotspot est exclu du compteur des connexions Internet ; sa carte indique Hotspot sans DNS/signal client. Le compteur des clients utilise les seules stations `iw` associées (drapeaux négatifs exclus), jamais les seuls baux/voisins. Les baux DHCP NM non expirés complètent nom/IP, les voisins fournissent une IP de repli sur cette interface uniquement. Une lecture indisponible ne vaut pas zéro et ne désactive pas le hotspot ; `iw` s’installe opt-in avec les dépendances existantes. Aucun scan, DNS inverse, stockage ni nouvelle boucle. Le dialogue suit les observations existantes et efface ses lignes à la fermeture/déconnexion. Le parcours manuel `cellular-ui.mjs` couvre carte, compteur, tableau, données manquantes, erreur et mobile sans ajout à la CI automatique.
- `internal/network/hotspot_dhcp.go` gère les réservations MAC/IPv4 via le dnsmasq partagé de NetworkManager. Les règles sont limitées à l’interface et au sous-réseau, désactivées à l’arrêt et restaurées avant la réactivation lors d’un retour arrière. Le formulaire de modification et le dialogue des clients utilisent la transaction réseau existante.


## Vérification réseau et supervision

- `internal/network/ready.go` vérifie le profil candidat actif et son IPv4 utilisable après l’application IP/Wi-Fi. Le délai de confirmation commence ensuite ; `applied_at` et `expected_ip` sont publics, sans secret. Un échec conserve le retour transactionnel. Les profils IPv4 créés/modifiés explicitement exigent `may-fail=false` ; ne pas changer les profils importés pendant la migration sans décision explicite.
- Le navigateur actualise le relevé après application et fin de tâche, avec une seule lecture en vol et annulation lors d’une nouvelle action, du masquage ou de la fermeture de session. Ne pas autoriser la confirmation IP/Wi-Fi tant que la carte n’affiche pas l’adresse vérifiée après `applied_at`. Le polling ne doit pas effacer une erreur HTTP ni laisser une tâche de priorité/pare-feu masquer une action utilisateur.
- `deploy.Manager.SupervisionError` expose le dernier échec de précondition, même sans tâche créée. `Diagnostic` déduplique ces erreurs et les blocages passifs. Les tâches Jeedom et `api-boot-rotate` rejoignent le journal commun dans `internal/app/network_logs.go`. Ne pas consommer de tentative pour un inventaire impossible ni contourner un conflit d’identité pour relancer.
- La 4G ne considère que l’état NM `activated` du profil possédé, distinct de `activating`. Tester Internet sur l’interface IP du modem pendant le secours et après reconnexion. Un rafraîchissement ne doit pas transformer une erreur en secours actif ni réintroduire un diagnostic déjà résolu. Aucun essai PIN supplémentaire en cas d’échec.
- `internal/cellular/recovery_linux.go` traite un profil toujours activé sans Internet après trois contrôles consécutifs. Seul le profil possédé est reconnecté, sous tâches/verrou, au plus trois fois avec délais de deux puis quatre minutes. Le budget et l’intention sont persistés avant déconnexion dans `cellular-recovery.json`, y compris si la réactivation échoue. SIM identique et déjà déverrouillée exigée avant/après déconnexion ; aucune commande PIN ni alimentation matérielle dans ce chemin. Dix minutes de contrôles Internet continus (aucune lacune de plus de 90 s), ou un enregistrement explicite réussi, réarment le budget. La CI reste courte ; les tests utilisent des commandes simulées.
- L’installation CLI avertit localement si root est verrouillé/sans mot de passe et propose `sudo passwd root` sans modifier le compte. Ne jamais exposer cet inventaire via une route publique ; la page de connexion et les guides expliquent seulement la distinction root/utilisateur sudo.
- `.github/tests/final-review-ui.mjs` couvre la confirmation avant/après un relevé frais, les erreurs persistantes, les tâches automatiques, les diagnostics de supervision, la lecture 4G, la session et le mobile. Ce parcours appartient à la validation complète manuelle ; conserver la CI automatique courte.
- `internal/network/hotspot_diagnostics.go` déduplique les alertes réseau sans modifier l’état du secours 4G. Exposer les erreurs du hotspot dans `hotspot.error` et celles du Wi-Fi Luna dans `wifi_warning`. Ne jamais les écrire dans `PriorityReport.Error`, qui pilote les décisions du secours 4G. Un diagnostic ne bloque pas l’accès aux commandes permettant de corriger le hotspot.


Le bouton info Jeedom et ceux des conteneurs Services ouvrent le même dialogue de configuration. Les membres des groupes gardent leur propre bouton ; aucun bouton pour un groupe abstrait ni un conteneur sans ID Docker. La lecture se fait uniquement au clic ou à l’actualisation explicite, y compris pour un conteneur arrêté ou modifié hors Jeehost. Ne pas publier un inspect brut : `ContainerDetails` définit les seuls champs autorisés. Les noms/index des variables et leur caractère vide sont publics dans cette seule fiche privée ; toutes les valeurs non vides sont masquées, sans heuristique de nom. `POST /api/v1/containers/{id}/environment/reveal` exige session web/CSRF et revalide ID/index/nom sous verrou partagé avec cinq secondes de délai. Elle ne retourne que la valeur choisie, sans cache, tâche, journal ni API machine. Masquer efface la valeur ; une nouvelle révélation la relit. Actualiser, fermer, masquer la page ou changer de session annule les lectures et efface les valeurs ; les réponses tardives sont ignorées. Le parcours manuel `container-info-ui.mjs` couvre Jeedom, services simples/multiples et Compose, révélation/masquage, mobile, erreur/reprise, sélection de l’ID courant et déconnexion.

## Images système et EEPROM Raspberry Pi

- Les images système n'embarquent aucune image Docker Jeedom. Leur unité de
  premier démarrage appelle `jeehost install full`, qui résout le registre,
  télécharge l'image et crée/démarre le déploiement normal sans navigateur.
  Aucun fichier de déclaration locale n'est consulté. `legacy_image.go` conserve
  seulement la lecture des identités déjà enregistrées par les anciennes versions,
  pour ne pas casser leurs conteneurs, reprises et mises à jour.
- `internal/eeprom/` détecte les Raspberry à partir du Device Tree et pilote
  uniquement la préparation différée via l'outil officiel. `eeprom.json` dans le
  state-dir conserve contrôles, fraîcheur APT, intention, boot Linux et cible.
  `internal/provision/eeprom_linux.go` partage distribution, délais et verrous
  APT ; seul `rpi-eeprom` et ses dépendances peuvent être actualisés.
- `internal/web/eeprom.go` expose les deux POST web privés avec session/CSRF et
  tâches communes. Le statut est passif ; la boucle démarre après READY et
  recontrôle au démarrage puis toutes les 24 h, sans navigateur. APT frais est
  réutilisé lors d'un redémarrage du service ; les contrôles manuels l'actualisent.
  Les versions de l'outil sont qualifiées par leurs options `-m` / `-j` et leur
  protocole structuré (0 courant, 1 disponible, 2 échec, 3 figé). Ne pas analyser
  les dates humaines pour conclure qu'un firmware est à jour.
- `guard_linux.go` protège aussi les invocations systemd par les scripts APT :
  masque temporaire runtime possédé et intention persistée, restauration après
  interruption. Ne jamais lever un masque administrateur. L'environnement seul
  ne suffit pas : le fichier defaults du système le remplace et un service
  systemd n'hérite pas de celui d'APT. Toute configuration qui force un flashage
  immédiat, downgrade ou hook non garanti bloque l'action.
- L'EEPROM ne passe pas par la maintenance qui arrête Jeedom. Les configurations
  actives sont vérifiées dans l'image préparée puis après reboot. Un résultat
  n'est réussi qu'après relecture réelle de la cible ; conserver une erreur pour
  les préparations externes dont la cible reste inconnue. Les tests injectent
  toutes les commandes et chemins, sans flashage ni reboot.
- `.github/tests/eeprom-ui.mjs` est le parcours manuel ordinateur/mobile de la
  carte, des protections, des états inconnus/périmés et du redémarrage existant.
  Il reste hors de la CI automatique courte. Qualifier sur Pi 4 B et Pi 5 réels
  (SD et supports USB/NVMe), Debian/Raspberry Pi OS 12 et 13 : versions anciennes
  et récentes des outils, restauration après coupure du processus, fichiers
  préparés par le système, bootloader actif, BOOT_ORDER et canal avant/après.
