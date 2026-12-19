# Entretenir la machine

Téléchargez une [sauvegarde Jeedom](backups.md) avant une intervention importante.

## Radios de la Luna

Dans **Hôte → Informations machine**, la section **Radios intégrées** indique le
port du Zigbee et celui du Bluetooth LE. La ligne **Port Z-Wave** identifie
l’interface série dédiée. Le concentrateur LoRa apparaît avec son EUI lorsque
le relais Luna a lu cet identifiant sur le matériel. **Actualiser** relit l’inventaire.

## Jeedom et ses plugins

Mettez à jour Jeedom et ses plugins depuis l’interface Jeedom.

L’API machine `GET /api/v1/info` fournit `jeedom.image_version` pour une image
versionnée au format `AAAA.MM.N`, y compris via le tag `latest`. Le champ
`jeedom.core_version` indique la version du Core présent dans le volume Jeedom.

Dans **Accueil → Images et maintenance**, chaque changement d’image propose :

- **Changer sans sauvegarder** : conserver les fichiers et la base de données actuels.
- **Sauvegarder puis changer** (choix par défaut) : créer une sauvegarde Jeedom, puis conserver les données lors du changement.
- **Réinitialiser et restaurer** : mettre la sauvegarde à l’abri, effacer les fichiers et la base de données, installer la nouvelle image et restaurer la sauvegarde.

Jeedom est temporairement interrompu. Démarrez-le avant de choisir une option
avec sauvegarde. Si la sauvegarde échoue, le changement est bloqué.
La réinitialisation supprime aussi les anciennes sauvegardes locales ; seule
la sauvegarde créée pour ce changement est remise dans la nouvelle installation.
Les dépendances des plugins peuvent nécessiter une réinstallation.

Ces choix s’appliquent aussi au retour vers une image précédente. Jeehost ne choisit
pas à votre place selon la version de Debian. Pour changer de version majeure
de Debian ou de MariaDB, préférez la réinitialisation avec restauration.
Si l’opération est interrompue, **Reprendre le remplacement** conserve le mode,
l’image et la sauvegarde déjà enregistrés.

## Jeehost

Dans **Hôte → Mise à jour de Jeehost**, vérifiez puis installez la mise à jour proposée.
La page se reconnecte après le redémarrage de Jeehost.

Gardez le canal **Stable** pour un usage habituel.
Le canal **Bêta** permet d’essayer les préversions.
Les [mises à jour automatiques](automatic-updates.md) sont réglables au même endroit.

## Système et stockage

Dans **Hôte → Date et heure**, installez ou activez **Chrony** si le bouton
est proposé. Cette action remplace ou désactive les autres services de synchronisation.
Vous pouvez ensuite régler les serveurs de temps et le fuseau horaire.

**Hôte → Mises à jour système** permet de rechercher et d’installer les mises à jour de Debian.
L’opération peut interrompre Jeedom. Redémarrez ensuite la machine si cela est demandé.

Dans cette même section, cochez ou décochez **Mises à jour automatiques**, puis confirmez.
À l’activation, Jeehost installe `unattended-upgrades` et `needrestart` si nécessaire et configure les
correctifs de sécurité de Debian selon la fréquence indiquée. Certains services peuvent redémarrer.
La box ne redémarre pas automatiquement. Sur Luna, Atlas et Smart, le noyau spécifique
est exclu. La désactivation conserve le paquet et les autres tâches planifiées d’APT.

Choisissez **Tous les mois**, **Toutes les semaines** ou **Tous les jours**,
puis confirmez. Ce réglage est commun à Jeehost et à **Configuration → Machine**
dans Jeedom. Il reste enregistré quand les mises à jour sont désactivées.
Les nouvelles images et la première activation sur Debian utilisent le rythme
mensuel. Chaque box conserve son propre créneau après redémarrage. Le jour
mensuel est compris entre le 1er et le 28.

Quand les mises à jour automatiques sont activées, Jeehost vérifie toutes les
cinq minutes la date du dernier passage réussi. L’alerte apparaît dans tous les
onglets après trois périodes sans succès.

| Fréquence des mises à jour | Délai avant alerte |
| --- | --- |
| Une fois par jour | 3 jours |
| Une fois par semaine | 3 semaines |
| Une fois par mois | 3 mois calendaires |

Les dépôts APT restent actualisés chaque jour. Une alerte distincte signale
donc un retard de **3 jours** pour les dépôts, quelle que soit la fréquence
des correctifs. En l’absence de premier succès, le délai court à partir de la
configuration d’APT ou du premier démarrage de l’image, si celui-ci est plus récent.
Les installations déjà actives sans fréquence renseignée conservent le rythme
quotidien de Debian. Un changement de fréquence laisse trois nouvelles périodes
pour la prochaine vérification sans modifier les dates du dernier succès.

Le nombre de paquets mis à jour concerne la dernière exécution réussie.
Un zéro indique qu’aucun paquet n’était à mettre à jour. Si les journaux ne permettent
pas de déterminer ce nombre, Jeehost affiche **Indisponible**.

Quand Debian demande un redémarrage ou que le diagnostic horaire de
`needrestart` détecte des mises à jour encore en attente d’application, Jeehost
vous invite à **redémarrer la box complète**. Prévoyez une interruption de vos
automatismes. Le contrôle ne redémarre ni service ni conteneur. L’avertissement
disparaît une fois le problème résolu. Sur une installation déjà active sans
`needrestart`, cliquez sur **Activer les alertes** dans **Redémarrage après mise à jour**,
puis confirmez l’installation. Cette action ne modifie pas la configuration APT.
Jusque-là, seule la demande de Debian est prise en compte.

