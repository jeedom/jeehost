# Jeego

Jeego est un projet de gestionnaire d'installation et de supervision de Jeedom
sous Docker, écrit en Go pour les machines Debian dédiées à Jeedom.

L'objectif est de copier un binaire, puis de lancer l'une de ces commandes :

```bash
sudo ./jeego install service
sudo ./jeego install full
```

La première installe et démarre Jeego comme service système. La seconde prépare
aussi les prérequis, installe Docker si nécessaire et déploie Jeedom.
L’interface web utilise **HTTPS sur le port 81**, configurable, avec connexion
PAM au compte root Debian et sessions de 24 h. Le certificat local est propre à
chaque box ; il peut être approuvé sur les appareils ou remplacé par un certificat
personnel. L’onglet **Console** ouvre un terminal root interactif après connexion.
Voir le [guide d’authentification et HTTPS](docs/authentication.md).

Après une mise à jour depuis 0.15, ouvrir explicitement `https://IP:81` :
l’ancienne adresse HTTP ne fonctionne plus.

Les services associés sont décrits en JSON : catalogue embarqué
Mosquitto, Redis, LNS (ChirpStack), ZeroTier, Cloudflared et VS Code (code-server),
extensions locales dans `/etc/jeego/services.d`, un ou plusieurs conteneurs et
formulaires de configuration communs à l’interface et à l’API. Voir le
[format des descriptions de service](docs/services.md).

**Version : `0.24.6`, publiée sur le canal stable après validation de la CI.**
La [0.24.6](docs/releases/v0.24.6.md) permet de modifier les réglages du hotspot
directement dans leur résumé, sans fond vert ni compteur de clients répété.
La confirmation d’accès est placée en haut de l’interface, sur tous les onglets.

La [0.24.5](docs/releases/v0.24.5.md) réserve le WPA3 du hotspot aux versions
de wpa_supplicant corrigées (2.10 ou ultérieures), explique le choix WPA2 sur
les systèmes anciens et facilite la consultation/conservation de la clé Wi-Fi.
La [0.24.4](docs/releases/v0.24.4.md) protège le hotspot des scans des interfaces
qui partagent sa radio physique, conserve cette protection après reboot et ajoute
les événements wpa_supplicant aux journaux réseau.
La [0.24.3](docs/releases/v0.24.3.md) distingue le hotspot des connexions
Internet et affiche ses clients connectés avec leur nom, adresse MAC et IP.

La [0.24.2](docs/releases/v0.24.2.md) renforce la compatibilité NetworkManager
et le partage Docker sur les noyaux embarqués, ajoute le choix WPA2/WPA3 du
hotspot et retire la version figée du pied de page.

La [0.24.1](docs/releases/v0.24.1.md) corrige la reprise d’un Jeedom arrêté,
fiabilise l’activation du hotspot et supprime la confirmation de sa première
configuration. Les modifications du nom ou de la clé gardent leur retour automatique.

La [0.24.0](docs/releases/v0.24.0.md) consolide les lectures NetworkManager,
réduit les commandes de surveillance et évite de redécoder le catalogue embarqué
des services à chaque relevé.

La [0.23.0](docs/releases/v0.23.0.md) sélectionne automatiquement Ethernet, puis
Wi-Fi, puis 4G, et ajoute un hotspot Wi-Fi sur les systèmes compatibles, avec
installation des dépendances depuis l’interface. Voir le [guide du hotspot](docs/hotspot.md).

La [0.22.4](docs/releases/v0.22.4.md) allège la CI automatique et harmonise les commandes des services.

La [0.22.3](docs/releases/v0.22.3.md) corrige le bouton d’allumage du modem déjà
reconnu, préserve les profils Ethernet pendant la migration NetworkManager et
allège l’inventaire des gestionnaires réseau.

La [0.22.2](docs/releases/v0.22.2.md) corrige le blocage « état des gestionnaires
réseau indisponible » sur les systèmes possédant des modèles de services systemd.

La [0.22.1](docs/releases/v0.22.1.md) harmonise l’ordre des boutons des services
simples, multi-conteneurs et Compose avec un placement commun des actions.

La [0.22.0](docs/releases/v0.22.0.md) ajoute le secours Internet 4G, la gestion
réseau par NetworkManager uniquement avec installation à la demande et annonce
du besoin de redémarrage, ainsi que la source de logs **Réseau et secours 4G**.
Les mises à jour automatiques restent disponibles dans Hôte ; voir
[leur fonctionnement et leurs limites](docs/automatic-updates.md).

