# Audit réseau 0.24.2

La passe porte sur la génération des profils, les transactions et retours
arrière, la surveillance Ethernet/Wi-Fi/4G, le hotspot et l’état affiché.

## Constats corrigés

| Constat | Conséquence | Correction |
| --- | --- | --- |
| Priorités 1000/2147483647 hors plage | Avertissement, valeur remplacée ou profil refusé selon la version NM | 999 dans les profils et mutations ; vérification des valeurs relues par libnm |
| Partage Jeego dépendant de `xt_comment`/`xt_conntrack` | Activation NM réussie suivie d’un échec Jeego sur certains noyaux embarqués | Chaîne privée et match `state`, règles précises, migration des anciennes règles possédées |
| Vérification AP unique immédiatement après activation | Propriétés transitoires interprétées comme échec | Attente bornée de cinq secondes, état/profil/adresse vérifiés |
| Erreur d’application générique | Impossible de distinguer radio, IP et pare-feu | Messages publics par étape, sans sortie de commande |
| UUID seul revérifié avant changement de métrique | Risque d’appliquer une décision à une reconnexion ou à un profil modifié | Relecture du routage et de la génération sous verrou avant toute écriture |
| Échec d’écriture des priorités absent du rapport | État présenté sans signaler une application échouée | Erreur visible dans le rapport partagé avec la 4G |
| Métriques 0/1 assimilées à un routage complexe | Priorité automatique suspendue sur une route simple | Normalisation autorisée ; tables/règles/routes personnalisées restent protégées |
| `TrimSpace` sur les valeurs NM | Nom Wi-Fi modifié à l’affichage/édition | Valeurs et fins de SSID préservées |
| Relevé futur accepté et UUID seulement contrôlé en longueur | Décision fondée sur un relevé incohérent ou identifiant mal formé | Refus explicite |

## Références comparées

- [Cockpit : protection des changements réseau par checkpoints NetworkManager](https://cockpit-project.org/blog/cockpit-121.html).
- [nmstate : application, vérification de l’état relu et transactions](https://nmstate.io/devel/api.html).
- [NetworkManager : propriétés des connexions et plage de priorité](https://networkmanager.dev/docs/api/1.42/nm-settings-nmcli.html).
- [NetworkManager : WPA personnel, SAE et PMF](https://networkmanager.dev/docs/api/latest/nm-settings-nmcli.html).
- [NetworkManager : formats keyfile et permissions](https://networkmanager.dev/docs/api/latest/nm-settings-keyfile.html).

Jeego conserve ses plans privés durables et son verrou commun. Les principes
de séparation application/vérification/validation guident les corrections ;
cette passe n’introduit pas de dépendance à Cockpit ou nmstate et ne remplace
pas le contrôleur par une nouvelle couche D-Bus.

## Limites de preuve

La validation libnm exerce le vrai parseur et relit les paramètres obtenus,
notamment les priorités, les SSID/clefs avec espaces et ponctuation, WPA2/SAE,
PMF et IPv4 partagée. Elle ne prouve ni le support AP/SAE d’un pilote ni une
attribution DHCP réelle à un client.

Le journal Luna fourni confirme le démarrage AP/DHCP puis le retour Jeego.
Il ne contient pas la sortie de la commande Jeego ayant échoué : la dépendance
aux extensions pare-feu est une cause plausible, pas une attribution matérielle
définitivement démontrée. Les messages par étape permettront de l’identifier
si un défaut subsiste après cette version.
