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
L'interface web est prévue sur le port **81**, configurable.

**Version : `0.3.2`, publiée sur le canal stable après validation de la CI.**
L'installation Docker/Jeedom, les mises à jour CLI/web du gestionnaire et la
supervision sont implémentées. La 0.3 ajoute les modes auto, manuel et
maintenance, les commandes démarrer/arrêter/redémarrer et la récupération bornée.
La 0.3.1 réorganise le panneau Jeedom et affiche ses consommations CPU et RAM.
La 0.3.2 affiche la progression du téléchargement et de l'extraction de l'image
dans le web et en CLI, avec pourcentages et volumes par couche.
Le déploiement vérifie la présence d'une image compatible avec l'architecture ;
la qualification matérielle et la matrice Debian/architecture restent à compléter.
La maintenance système/image et le reset restent aux jalons 0.4 et 0.5.
Voir le [guide de supervision 0.3](docs/supervision-0.3.md).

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

Depuis 0.1.1 ou une version ultérieure, `sudo jeego update` propose la 0.3.2 sur le canal stable.
Cette mise à jour remplace uniquement le gestionnaire. Pour installer ensuite
Docker et Jeedom, lancer `sudo jeego install full` ou utiliser le bouton web.
Depuis 0.2.1, choisir **Stable** ou **Bêta — préversions incluses** dans la
section **Mise à jour de Jeego**, ou utiliser la CLI :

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

Ouvrir `http://IP-DE-LA-MACHINE:81`. À partir de `0.1.2`, la section **Mise à jour
de Jeego** permet de vérifier puis d’installer une nouvelle version, avec suivi
et reconnexion automatique après redémarrage.
Voir le [guide d'installation](docs/installation.md) pour les téléchargements,
les paramètres, les tests et les limites de cette version de développement.
Un dépôt privé nécessite un token GitHub **Contents en lecture**. Une fois le
dépôt public, la mise à jour fonctionne sans token. La CI publie une nouvelle
release après validation de `main` quand le fichier `VERSION` est incrémenté.
Pendant le développement, la CI automatique garde les tests du code, le parcours
web et les builds x64/ARM64. La qualification complète Debian 11/12/13 avec
systemd, Docker et Jeedom reste disponible manuellement : **Actions → CI and
Linux binaries → Run workflow → Validation complète**. Elle est désactivée par
défaut pour accélérer les itérations.

## Documentation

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
périmètre. Windows et macOS sont exclus du projet. L'authentification et l'API
destinée à Jeedom sont prévues après la V1 ; la première version est destinée à
un réseau local maîtrisé, sans exposition Internet.

Le support de Debian 11 demande une validation particulière de la version Docker
et ne prolonge pas le support de sécurité de cette distribution. Voir le
[cahier des charges](docs/cahier-des-charges.md#3-plateformes-et-prerequis).