La [0.20.0](docs/releases/v0.20.0.md) ajoute ZeroTier, Cloudflared et VS Code
au catalogue Docker, les liens des interfaces web dans un nouvel onglet et
l’export ZIP des journaux Jeego/Jeedom avec masquage et limite de 5 Mo par fichier.

La [0.19.1](docs/releases/v0.19.1.md) ajoute les courbes de débits réseau par
interface (entrant/sortant), compacte la fiche hôte et retire la barre Relevé.
La connexion à l’interface est réservée au compte **root**.

La [0.19](docs/releases/v0.19.0.md) ajoute **Historique** : courbes CPU, RAM et disque
sur 24 h pour l’hôte, Jeedom et les services regroupés. Les relevés sont conservés
après redémarrage, toutes les cinq minutes, sans dépasser 100 Mo. Les opérations
restent dans **Événements**. Voir le [fonctionnement de l’historique](docs/history.md).

La [0.18](docs/releases/v0.18.0.md) remplace automatiquement le mot de passe
usine au démarrage d’une Luna avec récupération physique opérationnelle. Elle
ajoute le type de machine et sa fiche matérielle dans **Hôte → Info**.
**Accueil** rassemble Jeedom, son image, ses sauvegardes et ses accès ; **Services**
rassemble les conteneurs, le moteur Docker et son nettoyage ; **Hôte** regroupe
le système, les réglages, HTTPS et les mises à jour système/Jeego. **Événements**
contient les opérations ; **Historique** affiche désormais les métriques.

La 0.17 impose le remplacement du mot de passe usine et ajoute la gestion des
clés SSH, la récupération physique sur Luna reconnue et les débits réseau RX/TX.
Sans navigateur actif, les relevés CPU/RAM, Docker et réseau passent à cinq
minutes ; la supervision Jeedom et le retour réseau restent actifs à leur cadence.
Voir les [notes de version](docs/releases/v0.17.0.md), notamment la qualification
encore nécessaire du parcours bouton sur une Luna réelle.
La [0.17.1](docs/releases/v0.17.1.md) corrige la copie des mots de passe sous Safari.
L'installation Docker/Jeedom, la mise à jour du gestionnaire, la supervision et
la maintenance de l'image et de l'hôte sont implémentées en CLI et dans le web.
La 0.4 ajoute la comparaison des manifestes par plateforme, le remplacement
contrôlé de l'image avec ses volumes existants, la recréation forcée et les
mises à jour APT séparées. Une opération interrompue est reprise explicitement
sur son plan enregistré, sans retour automatique vers une ancienne MariaDB.
La qualification matérielle et la matrice Debian/architecture restent à compléter.
La 0.4.1 distingue la reprise après reboot de l’hôte des récupérations après
panne : un démarrage après reboot ne consomme plus de tentative de récupération.
La 0.4.2 organise le web en **Accueil**, **Hôte** et **Historique**, avec le vert
et les logos Jeedom embarqués. L’onglet Hôte affiche les ressources de toute la
machine ; les mesures du conteneur Jeedom restent sur l’accueil.
La 0.5 ajoute le reset confirmé de Jeedom, avec conservation du digest actif et
reprise après interruption sans nouvel effacement des volumes déjà recréés.
Voir le [guide de réinitialisation](docs/reset-0.5.md).
La 0.6 ajoute l’onglet **Réseau** : IPv4 DHCP/fixe avec passerelle et DNS,
ainsi que le Wi-Fi sur tout hôte équipé et géré par NetworkManager (depuis 0.6.1). Les changements sont confirmés sous
120 secondes ou rétablis automatiquement, y compris après interruption.
Jeego utilise NetworkManager uniquement, avec installation
explicite, migration des configurations simples et blocage des gestionnaires
concurrents. Le besoin de redémarrage est affiché ; la qualification réelle reste à faire. Voir le [guide réseau](docs/network-0.6.md).

