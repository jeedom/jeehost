# Scripts de préparation et d'installation

Les trois scripts sont autonomes et placés à la racine du dépôt. Ils ciblent
Debian 11/12/13 et s'exécutent avec Bash, en root. Ils ne déclenchent pas les
autres scripts automatiquement.

## Nettoyer un ancien Jeedom natif

`clean-old-install.sh` reprend le script de purge fourni pour une machine dédiée.
Sans option, il affiche uniquement le plan APT et les chemins concernés :

```bash
sudo bash clean-old-install.sh --preview
sudo bash clean-old-install.sh --purge
# Supprimer sans la confirmation interactive :
sudo bash clean-old-install.sh --purge --yes
```

**La purge efface tout `/var/www`, les bases locales MySQL/MariaDB et les
sauvegardes reconnues, sans créer de sauvegarde.** Elle retire les composants
applicatifs de l'installation native, les services et les configurations
associées. Elle termine par `apt-get autoremove` pour retirer les dépendances orphelines.
Le plan affiché inclut ce nettoyage ; il est contrôlé à nouveau après la purge
pour protéger les paquets système. Elle ne désinstalle pas Docker ou Jeego et n'appelle aucune commande
Docker. Un montage dans un dossier ciblé bloque la suppression de ce dossier.

La liste inclut aussi les compilateurs et bibliothèques de développement de
l'hôte, Mosquitto, OpenVPN, Easy-RSA, `exim4-config`, `exim4-daemon-light`, SoX,
ses paquets `libsox-fmt-*` et `libttspico-utils`. Les familles versionnées sont
résolues à partir de l'inventaire local : aucun motif générique n'est transmis
à APT.

Le nettoyage cible également les restes `libsox3`, `libttspico0`,
`libttspico-data`, `libmosquitto1`, ainsi que `lua5.1`, `read-edid`, `qrencode`,
`xdg-user-dirs`, `tasksel`, `tasksel-data`, `can-utils`, `minicom`, `lrzsz`,
`opensc`, `opensc-pkcs11`, `pcscd` et `libccid`. Ces outils et bibliothèques
de l'hôte sont retirés même s'ils ont été installés manuellement ; cela inclut
les outils série/CAN et la prise en charge des lecteurs de cartes à puce.
L'ancienne priorité « important » de Tasksel ne bloque pas sa suppression ;
les protections `Essential` et `required` restent appliquées.

Les options répétables `--extra-path` et `--extra-package` permettent de couvrir
une ancienne installation personnalisée ; le plan reste contrôlé avant purge.
Un paquet absent est ignoré, y compris avec `--extra-package`. Les configurations
résiduelles d'un paquet déjà désinstallé sont également purgées si elles existent.

## Préparer une Luna

```bash
sudo bash luna-fix-docker.sh --check
sudo bash luna-fix-docker.sh
```

- Sur Debian 11, le script bascule uniquement les entrées Bullseye officielles
  vers les archives Debian et désactive Bullseye Backports. Il traite `.list`
  et `.sources`, conserve les clés/signatures et laisse les dépôts tiers en place.
  L'expiration des index est désactivée uniquement sur ces sources archivées.
  `apt-get update` affiche ses erreurs réelles ; aucune mise à niveau de Debian
  ni installation de Docker n'est effectuée.
- Si les emplacements Docker sont sur OverlayFS, la partition ext4 avec
  `PARTLABEL=userdata` est détectée. Aucun nom `/dev/mmcblk…` n'est imposé.
  Le script monte cette partition sous `/mnt/jeego-data` et crée deux dossiers
  `jeego-runtime/docker` et `jeego-runtime/containerd`, distincts de `upper/work`.
- Les stockages existants sont copiés, puis montés sur `/var/lib/docker` et
  `/var/lib/containerd`. Les originaux restent sur disque. Les montages sont
  inscrits dans `fstab` et requis par les services systemd. Le script peut
  préparer ces chemins avant même que Docker soit installé.
- Une installation déjà corrigée par ce script ou par la procédure manuelle
  Jeego est reconnue ; les données ne sont pas recopiées à chaque exécution.
- Le réseau est préparé pour **NetworkManager uniquement**, avec la même liste
  de concurrents que Jeego : ifupdown (`networking`/`ifup@`), networkd et son
  socket/attente, ConnMan, dhcpcd, dhclient, Wicd, wmsgd, iwd et les instances
  de wpa_supplicant par interface. Les services activés sont désactivés puis
  tous sont masqués durablement, y compris les modèles et les instances détectées.
  Les paquets système et les configurations d’interface sont conservés.
- NetworkManager est activé au démarrage. Son service doit déjà être actif,
  non masqué et piloter les interfaces physiques ; les profils connectés doivent
  être enregistrés durablement sur disque et en connexion automatique. Un profil
  temporaire dans `/run` est refusé. Sinon, le script refuse la préparation et
  indique d’effectuer la migration depuis Jeego. Un backend Wi-Fi iwd nécessite
  également une migration préalable. Le script n’installe pas un gestionnaire
  réseau et ne convertit pas les anciens profils.
- Le service global `wpa_supplicant`, le résolveur `systemd-resolved`,
  ModemManager et les interfaces Docker sont préservés. Les modèles non
  instanciés ne sont pas interrogés comme des services actifs. Les bridges avec
  des ports physiques et les interfaces virtuelles networkd doivent déjà être
  pilotés par NetworkManager pour être conservés au prochain démarrage.