Depuis le Core, `GET /api/v1/host/unattended-upgrades` sur l’API machine indique
si le réglage est activé (`enabled`), si la planification est opérationnelle
(`active`) et si le Core peut modifier le réglage (`editable`). Le champ
`frequency` indique la fréquence effective (`daily`, `weekly` ou `monthly`).
Le champ `frequency_editable` indique si le changement est disponible. Les champs
`last_update` et `last_run` donnent les dates d’actualisation des dépôts et du
dernier passage réussi au format RFC 3339. Le champ `updated` donne le nombre
de paquets mis à jour. Ces trois champs sont omis si l’information manque.
Les indicateurs `lists_overdue` et `run_overdue` signalent les retards respectifs.
`reboot_required` indique si la box doit redémarrer et `restart_check_available`
si `needrestart` est installé.

Envoyez `{"enabled":true}` ou `{"enabled":false}` en `POST` sur le même chemin.
Pour changer uniquement la fréquence, envoyez par exemple `{"frequency":"weekly"}`.
Pour installer uniquement le diagnostic sur un hôte déjà activé, envoyez
`{"install_diagnostic":true}` sans le champ `enabled`.
La réponse HTTP 202 indique que Jeehost a accepté la demande. Suivez la tâche
avec un `GET` sur l’URL fournie dans l’en-tête `Location`, puis relisez le réglage.

Dans **Services**, analysez le stockage Docker avant de confirmer le nettoyage
des anciennes images proposées. Ce nettoyage conserve vos données.

Le suivi des interventions se trouve dans **Événements**.

## Redémarrer la box automatiquement

Dans **Hôte → Arrêt et redémarrage**, activez **Redémarrage planifié**.
Choisissez une fréquence quotidienne, hebdomadaire ou mensuelle, puis
enregistrez. Jeehost affiche la prochaine échéance à l’heure de la box.
Si vous choisissez le 31, le redémarrage a lieu le dernier jour des mois
plus courts.

Jeedom est temporairement indisponible au redémarrage. Si Jeehost est arrêté
ou qu’une opération bloque le redémarrage à l’heure prévue, il attend la
prochaine échéance.

## EEPROM des Raspberry Pi

Sur un Raspberry Pi compatible, **Hôte** affiche une carte EEPROM : version et
date actives, version disponible localement, canal de l'hôte et dernier contrôle.
La carte est masquée sur les autres machines. Les Pi 4 B, Pi 400, Pi 5 et Pi
500/500+ sont reconnus par leurs informations matérielles. Les Pi plus anciens
et Compute Modules ne sont pas proposés pour cette préparation différée ; leur
procédure matérielle doit être réalisée séparément.

Jeehost vérifie en arrière-plan au démarrage, puis au plus toutes les 24 heures.
**Rechercher** permet un contrôle manuel. L'affichage ne lance aucune commande
EEPROM et une vérification ne prépare ni ne flashe le firmware. Les contrôles
APT et EEPROM ne s'exécutent pas en parallèle avec les autres tâches Jeehost.

Le paquet officiel `rpi-eeprom` fournit les outils de mise à jour et les firmwares
locaux. Raspberry Pi OS doit aussi disposer de `binutils` (`strings`), des outils
Raspberry nécessaires à la lecture de configuration (`raspi-utils`, ou
`raspberrypi-bin` selon la version), de Python et des dépendances déclarées par le
paquet, d'APT, de `util-linux` (`findmnt`) et de systemd. La partition de démarrage
FAT doit être montée en écriture dans `/boot` ou `/boot/firmware`.

Un contrôle APT du seul paquet `rpi-eeprom` complète la comparaison des firmwares
locaux : un paquet plus récent dans les dépôts peut apporter un firmware encore
absent du disque. Un contrôle des dépôts impossible ou ancien est affiché comme
une information indisponible ou périmée, jamais comme une preuve d'absence de mise
à jour. Les informations APT fraîches sont conservées lors d'un simple
redémarrage du service Jeehost ; le contrôle manuel peut les actualiser.

Lorsqu'une mise à jour est disponible, **Mettre à jour l'EEPROM** actualise si
nécessaire le paquet officiel et ses dépendances depuis les dépôts configurés,
puis prépare l'application au prochain redémarrage. Cette action ne lance pas de
mise à jour générale du système et ne demande pas l'arrêt de Jeedom.

Le canal et la configuration du bootloader, notamment l'ordre de démarrage,
sont conservés. Une version figée, un paquet retenu, un service EEPROM masqué,
une configuration personnalisée impossible à garantir ou un flashage immédiat
configuré sur l'hôte bloquent la préparation. Jeehost ne contourne pas ces
protections et n'utilise jamais `rpi-update` ni un téléchargement de firmware
sur GitHub. Pendant l'actualisation du paquet, son service automatique est
protégé temporairement pour éviter qu'un script APT lance un flashage immédiat.

Après préparation, la carte indique **Redémarrage requis**. Utiliser le bouton
existant **Redémarrer la machine** : Jeehost ne redémarre jamais automatiquement.
Une préparation effectuée par les outils système est aussi reconnue et n'est
pas écrasée. La mise à jour générale du système reste bloquée tant que cette
préparation n'est pas réconciliée.

Après le redémarrage Linux, Jeehost relit la version réellement active et vérifie
la cible enregistrée avant d'annoncer la réussite. Une cible inconnue ou un
résultat différent reste signalé ; redémarrer seulement le service Jeehost ne
valide rien. Une préparation interrompue sans fichier préparé peut être réessayée
explicitement après vérification de l'erreur. Aucun flashage ni redémarrage réel
n'est exécuté par les tests.