La version 0.22 ajoute **Réseau → Secours 4G**, générique pour les
modems reconnus par ModemManager, avec NetworkManager opérationnel. Les dépendances
s’installent au clic, puis le formulaire configure APN/PIN et la bascule Internet
automatique. Aucun gestionnaire réseau n’est installé ni migré implicitement.
Voir le [guide 4G et ses prérequis](docs/cellular.md) ; la qualification matérielle
Luna/autres modems reste à réaliser.
La 0.6.2 affiche les connexions actives, leurs adresses IP, le SSID/signal Wi-Fi
et les vitesses de liaison disponibles, avec des champs Wi-Fi élargis.
La 0.7 permet de télécharger les sauvegardes Jeedom locales existantes depuis
l’accueil, même avec Jeedom arrêté, et affiche la version du Core installé
distinctement de l’image Docker. Voir le [guide sauvegardes et Core](docs/backups-0.7.md).
La 0.8 ajoute dans **Hôte** l’arrêt et le redémarrage confirmés de la machine,
l’heure courante dans le fuseau de l’hôte, le choix du fuseau et des serveurs NTP
(noms DNS ou IP), et une synchronisation manuelle avec résultat dans l’historique.
Les services existants systemd-timesyncd, chrony, ntp et ntpsec sont détectés ;
Jeego n’installe ni ne remplace automatiquement le service NTP.
Avec timesyncd, une liste vide rétablit la configuration du système ; les autres
services nécessitent au moins un serveur. Les sources additionnelles configurées
par DHCP ou par des fichiers inclus restent gérées par le service NTP.
Voir les [guides de maintenance 0.4](docs/maintenance-0.4.md) et de
[supervision 0.3](docs/supervision-0.3.md).

La 0.9 distingue dans **Hôte** l’espace des images et des volumes Docker,
avec analyse à la demande et nettoyage confirmé des anciennes images des dépôts
gérés par Jeego. Les conteneurs arrêtés, images réservées, ressources étrangères
et volumes sont préservés. Une liste de nettoyage modifiée exige une nouvelle
confirmation. L’espace récupérable affiché exclut les couches partagées.
Sur **Accueil** et **Services**, choisissez un tag (par exemple `4.6.2` ou `2.0.22`)
ou un digest de registre `sha256:…` pour installer/remplacer l’image Jeedom ou
Mosquitto dans leur dépôt actuel. La référence reste enregistrée pour les mises
à jour suivantes ; une opération interrompue reprend le même digest.

L’historique est purgé automatiquement : conservation maximale de 30 jours,
500 opérations terminées et 10 Mio, en supprimant les plus anciennes en premier.
Les opérations en cours sont préservées.

L’onglet **Hôte** permet également de modifier le hostname de la machine, avec
application immédiate et conservation après reboot. L’entrée locale dans
`/etc/hosts` est mise à jour en conservant les autres adresses et alias.

L’onglet **Logs** affiche le journal système, le noyau, Jeego, le moteur Docker
et les conteneurs Jeedom/Mosquitto reconnus ainsi que les conteneurs détectés
dans Services. Le bouton « Lire les journaux » de chaque service ouvre directement
la bonne source dans cet onglet. Le suivi en direct actualise un
extrait toutes les deux secondes (300 lignes et 256 Kio maximum). Remonter
dans les journaux fige la lecture ; revenir en bas ou cliquer sur « Revenir au
direct » la reprend. Le suivi peut aussi être mis en pause manuellement.
Seul l’extrait courant est conservé ; les fichiers complets ne sont pas chargés.

« Télécharger tous les logs » prépare une archive ZIP : journaux système,
Jeego/Docker, conteneurs et fichiers internes de Jeedom, rotations gzip comprises.
Chaque fichier exporté est limité à **5 Mo**, après masquage des mots de passe,
jetons et adresses e-mail reconnaissables. Le masquage reste une détection au
mieux : relire avant partage. Les originaux restent inchangés et le manifeste
indique les sources absentes ou tronquées. Voir [les limites de l’export](docs/logs.md).

Sur **Accueil**, « Réinitialiser un mot de passe » charge les comptes Jeedom
uniquement au clic. Sélectionnez un compte et confirmez pour générer un nouveau
mot de passe aléatoire via le CLI PHP du Core, sans accès SQL direct. Jeedom doit
être démarré. Copiez le mot de passe avant de fermer la fenêtre : il n’est pas
conservé dans l’historique. La double authentification et l’activation du compte
restent inchangées.

## API pour Jeedom

