# Maintenance de l'image et de l'hôte — Jeego 0.4

La 0.4 distingue trois opérations : `jeego update` met à jour Jeego lui-même,
`jeego image update` remplace l'environnement du conteneur, et `jeego host update`
met à jour les paquets de la machine Debian. Ces opérations partagent le verrou
exclusif avec l'installation, le pilotage et la supervision.

## Image Jeedom

```bash
sudo jeego image check
# Après une sauvegarde cohérente des fichiers HTML et de SQL, conservée ailleurs :
sudo jeego image update --yes
# Même opération, avec recréation également lorsque le manifeste est inchangé :
sudo jeego image update --force --yes
```

Dans le web, onglet **Accueil**, utiliser **Image du conteneur** : **Vérifier l'image**, **Mettre à
jour l'image** ou **Forcer la recréation**. La confirmation rappelle la sauvegarde
et l'absence de retour automatique SQL. Les étapes apparaissent dans **Historique**
et continuent si le navigateur est fermé.

La référence configurée à l'installation reste utilisée. `--force` résout aussi
cette référence distante ; il peut donc appliquer une nouvelle image si le tag a
changé. Il ne choisit pas implicitement un autre tag, par exemple `latest` ou un
tag de développement. Une référence configurée par digest reste fixe.

### Contrôle distant

Jeego interroge le registre par HTTPS, résout l'index multiarchitecture, choisit
le manifeste `linux/amd64` ou `linux/arm64` et vérifie sa configuration. Les digests
SHA-256 des manifestes et configurations sont vérifiés sur les octets reçus.
Le manifeste actif est également résolu pour les installations 0.2/0.3 qui
avaient enregistré un digest d'index. L'identifiant de l'image déployée doit
correspondre à l'un des digests vérifiés : configuration pour le stockage Docker
classique, manifeste ou index pour le stockage containerd. Jeego conserve
l'identifiant fourni par Docker dans son état et compare les manifestes de
plateforme pour déterminer les mises à jour. Ce contrôle est compatible avec
les deux stockages depuis la 0.4.3, sans recréation ni migration des installations
existantes. Le cache local n'est jamais utilisé comme preuve qu'un tag distant
est à jour.

Les résultats distinguent **à jour**, **mise à jour disponible**, et **vérification
impossible**. Une nouvelle image sur une autre architecture ne provoque pas de
faux positif. Un registre inaccessible, une plateforme absente ou une identité
incohérente produisent une erreur explicite, sans arrêter Jeedom. Les références,
la plateforme, le digest d'index éventuel et la date de contrôle sont conservés
dans `/var/lib/jeego/image-check.json`.

Pour GHCR privé, le fichier existant `/etc/jeego/registry-auth.json` (0600) reste
utilisé. Le token GitHub de mise à jour de Jeego est indépendant. Les identifiants
de registre et jetons ne sont pas placés dans l'état envoyé au navigateur.
Les URL signées des configurations peuvent être suivies en HTTPS sans leur
transmettre les identifiants du registre. Les challenges d'authentification
pointant vers un hôte étranger sont refusés (exception Docker Hub officielle).
Les registres HTTP et configurations TLS non fiables ne sont pas pris en charge.

### Remplacement et reprise

1. Contrôler les propriétaires du conteneur et des deux volumes et l'espace
   disque disponible (seuil initial : 5 Gio). Le partage des données est autorisé.
2. Télécharger le digest de plateforme choisi pendant que l'instance fonctionne.
   Vérifier l'architecture, l'identité et la présence du HEALTHCHECK.
3. Enregistrer le plan et le mode précédent dans `deployment.json`, passer en
   maintenance et désactiver les relances Docker.
