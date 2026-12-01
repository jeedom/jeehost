# Consulter les journaux

L’onglet **Logs** aide à comprendre un problème.
Choisissez la source : Jeego, Jeedom, système, service ou **Réseau et secours 4G**.

Les nouvelles lignes apparaissent automatiquement. En remontant jusqu’en haut
du lecteur, Jeego ajoute les entrées précédentes au-dessus sans déplacer la
position de lecture. **Revenir au direct** affiche les dernières entrées.
Le bouton de journaux d’un service ouvre directement la bonne source.

**Niveau de journalisation** règle les prochains messages émis par le service
Jeego. Le changement s’applique immédiatement et reste enregistré sur la box.
Le niveau **Erreur** est utilisé par défaut et conserve les messages critiques.

## Stockage des journaux système

Jeego configure journald sur l’hôte. La rétention est de **7 jours**, avec une
rotation quotidienne et un plafond de **128 Mio** pour le journal persistant.
Une source très bavarde, comme NetworkManager, peut raccourcir l’historique.
Journald vise à préserver **512 Mio** d’espace libre sur le volume du journal.
Le journal temporaire dans `/run` est limité à **32 Mio**.

Jeego applique cette politique au premier démarrage après installation ou mise
à jour et déclenche une rotation pour purger les archives existantes. Pour
personnaliser la rétention, ajoutez un fichier trié après
`40-jeego-retention.conf` dans `/etc/systemd/journald.conf.d/`.

Jeego conserve le journal sur disque et désactive la copie journald vers le
socket syslog, via `zz-jeego-syslog.conf`. Un rsyslog configuré avec ses propres
entrées gère ces sources et la rotation de ses fichiers.

## Stockage des journaux Docker

Jeego configure le moteur qu’il installe avant son premier démarrage. Par défaut,
le pilote `json-file` garde **3 fichiers de 10 Mio par conteneur** pour les
sorties standard et d’erreur. Une configuration de journalisation Docker
déjà présente dans `daemon.json` est prioritaire.

Jeego applique aussi cette limite aux conteneurs Jeedom et aux services qu’il
crée. Docker fixe la politique de chaque conteneur lors de sa création. Les
fichiers que les applications écrivent directement dans les volumes suivent la
rotation propre à l’application.

## Télécharger les journaux

Cliquez sur **Télécharger tous les logs** pour obtenir une archive ZIP
regroupant les journaux disponibles de la machine, de Jeego et de Jeedom.

Chaque fichier est limité à **5 Mo**, en privilégiant les entrées les plus récentes.
L’archive indique les sources manquantes ou raccourcies.

Les mots de passe, jetons et adresses e-mail reconnaissables sont masqués.
Relisez l’archive avant de la partager : certains formats peuvent échapper au masquage.