L'API machine versionnée écoute sur `127.0.0.1:82`, séparément de l'interface.
Une clé propre à l'installation est générée à la création du conteneur et
injectée avec `JEEGO_API_URL` et `JEEGO_API_KEY`, sans secret dans l'image Docker.
Les services connus peuvent être installés et pilotés par API, avec suivi des tâches.
Pour un conteneur existant : `sudo jeego api enable --yes` ; pour révoquer la clé :
`sudo jeego api rotate --yes`. Ces commandes recréent Jeedom sur la même image locale.
Après un `install full` suivi du clonage du disque, chaque box renouvelle
automatiquement sa clé au démarrage Linux : l'ancienne clé est immédiatement
refusée, puis le conteneur est recréé avec la même image et les mêmes volumes.
Un redémarrage du seul service Jeego conserve la clé. Voir le [contrat API et le cycle de vie des clés](docs/api.md).

## Essayer Jeego

Les scripts [clean-old-install.sh](clean-old-install.sh),
[luna-fix-docker.sh](luna-fix-docker.sh) et [install.sh](install.sh) permettent
respectivement de nettoyer un ancien Jeedom natif, préparer les sources APT et
le stockage d'une Luna, puis installer automatiquement le gestionnaire adapté
à AMD64/ARM64. Voir leurs [options et l'ordre d'utilisation](docs/scripts-installation.md).