4. Arrêter proprement Jeedom/MariaDB (jusqu'à 90 secondes), confirmer l'arrêt et
   supprimer uniquement le conteneur reconnu, sans forçage ni suppression de volume.
5. Recréer sur les mêmes volumes `jeego-jeedom-html` et `jeego-jeedom-mysql`, avec
   le réseau host, les accès matériels, le fuseau et les réglages gérés par Jeego.
6. Si l'instance fonctionnait (ou était souhaitée démarrée en mode auto), attendre sa santé avant de valider le nouveau digest
   et rétablir le mode précédent. Une instance arrêtée reste arrêtée : sa création
   est vérifiée mais sa santé ne pourra être contrôlée qu'au démarrage explicite.

Le volume `/var/www/html` n'est ni écrasé ni réinitialisé. Aucune commande de mise
à jour du Core ou de dépendances des plugins n'est lancée. Jeego ne supprime pas
les anciennes images Docker pendant cette opération.

Un téléchargement raté laisse l'ancien conteneur actif. Après enregistrement du
plan, un échec laisse la maintenance et les deux références visibles. Une nouvelle
commande `sudo jeego image update --yes` (ou **Reprendre le remplacement**) reprend
le même plan avec l'image locale déjà vérifiée, même sans accès au registre.
Les étapes distinguent suppression en cours, création en cours et démarrage pour
reconnaître une réponse Docker perdue ou une interruption. Aucun autre conteneur
Jeego n'est lancé sur les mêmes fichiers SQL. L'installation, le pilotage et la
récupération automatique restent bloqués jusqu'à la fin de cette reprise.

**Aucun downgrade automatique de MariaDB.** Après démarrage de la nouvelle image,
les fichiers SQL peuvent avoir changé de format. Un retour manuel vers une image
antérieure exige de vérifier sa compatibilité et peut nécessiter la restauration
conjointe de SQL et des fichiers Jeedom. Jeego ne crée pas cette sauvegarde.

## Paquets de l'hôte Debian

```bash
sudo jeego host check
sudo jeego host update --yes
```

Le panneau **Paquets de l'hôte**, dans l’onglet **Hôte** depuis la 0.4.2, propose la recherche, la liste des paquets et
versions candidates, puis l'application après confirmation. Le résultat est
conservé dans `/var/lib/jeego/host-check.json`. La recherche actualise les index
APT ; elle n'installe aucun paquet. L'application recalcule le plan, car les
versions candidates ont pu changer depuis le contrôle affiché.

- Debian 11/12/13 uniquement. Les dépôts ne sont pas réécrits. Après actualisation,
  les origines Debian de `apt-cache policy` doivent utiliser le nom de code de
  l'hôte ou ses variantes (security, updates, backports). Un autre nom de code,
  `sid`, ou l'impossibilité de vérifier l'origine bloque l'opération.
- Utilisation de `apt-get upgrade`, avec simulation préalable et `--no-remove`.
  Aucune suppression, `dist-upgrade`, `autoremove`, modification des paquets
  retenus ou installation forcée de nouvelles dépendances. Les paquets retenus
  restent inchangés ; cela ne garantit pas l'application de toutes les mises à
  jour nécessitant de nouvelles dépendances.
- Verrous APT/dpkg respectés : attente jusqu'à 60 secondes pour les opérations
  dpkg, puis échec explicite. Aucun fichier de verrou n'est supprimé. Un verrou
  d'index APT peut entraîner un échec immédiat de l'actualisation.
- Configurations administrateur conservées avec `--force-confdef` et
  `--force-confold`. `needrestart` relève les services sans lancer une relance
  générale ; les scripts des paquets peuvent néanmoins redémarrer Docker.
- Délais bornés : 5 minutes pour les index, 35 minutes pour l'application,
  45 minutes pour l'opération complète. Les détails APT/dpkg restent consultables
  dans leurs journaux système habituels.

Si Jeedom existe, Jeego enregistre son mode et son état de fonctionnement et
suspend sa supervision avant l'application. Après succès, il retrouve le même
conteneur, vérifie ses volumes, le redémarre s'il fonctionnait et contrôle sa santé.
Une instance précédemment arrêtée reste arrêtée. Un échec conserve la maintenance ;
utiliser `sudo jeego host update --yes` ou **Reprendre la maintenance** après
diagnostic. Une base dpkg interrompue peut nécessiter une intervention manuelle
de l'administrateur ; aucun `dpkg --configure -a` implicite n'est exécuté.

Un besoin de reboot est affiché lorsque `/var/run/reboot-required` existe.
L'absence de ce marqueur ne garantit pas qu'aucun composant ne bénéficierait d'un
redémarrage. Jeego ne redémarre jamais automatiquement la machine. Après un
reboot demandé par l'administrateur, systemd relance Jeego et la supervision
applique le mode et l'état souhaité enregistrés. Une opération interrompue reste
en maintenance jusqu'à une reprise explicite. Aucun retour arrière APT n'est garanti.

## Validation et limites

Les tests automatisés couvrent les identités des manifestes, les erreurs de
registre, les redirections sans fuite d'identifiants, l'absence de downgrade,
les interruptions de remplacement, les volumes étrangers/manquants et les
partages autorisés, les trois modes et les arrêts volontaires, les plans APT, les confirmations,
la concurrence CLI/web et les parcours Chromium sur ordinateur et mobile.

Ils ne remplacent pas la qualification sur les six hôtes Debian/architecture,
les transitions réelles de MariaDB, les mises à jour Docker via APT et les essais
matériels. La matrice complète reste au jalon 0.6. Les fichiers d'état 0.3 sont
lus sans migration destructive ; les plans ajoutés n'existent que pendant une
maintenance et ne doivent pas être supprimés manuellement pour la contourner.

## Stockage et versions d’image (depuis 0.9)

Dans **Hôte → Images et volumes**, l’analyse affiche séparément le total des
couches d’images Docker (sans double comptage des couches partagées) et le total
des volumes. Le calcul se fait à l’ouverture de l’onglet puis à la demande,
indépendamment du rafraîchissement de l’état. Docker peut signaler une mesure
partielle pour certains volumes ; les bind mounts, journaux, caches de build et
le reste du système ne font pas partie de ces deux totaux.

Le nettoyage propose les images inutilisées des dépôts actuellement gérés par
Jeego. Il conserve les images des conteneurs actifs **ou arrêtés**, celles de
l’installation enregistrée et les cibles des opérations interrompues, les images
sans dépôt identifiable et celles ayant une référence dans un dépôt étranger.
Docker Hub peut présenter les références sans le préfixe `docker.io/library` ;
Jeego reconnaît ces équivalences. Les volumes ne sont jamais supprimés.

La liste est présentée avant confirmation puis recalculée sous le verrou commun.
Si elle change, l’opération est refusée et il faut actualiser/confirmer à nouveau.
Les suppressions utilisent des IDs précis, sans `force` ni nettoyage des parents.
Docker peut refuser une image devenue utilisée ou possédant plusieurs tags ;
l’opération s’arrête et l’historique conserve les suppressions déjà effectuées.
Le gain estimé ne compte que les couches propres des images ; les couches
partagées éventuellement libérées peuvent augmenter le gain réel.

Dans **Accueil → Image du conteneur**, saisissez un tag ou digest de registre
`sha256:` suivi de 64 caractères hexadécimaux. Avant la première installation,
le bouton d’installation utilise ce choix. Ensuite, **Appliquer cette version**
remplace le conteneur en conservant ses volumes, son mode et son état souhaité.
Le dépôt reste celui configuré pour Jeedom. Si la référence désigne déjà le même
manifeste actif, elle est enregistrée sans interruption du conteneur.

Dans **Services**, le champ équivalent s’applique à l’installation ou la mise à
jour de Mosquitto. Une saisie vide conserve la référence suivie. Un digest épingle
une version ; un tag peut évoluer sur le registre. Dans les deux cas, la cible
résolue est persistée avant remplacement et conservée lors d’une reprise.
Un digest de manifeste multiarchitecture est accepté et résolu pour l’hôte ;
un ID d’image local Docker ne désigne pas nécessairement un manifeste du registre.

Le choix concerne l’image du conteneur. Les fichiers Core présents dans le volume
HTML restent régis par leur propre procédure de mise à jour Jeedom. Choisir une
ancienne image ne réalise pas un retour arrière de MariaDB ou du Core persistant.
