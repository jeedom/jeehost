# Historique des ressources

L’onglet **Historique** présente les dernières **24 heures**. Choisir **Hôte**,
**Jeedom** ou un service pour afficher trois courbes. Le survol et le curseur
sous les graphiques permettent de consulter un relevé précis ; le curseur est
également utilisable au clavier et sur mobile. **Événements** conserve le suivi
habituel des opérations.

Les unités sont identiques aux cartes de Jeego : CPU de 0 à 100 % pour toute la
machine, RAM utilisée en Mio/Gio, et disque utilisé en Mio/Gio. Les membres d’un
service sont additionnés ; un projet Compose constitue une seule cible. Aucun
historique par conteneur membre n’est enregistré. Si une mesure manque, elle
reste indisponible : la courbe est interrompue, sans interpolation des absences.
Un conteneur explicitement observé arrêté consomme zéro CPU/RAM.

Le disque de l’hôte est le système de fichiers qui contient les données de
Jeego. Celui de Jeedom additionne ses volumes HTML et MySQL ; les services gérés
utilisent leurs volumes persistants reconnus, sans compter deux fois un volume
partagé au sein du service. Les images, journaux Docker et montages externes
ne sont pas inclus. Le disque des conteneurs et projets Compose externes n’est
pas mesuré : la courbe affiche une absence de mesure.

## Collecte et conservation

Un relevé est enregistré par tranche de cinq minutes, même si personne ne
consulte l’interface. Les données viennent des observations existantes ; aucun
sondage Docker ni processus supplémentaire n’est lancé. Le CPU reflète l’intervalle
entre les relevés du collecteur ; avec une interface ouverte, cet intervalle est
plus court. RAM et disque sont les valeurs disponibles au moment du relevé.
Une mesure trop ancienne ou un cache conservé pendant une opération ne sont
pas enregistrés comme de nouvelles mesures valides.

Les fichiers privés sont dans `/var/lib/jeego/metrics/` et résistent à un
redémarrage de Jeego. L’historique commence à l’installation de cette version ;
les heures précédentes ne sont pas reconstituées. Les relevés expirés sont
supprimés au démarrage, à leur échéance dans la boucle du service et avant toute
lecture ou écriture. Les réponses excluent strictement les données de 24 h ou
plus. Un recul de l’horloge supprime les relevés devenus futurs.

Le stockage est borné à **288 relevés de 256 000 octets maximum** : moins de
**74 Mo**, temporaire d’écriture inclus, donc toujours sous **100 Mo**. Un relevé
qui dépasserait cette taille est refusé avant d’écrire ; la collecte reprendra
au prochain relevé admissible. Les temporaires abandonnés sont purgés au redémarrage.
Il n’y a ni base de données, ni journal de transactions, ni sauvegarde cachée.
Les autres fichiers de Jeego, dont les événements, ont leurs propres règles.

L’interface ne demande l’historique que dans son onglet visible, au plus une fois
par minute, sauf actualisation ou changement de cible explicite. Les lectures
sont privées, ne changent pas la cadence de collecte et sont annulées lorsqu’on
quitte l’onglet. Aucun historique n’est écrit dans le stockage du navigateur.