Les [Releases](https://github.com/jeedom/jeego/releases/latest) fournissent les
archives Linux **amd64 (x64)** et **arm64**, avec le fichier `SHA256SUMS`.

```bash
# Après vérification de la somme et extraction de l'archive :
sudo ./jeego install service
sudo jeego status
# À partir de 0.1.1, pour mettre à jour uniquement le gestionnaire :
sudo jeego update
```

Depuis 0.1.1 ou une version ultérieure, `sudo jeego update` propose la dernière release publiée sur le canal stable.
Cette mise à jour remplace uniquement le gestionnaire. Pour installer ensuite
Docker et Jeedom, lancer `sudo jeego install full` ou utiliser le bouton web.
Depuis 0.2.1, choisir **Stable** ou **Bêta — préversions incluses** dans la
section **Hôte → Mise à jour de Jeego**, ou utiliser la CLI :

```bash
sudo jeego update --check --channel beta  # Mémoriser le canal et vérifier
sudo jeego update                       # Installer la version proposée
sudo jeego update --channel stable      # Revenir aux releases stables
```

Le canal est partagé entre CLI et web et conservé après redémarrage. **Stable**
est le choix par défaut. Le canal **beta** retient la version sémantique la plus
récente parmi les releases stables et préversions publiées. Revenir au canal
stable ne force pas de downgrade ; une bêta reste en place jusqu’à une release
stable plus récente.

Ouvrir `https://IP-DE-LA-MACHINE:81`. À partir de `0.1.2`, la section **Mise à jour
de Jeego** permet de vérifier puis d’installer une nouvelle version, avec suivi
et reconnexion automatique après redémarrage.
Voir le [guide d'installation](docs/installation.md) pour les téléchargements,
les paramètres, les tests et les limites de cette version de développement.
Un dépôt privé nécessite un token GitHub **Contents en lecture**. Une fois le
dépôt public, la mise à jour fonctionne sans token. La CI publie une nouvelle
release après validation de `main` quand le fichier `VERSION` est incrémenté.
La CI automatique reste courte : contrôles légers, tests Go et builds natifs
x64/ARM64. Les parcours Chromium/WebKit, le race detector et la qualification
Debian 11/12/13 avec systemd, Docker et Jeedom restent disponibles manuellement : **Actions → CI and
Linux binaries → Run workflow → Validation complète**. Elle est désactivée par
défaut pour accélérer les itérations.

## Maintenance de l'environnement

```bash
sudo jeego image check
# Après sauvegarde cohérente des fichiers Jeedom et de SQL :
sudo jeego image update --yes
sudo jeego image update --force --yes  # Recréer même si le digest est inchangé

sudo jeego host check
sudo jeego host update --yes           # Interruption possible de Docker/Jeedom
```

Les mêmes opérations sont disponibles dans les panneaux **Image du conteneur**
et **Paquets de l’hôte**. Aucun Core, plugin, volume ou version majeure de Debian
n'est réinitialisé ou mis à jour par ces actions. Le reboot reste manuel.

## Services complémentaires (développement sur main)

Depuis la 0.14, **Services** détecte aussi les conteneurs Docker déjà présents,
avec une carte par conteneur, son état, son image, CPU/RAM et ses journaux.
Les projets Compose comportant plusieurs conteneurs sont regroupés avec des
actions individuelles et collectives. Un Compose à un conteneur garde une seule
carte identifiée par son projet. Jeedom et Mosquitto conservent leur gestion dédiée.

Les services non installés n’apparaissent pas dans la liste. **Ajouter un service**
ouvre le sélecteur des services disponibles. CPU et RAM disposent
de jauges ; le disque affiche le volume des données persistantes lorsqu’il est mesuré.

Les actions permettent de démarrer, arrêter, redémarrer, supprimer, recréer et
mettre à jour les images. Supprimer conserve les volumes ; les conteneurs retirés
disparaissent de la liste, sans suppression du YAML Compose. Pour recréer un
projet, les fichiers d’origine et le plugin `docker compose` doivent être présents
sur l’hôte. Sans ces fichiers, les autres actions restent accessibles. Les
réplicas d’un même service se recréent depuis les actions du projet.

Un conteneur indépendant est recréé depuis sa configuration Docker complète,
avec réutilisation de ses volumes et retour à l’ancien conteneur si la création
ou le démarrage échoue. Le plan privé permet une reprise explicite après
interruption. Les configurations à suppression automatique, liens historiques
ou IP Docker fixe nécessitent leur outil d’origine pour être recréées. Les
conteneurs Swarm/Kubernetes et les tâches Compose ponctuelles restent en lecture
seule. L’API machine Jeedom conserve uniquement son catalogue de services connus.

L’onglet **Services** gère un broker **Mosquitto** séparé : installation,
démarrage, arrêt, application de la configuration, recréation, mise à jour de
l’image et lecture des journaux. Le plugin MQTT Manager conserve la gestion de
la configuration, des identifiants, des certificats et des ponts entre Jeedom.
Son mode **Broker géré par Jeego** prépare les fichiers partagés ; il faut ensuite
installer ou redémarrer Mosquitto depuis Jeego. Aucune API d’intégration depuis
le plugin n’est encore ajoutée.

Le conteneur lit uniquement les dossiers MQTT2 nécessaires, en lecture seule,
et utilise un volume distinct pour ses données. Retirer le conteneur conserve
ces données et sa configuration. Avant un reset Jeedom, retirer le conteneur
Mosquitto pour libérer son accès aux fichiers ; après restauration ou remplacement
des dossiers MQTT2, recréer le conteneur pour remonter les dossiers actuels.
Le mode Jeego de MQTT Manager nécessite une image Core fournissant
`mosquitto_passwd`, sans installation locale du broker.

## Documentation

- [Maintenance de l'image et de l'hôte — 0.4](docs/maintenance-0.4.md).
- [Configuration IP et Wi-Fi — 0.6](docs/network-0.6.md).
- [Réinitialisation et reprise — 0.5](docs/reset-0.5.md).
- [Supervision et pilotage — 0.3](docs/supervision-0.3.md).
- [Installation complète — 0.2](docs/installation-0.2.md).
- [Service, exploitation et mise à jour](docs/installation.md).
- [Cahier des charges](docs/cahier-des-charges.md) : périmètre, comportements,
  architecture et critères de recette de la V1.
- [Planning des versions](docs/planning-versions.md) : livraisons de `0.1.0`
  à `1.0.0`, dépendances entre étapes et évolutions prévues ensuite.

## Périmètre de la V1

- Debian **11, 12 et 13**, architectures **amd64 et arm64**.
- Service systemd autonome et interface disponible même sans Docker.
- Installation de Docker et déploiement d'une instance Jeedom avec accès réseau
  host, accès matériel privilégié et persistance HTML/SQL.
- Supervision, démarrage et récupération selon le mode choisi.
- Vérification des mises à jour d'image par digest SHA-256 et remplacement contrôlé
  du conteneur en conservant les données.
- Mise à jour des paquets de l'hôte par une action distincte.
- Réinitialisation permettant de retrouver un Jeedom vierge avec l'image déployée.

Les mises à jour du Core et la gestion des dépendances des plugins sont hors
périmètre. Windows et macOS sont exclus du projet. L’interface HTTPS est
authentifiée via PAM root ; l’API destinée à Jeedom possède sa clé distincte.

Le support de Debian 11 demande une validation particulière de la version Docker
et ne prolonge pas le support de sécurité de cette distribution. Voir le
[cahier des charges](docs/cahier-des-charges.md#3-plateformes-et-prerequis).
