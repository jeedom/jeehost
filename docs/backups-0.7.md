# Sauvegardes locales et version du Core — 0.7

## Depuis l’accueil

Le panneau **Sauvegardes Jeedom** liste les archives `.tar.gz` présentes dans le
répertoire `backup` du volume HTML de l’instance gérée, avec nom, dernière
modification et taille. Les plus récentes apparaissent en premier. **Télécharger**
utilise le téléchargement natif du navigateur, sans charger l’archive entière
en mémoire dans Jeego ou dans la page. Le bouton **Actualiser** relit la liste ;
elle est également relevée toutes les 30 secondes sur l’accueil.

Jeedom peut être arrêté, sans interface disponible, ou son conteneur peut être
absent. Le moteur Docker local doit rester accessible pour reconnaître le volume
et obtenir son emplacement réel, y compris avec un `data-root` personnalisé.
Une absence de dossier ou d’archive est distinguée d’une erreur d’accès.
Les chemins de sauvegarde personnalisés, les stockages distants et les archives
placées ailleurs que dans ce dossier ne sont pas parcourus.

Jeego récupère uniquement les archives déjà créées. Il ne lance aucune sauvegarde
ni restauration, ne vérifie pas le contenu de l’archive et ne garantit pas la
cohérence d’un fichier que Jeedom est encore en train d’écrire. Attendre la fin
de la sauvegarde dans Jeedom avant de la télécharger.

## Version du Core

La ligne **Core Jeedom** de l’accueil lit `core/config/version` dans le même
volume. Elle reflète donc une mise à jour faite dans Jeedom sans changement de
l’image Docker. Elle reste disponible conteneur arrêté et ne dépend ni de PHP,
ni de MariaDB, ni d’une API Jeedom. Une lecture impossible ou un format invalide
affiche **Indisponible**, sans déduire de version depuis le tag Docker.

`sudo jeego status` expose `installation.core_version` et, si nécessaire,
`installation.core_version_error` dans son JSON. La lecture est refaite à chaque
relevé de l’installation ; elle n’altère ni sa santé ni sa supervision.

## Accès aux fichiers et concurrence

- Le volume local doit porter les identités Jeego de l’instance enregistrée.
  Un conteneur étranger, un pilote non local ou des options de montage sont refusés.
- Les chemins HTTP sont des noms d’archive, sans répertoire. Les lectures sont
  confinées au volume par les primitives Go `os.Root`, y compris en cas de
  remplacement concurrent d’un lien symbolique. Les fichiers spéciaux, liens
  symboliques d’archives et fichiers avec plusieurs liens physiques sont refusés.
- La sélection porte une empreinte des métadonnées : une archive supprimée ou
  remplacée depuis la liste est refusée. Actualiser puis relancer le téléchargement.
- Un verrou partagé autorise plusieurs téléchargements. Les opérations Jeego
  qui modifient l’installation, dont le reset, attendent une nouvelle tentative
  après la fermeture des lectures ; elles ne suppriment pas les fichiers en cours
  de transfert. Un reset déjà en attente empêche l’accès aux données.
- Le serveur conserve le verrou jusqu’à la fin de la réponse, y compris pour les
  requêtes partielles, et le libère après une déconnexion. La limite spécifique
  de réponse pour une archive est de deux heures.

Comme le reste de la V1, l’interface reste réservée au réseau local maîtrisé,
sans authentification. Les sauvegardes peuvent contenir les secrets Jeedom.

## Validation

Tests Go avec fichiers réels : conteneur actif/arrêté/absent, Core modifié ou
invalide, stockage étranger, reset en attente, verrouillage, archives remplacées
ou supprimées, traversées de chemins, liens symboliques/physiques et FIFO.
Tests HTTP : contenu, en-têtes de téléchargement, HEAD, plages d’octets,
refus des lectures intersites, déconnexion et libération du verrou.
Tests Chromium : téléchargement natif, noms échappés, date/taille, liste vide,
erreur d’accès, version mise à jour et mise en page ordinateur/mobile.
La recette sur Luna réelle reste à compléter.
