# Synchronisation avec Jeedom

Le Core appelle `GET /api/v1/sync` sur l’API machine avec son authentification habituelle, puis `GET /api/v1/sync?since=1842` avec la dernière révision reçue. Cette lecture ne démarre aucune sonde et ne prolonge pas l’activité de l’interface de gestion.

- HTTP 204 indique que la révision est inchangée.
- HTTP 200 fournit `revision`, `reset`, `states`, `alerts` et `events`. Les états et alertes remplacent le relevé précédent. Une mesure absente est inconnue. En particulier, attendre le premier relevé APT avant de lever une ancienne alerte de retard.
- Sans curseur, après un redémarrage du service, avec une révision future ou après la perte d’événements, `reset` vaut vrai. Le client repart de l’état courant sans rejouer d’événement. Les 128 dernières transitions sont conservées en mémoire. Un curseur mal formé donne HTTP 400.

Les mesures CPU, mémoire, disque et batterie sont des pourcentages entiers. La température est en degrés Celsius. Le secteur et la batterie dépendent des capteurs de la Luna. `internet` concerne les tests Ethernet et Wi-Fi. `cellular` indique séparément la phase du secours mobile. Le passage en `fallback` ne garantit pas la disponibilité d’Internet. Le réseau est observé par le moniteur existant, les ressources et conteneurs toutes les cinq minutes au repos, APT toutes les cinq minutes et needrestart toutes les heures.

Chaque alerte a un identifiant stable, une gravité et éventuellement une clé de service. Les seuils de retard restent ceux d’APT. Le disque passe en alerte à 90 % d’occupation. Les arrêts volontaires ne sont pas assimilés à un échec.

Chaque événement fournit un identifiant croissant, la date Unix en secondes, le type et la valeur, éventuellement la valeur précédente, la clé de la ressource et l’identifiant de tâche. Les changements observés, le dernier démarrage des conteneurs et la fin des tâches sont suivis. Plusieurs redémarrages entre deux relevés peuvent être regroupés. Les paramètres, journaux et messages de tâche restent exclus.
