# Consulter les journaux

L’onglet **Journaux** aide à comprendre un problème.
Choisissez la source : Jeehost, Jeedom, système, service ou **Réseau et secours 4G**.

Les nouvelles lignes apparaissent automatiquement. En remontant jusqu’en haut
du lecteur, Jeehost ajoute les entrées précédentes au-dessus sans déplacer la
position de lecture. **Revenir au direct** affiche les dernières entrées.
Le bouton de journaux d’un service ouvre directement la bonne source.

## Stockage des journaux système

Dans **Journaux → Conservation**, réglez la durée de **1 heure à 7 jours** et le
plafond du journal persistant de **8 à 4 096 Mio**, par pas de 1 Mio. Les
valeurs par défaut sont **7 jours** et **128 Mio**. Enregistrer applique les
limites à journald et peut libérer immédiatement des archives anciennes.
Le **Niveau minimal enregistré** règle à la fois les messages que Jeehost émet et
ceux que journald conserve pour l’ensemble de la box. Jeehost applique ce seuil
dès le démarrage et le met à jour immédiatement après un changement.
Par défaut, **Notifications importantes** (`notice`) conserve les notifications,
avertissements et erreurs. Les messages d’information et de débogage ne sont
alors plus écrits dans le journal système. Le choix du niveau vaut aussi pour
les installations mises à jour. Il remplace l’ancien réglage propre à Jeehost.

Pour un dépannage, **Activer pour 1 heure** autorise les messages de débogage
de Jeehost et conserve tous les niveaux reçus par journald.
L’heure de fin s’affiche dans Jeehost et dans **Logs → Machine → Conservation**
de Jeedom. **Arrêter maintenant** rétablit le seuil permanent immédiatement.
Après un redémarrage, Jeehost reprend la durée restante. Les autres services,
comme NetworkManager, gardent leurs propres niveaux d’émission. Les journaux
des conteneurs Docker suivent leurs propres règles de rotation.

Une source très bavarde, comme NetworkManager, peut raccourcir l’historique.
Journald vise à préserver **512 Mio** d’espace libre sur le volume du journal.
Le journal temporaire dans `/run` est limité à **32 Mio**.

Jeehost applique cette politique au premier démarrage après installation ou mise
à jour et à chaque modification des limites. La rotation permet de purger les
archives existantes. Les directives d’un fichier local trié après
`40-jeehost-retention.conf` dans `/etc/systemd/journald.conf.d/` restent prioritaires.

Jeehost conserve le journal sur disque et désactive la copie journald vers le
socket syslog, via `zz-jeehost-syslog.conf`. Un rsyslog configuré avec ses propres
entrées gère ces sources et la rotation de ses fichiers.

## Stockage des journaux Docker

Jeehost configure le moteur qu’il installe avant son premier démarrage. Par défaut,
le pilote `json-file` garde **3 fichiers de 10 Mio par conteneur** pour les
sorties standard et d’erreur. Une configuration de journalisation Docker
déjà présente dans `daemon.json` est prioritaire.

Jeehost applique aussi cette limite aux conteneurs Jeedom et aux services qu’il
crée. Docker fixe la politique de chaque conteneur lors de sa création. Les
fichiers que les applications écrivent directement dans les volumes suivent la
rotation propre à l’application.

## Télécharger les journaux

Cliquez sur **Télécharger tous les logs** pour obtenir une archive ZIP
regroupant les journaux disponibles de la machine, de Jeehost et de Jeedom.

Chaque fichier est limité à **5 Mo**, en privilégiant les entrées les plus récentes.
L’archive indique les sources manquantes ou raccourcies.

Les mots de passe, jetons et adresses e-mail reconnaissables sont masqués.
Relisez l’archive avant de la partager : certains formats peuvent échapper au masquage.