- Si un concurrent tourne encore, il est laissé en cours jusqu’au **redémarrage
  de la Luna**. Aucun `stop`, `--now`, `ifdown` ni retrait d’adresse à chaud n’est
  effectué pendant la préparation réseau. Le script annonce le besoin de
  redémarrage ; après ce reboot, Jeego peut constater NetworkManager seul.
  Une préparation sans concurrent actif ne nécessite pas de reboot.
- Le service constructeur `wmsgd`, qui peut lancer un deuxième client DHCP sur
  Ethernet en parallèle de NetworkManager, est désactivé et masqué. S'il tourne
  encore, le script ne l'arrête pas à chaud : redémarrer la Luna, puis relancer
  avec `--network-only` pour finaliser le nettoyage. Son script d'arrêt DHCP
  pourrait sinon retirer aussi l'adresse utilisée pour l'accès distant.
- Après arrêt de `wmsgd`, un paquet dédié nommé exactement `wmsgd` est purgé
  s'il existe, après simulation avec `dpkg`. Aucun autre paquet ni dépendance
  n'est retiré ; une dépendance inverse bloque la purge. En l'absence de paquet,
  les fichiers constructeur `/etc/init.d/wmsgd` et `/usr/bin/wmsgd` non gérés
  par dpkg sont sauvegardés puis supprimés. Les fichiers appartenant à un autre
  paquet constructeur restent présents, avec le service masqué. Les composants
  réseau système, dont NetworkManager et le binaire du client DHCP, sont conservés ;
  leurs services concurrents restent masqués.

Python 3 est requis. Les configurations modifiées sont sauvegardées sous
`/root/jeego-luna-fix-*`. Les unités locales et leurs liens sont sauvegardés ;
`network-units.json` conserve leurs états avant préparation. Les chemins Docker personnalisés, les montages étrangers
et les moteurs contenant des conteneurs bloquent la migration automatique.
Une opération Jeego en cours bloque également la préparation réseau et la correction
du stockage. Une migration réseau Jeego en attente doit être terminée ou annulée
depuis Jeego avant de lancer la préparation réseau.
Les services actifs sont arrêtés pendant la copie, puis relancés. En cas d'échec
avant validation, les modifications de configuration et les nouveaux montages
sont annulés ; les copies déjà effectuées sont conservées pour examen. Une
copie non montée issue d'un essai interrompu n'est jamais écrasée silencieusement.

Pour limiter le périmètre ou choisir une partition déjà vérifiée :

```bash
sudo bash luna-fix-docker.sh --apt-only
sudo bash luna-fix-docker.sh --docker-only
sudo bash luna-fix-docker.sh --docker-only --device /dev/mmcblk1p9
sudo bash luna-fix-docker.sh --network-only --check
sudo bash luna-fix-docker.sh --network-only
```

Le correctif traite les dépôts, les gestionnaires réseau concurrents et le stockage ;
il ne remplace pas le noyau constructeur et ne constitue pas une qualification
complète de Docker sur tous les modèles Luna.

## Installer Jeego

```bash
sudo bash install.sh
# Version précise, stable ou préversion :
sudo bash install.sh --version 0.3.2
# Autre port initial :
sudo bash install.sh --port 82
# Dépôt privé : fichier chmod 600 contenant un token Contents en lecture
sudo bash install.sh --token-file /root/github-token
```

L'installateur sélectionne la dernière release stable par défaut et choisit
`amd64` ou `arm64` d'après l'architecture Debian. Il télécharge l'archive et
`SHA256SUMS`, vérifie la somme et l'architecture ELF, extrait uniquement le
binaire régulier `jeego`, puis lance **`jeego install service`**. La configuration
existante est conservée par Jeego. Une version installée plus récente n'est pas
remplacée par défaut ; `--version` est un choix explicite de version.

Le token peut aussi provenir de `GH_TOKEN`, `GITHUB_TOKEN` ou du fichier existant
`/etc/jeego/github-token`. Il n'est pas transmis aux domaines de redirection
des téléchargements. Un token fourni pour le téléchargement n'est pas copié
automatiquement dans la configuration de mise à jour de Jeego.

Si Python 3 est absent, l'installateur prépare `python3` et `ca-certificates` par
APT. Sur une Luna dont APT est cassé, effectuer d'abord la réparation des sources.

Après installation, ouvrir `http://IP-DE-LA-MACHINE:81` ou le port choisi, puis
installer Docker et Jeedom depuis l'interface, ou lancer `sudo jeego install full`.

## Vérifications

La CI vérifie la syntaxe Bash, les transformations APT, les protections de la
purge, les sauvegardes de configuration, la préparation/réexécution des montages
sur fixtures, le nettoyage de `wmsgd` (aperçu, absence, activité, purge dédiée,
propriété des fichiers et réexécution), la préparation NetworkManager
(aperçu, masques, instances, liens locaux, diagnostics et absence d’arrêt réseau
à chaud) et le téléchargement/extraction vérifiés
pour les deux architectures.
Ces tests n'effectuent aucune purge ni aucun montage réel sur les runners.

Références : [archives Debian](https://archive.debian.org/),
[stockage Docker](https://docs.docker.com/engine/daemon/#daemon-data-directory),
[montages systemd Debian 11](https://manpages.debian.org/bullseye/systemd/systemd.mount.5.en.html).
