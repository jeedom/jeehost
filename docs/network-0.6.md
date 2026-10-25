# Réseau de l’hôte

La 0.6.0 ajoute l’onglet **Réseau** et les commandes `network` / `wifi`.
Ces fonctions agissent sur l’hôte, indépendamment de Docker et de Jeedom.
Le service Jeego doit être actif ; la CLI lui transmet ses demandes par son
socket Unix root. Le serveur web doit écouter sur `0.0.0.0` ou `::`.

## Connexions actives

Depuis 0.6.2, le haut de la page Réseau affiche les connexions actives, indépendamment
de l’interface sélectionnée pour la configuration : type, nom d’interface, adresses
IPv4/IPv6 et, pour le Wi-Fi, SSID, signal en pourcentage et/ou dBm selon disponibilité.
Une interface simplement activée mais déconnectée n’est pas annoncée comme connectée.

La vitesse Ethernet est lue dans les informations de lien du noyau. Pour le Wi-Fi,
`iw dev INTERFACE link`, lorsqu’il est disponible, fournit les derniers débits radio
émission/réception et le RSSI. Ces lectures sont passives, sans scan forcé ni installation
de paquet. Une vitesse absente ou inconnue n’est pas affichée ; un signal connu à 0 %
reste distinct d’un signal indisponible. Le relevé automatique réseau se fait toutes
les 15 secondes environ ; le bouton Actualiser déclenche aussi un relevé.

Les cartes affichent aussi les **DNS actifs** IPv4/IPv6 observés pour chaque
interface. Une valeur indisponible est signalée explicitement. Le formulaire
distingue les DNS actifs des DNS IPv4 configurés dans le profil ; des serveurs
appris par DHCP ne sont pas transformés en réglages manuels.

Les champs SSID, sécurité et mot de passe utilisent la largeur disponible sur
ordinateur et se disposent sur une seule colonne sur mobile.

## Configuration IPv4

Sélectionner explicitement une interface physique dans Réseau, puis DHCP ou
adresse fixe. En fixe : adresse avec préfixe CIDR, passerelle dans le même
sous-réseau et 1 à 4 DNS IPv4. Les préfixes /1 à /30 sont acceptés ; les adresses
réseau, broadcast, multicast, loopback et link-local sont refusées. Les interfaces
virtuelles et les interfaces rattachées à un bridge/bond ne sont pas modifiées.

```bash
sudo jeego network status
sudo jeego network set --interface eth0 --mode static \
  --address 192.168.1.20/24 --gateway 192.168.1.1 --dns 192.168.1.1,1.1.1.1
# Alternative au CIDR : --address 192.168.1.20 --mask 255.255.255.0
sudo jeego network set --interface eth0 --mode dhcp
# Conserver DHCP pour l'adresse, personnaliser les DNS IPv4 :
sudo jeego network set --interface eth0 --mode dhcp --dns 1.1.1.1,9.9.9.9
# Sans --dns, retour aux DNS automatiques en DHCP.
```

Le sélecteur **Configuration DNS IPv4** est accessible en DHCP et en IP fixe.
NetworkManager permet des DNS personnalisés avec une
adresse DHCP ; les DNS automatiques IPv4 sont alors désactivés sur cette interface.
En IP fixe, 1 à 4 DNS IPv4 sont obligatoires. Les DNS et paramètres IPv6 restent
conservés. Les changements DNS suivent la même confirmation sous 120 secondes.


La CLI répond **demande acceptée**, pas « changement terminé ». Consulter
`jeego network status` et l’historique pour le résultat. L’identifiant à confirmer
est `network.pending.id` dans `jeego status`, ou `pending.id` dans `network status`.

## Confirmation et retour automatique

Avant toute mutation, Jeego enregistre sur disque l’ancienne configuration et
l’intention de retour. Il attend brièvement avant d’appliquer pour laisser à
l’interface le temps d’afficher la future URL. La période de validation
est de **120 secondes après la fin de l’application**. L’activation NetworkManager
dispose de 90 secondes ; elle n’est plus interrompue après 15 secondes.
La première activation d’un hotspot est conservée automatiquement après
vérification de l’interface et de son adresse, sans confirmation utilisateur.
Une modification de son nom ou de sa clé exige toujours une confirmation.

Ouvrir la nouvelle adresse et cliquer **Confirmer cet accès**. En fixe, une
requête reçue sur l’ancienne IP ne confirme pas le changement. En DHCP/Wi-Fi,
la requête doit arriver sur une adresse de l’interface modifiée. Les en-têtes
transmis par un proxy ne servent pas de preuve. Une déconnexion Wi-Fi peut
être confirmée depuis Ethernet. Une console locale permet aussi :

```bash
sudo jeego network confirm --id IDENTIFIANT
sudo jeego network cancel --id IDENTIFIANT
```

Fermer le navigateur ne coupe pas la tâche. Sans confirmation, en cas d’échec
ou à l’arrêt du service, Jeego tente de restaurer l’ancien réseau. Après crash
ou reboot, un changement non confirmé est immédiatement rétabli par le service,
sans attendre la fin du délai. Une confirmation déjà enregistrée est conservée.
Si le gestionnaire réseau est indisponible, l’intention reste sur disque et la
reprise est retentée. Les autres opérations Jeego restent bloquées tant que le
retour réseau n’est pas terminé. Un fichier modifié par un tiers n’est pas écrasé.

## NetworkManager uniquement

L’inventaire systemd est limité aux gestionnaires réseau et à leurs instances.
Un échec de lecture reste distinct d’un conflit : une expiration affiche
`context deadline exceeded`, une annulation `context canceled`. Ces erreurs
ne justifient pas à elles seules une nouvelle migration ou un redémarrage.

La migration vérifie aussi les profils enregistrés sur disque : une interface
reconnue ou une connexion temporaire ne remplace pas un profil persistant.
Un Ethernet sans profil reçoit l’import de son ancienne configuration, ou un
profil DHCP s’il n’existe aucune source. Un profil inactif existant est conservé ;
une association ambiguë suspend la préparation avant toute désactivation.

Jeego utilise désormais **NetworkManager uniquement** pour modifier IPv4 et
le Wi-Fi. Les anciens formats sont lus pour une migration ponctuelle ; ils ne
constituent plus des moteurs de configuration. Une transaction ifupdown/networkd
créée avant cette évolution conserve son retour arrière de compatibilité.

Le panneau **Gestion du réseau par NetworkManager** indique son état et propose
**Installer NetworkManager**, **Activer NetworkManager** ou **Désactiver les
gestionnaires concurrents**. L’absence du paquet n’est pas interprétée comme
l’absence d’interface. Rien n’est installé automatiquement à la découverte du
matériel ou au démarrage. L’installation explicite utilise uniquement la liste
`network-manager`, `wpasupplicant`, `iproute2` et leurs dépendances Debian, sous
le verrou commun, avec simulation APT, origines contrôlées, sans suppression ni
mise à niveau générale. Internet est nécessaire pour télécharger les paquets.

Le besoin de redémarrage est affiché **avant** l’action et dans son résultat :

- Si un ancien gestionnaire tourne ou qu’une interface doit être
  migrée dans un NetworkManager déjà démarré, les profils sont préparés sans arrêter le réseau actuel. La bascule
  attend le redémarrage explicite depuis **Hôte** ou la console.
- Si NetworkManager peut gérer la machine directement et qu’aucun concurrent
  n’est actif, il est démarré si nécessaire : aucun redémarrage n’est requis.

Les services ifupdown (`networking`, `ifup@`), networkd et son socket/attente,
ConnMan, dhcpcd, dhclient, Wicd, wmsgd (Luna), iwd et les instances de
wpa_supplicant par interface sont désactivés lorsqu’ils sont activés puis
**masqués durablement** pour éviter leur relance. Leurs instances sont aussi
inventoriées. Aucun arrêt à chaud de ces gestionnaires n’est effectué pendant
la préparation. Le service global `wpa_supplicant`, utilisé par NetworkManager,
`systemd-resolved` et Docker sont conservés.

Le passage depuis les configurations simples Ethernet ifupdown/networkd
importe DHCP, IPv4/IPv6 statiques, DNS, domaines, métriques et MTU/MAC reconnus.
Les profils NM existants sont conservés. Les bridges/bonds, anciens Wi-Fi,
fichiers générés, hooks, routes supplémentaires et options non reconnues sont
refusés **avant toute désactivation** avec une explication. Une configuration
complexe nécessite une migration administrateur. Les anciens fichiers ne sont
jamais réécrits. DHCP peut attribuer une autre adresse après la migration.

L’état privé `network-setup.json` conserve les fichiers/unités d’origine avant
mutation, en mode 0600. Les profils importés sont eux aussi privés (0600).
Les masques NetworkManager persistants et temporaires empêchent APT de le
lancer avant la préparation complète, y compris après un reboot interrompant
l’installation. **Annuler la préparation** restaure les réglages précédents.
Après bascule, Jeego vérifie NetworkManager, les masques des concurrents, les
profils, les familles IP précédemment actives et les adresses statiques attendues.
Sans résultat sous deux minutes, la configuration et les services précédents
sont restaurés. Cette validation locale ne teste pas l’accès Internet. Les
paquets installés restent disponibles ; un NM nouvellement installé est bloqué
après retour arrière. Un fichier modifié par un tiers n’est pas écrasé et une
reprise incomplète reste signalée.

L’installation reprend après interruption sur le même démarrage. Un reboot
avant la fin de la préparation déclenche la restauration. La surveillance 4G,
les modifications IP/Wi-Fi et les mises à jour automatiques Jeego attendent la
fin de la migration. La vérification et le retour ne dépendent pas du navigateur.

```bash
sudo jeego network status                 # objet public setup
sudo jeego network install-manager        # action explicite, suivie dans Événements
sudo jeego network cancel-setup           # annuler avant validation définitive
```

Pour les changements IPv4 ordinaires, Jeego clone le profil actif, conserve
IPv6 et l’original et refuse les routes/règles IPv4 personnalisées ou les profils
partagés. Ethernet sans profil peut recevoir un premier profil. Les candidats
annulés sont supprimés ; aucun nettoyage global de profils n’est effectué.

## Wi-Fi

Depuis la 0.6.1, le panneau Wi-Fi apparaît dès qu’une interface Wi-Fi prise en
charge est sélectionnée, sur tous les hôtes. Aucun modèle ou marqueur Luna
n’est requis. NetworkManager et la radio Wi-Fi doivent être disponibles sur
l’hôte ; Jeego n’installe pas un autre gestionnaire implicitement.

Le sélecteur indique la radio `phy` lorsqu’elle est disponible. Plusieurs
interfaces, par exemple `wlan0` et `wlan1`, peuvent partager `phy0` : ce sont
alors deux interfaces logiques de la même radio. Jeego les conserve toutes
deux dans le sélecteur et indique le partage, sans les présenter comme deux
cartes physiques. Les interfaces Docker et les membres de bridge/bond
restent exclus.

Rechercher les réseaux, sélectionner le SSID, saisir la clé masquée et connecter.
Les réseaux ouverts, WPA/WPA2 personnel et WPA3 personnel sont pris en charge
selon les capacités de NetworkManager et du matériel. WEP et l’authentification
entreprise ne sont pas gérés. Le changement de réseau crée un nouveau profil,
sans supprimer les anciens ni reconfigurer Ethernet. La nouvelle connexion
utilise DHCP et la configuration IPv6 automatique du nouveau réseau.

```bash
sudo jeego wifi status
sudo jeego wifi scan --interface wlan0
# Le résultat du scan est dans scans.wlan0 de network status.
sudo jeego network status
# Créer un fichier privé /root/wifi-key avec votre éditeur ; pas de clé dans les arguments.
sudo chmod 600 /root/wifi-key
sudo jeego wifi connect --interface wlan0 --ssid 'Mon réseau' \
  --password-file /root/wifi-key
# Réseau ouvert : --security open, sans password-file. WPA3 : --security sae.
sudo jeego wifi disconnect --interface wlan0
```

Le secret est écrit dans le profil NetworkManager en mode 0600. Il n’est
transmis à aucun processus par ses arguments et ne figure ni dans les tâches,
ni dans les réponses de lecture, ni dans les erreurs Jeego. Le fichier de clé
fourni en CLI reste à la charge de son propriétaire. Une déconnexion désactive
la connexion courante, sans désactiver globalement la radio ni supprimer les
profils ; NetworkManager peut reconnecter les profils au prochain démarrage.

## Validation

Tests automatisés : validation IPv4/masques, confirmations depuis la nouvelle
IP et depuis la CLI, timeouts/échecs, reprise après interruption, verrou commun,
retour incomplet conservé et retenté, protections des fichiers et profils,
conservation IPv6, Wi-Fi indépendant du modèle, radios partagées, absence de secrets dans les lectures/erreurs,
scan/SSID et parcours Chromium ordinateur/mobile. Les commandes système sont
simulées ; ces tests ne qualifient pas le matériel.

La recette réseau réelle sur Debian 11/12/13, amd64/arm64, pour NetworkManager et les migrations
depuis ifupdown/networkd, ainsi que la recette Wi-Fi sur les différents matériels et les coupures électriques
restent à réaliser. La publication sur le canal normal permet les essais ;
ce jalon 0.x ne vaut pas qualification de la future 1.0.

## Priorité Internet et hotspot — 0.23

Jeego sélectionne automatiquement Ethernet, puis Wi-Fi client, puis 4G. Les contrôles Internet liés à chaque interface distinguent une coupure opérateur d’un simple câble branché. Trois échecs consécutifs dégradent une connexion ; son retour prioritaire exige deux minutes de succès. Les métriques et priorités DNS sont ajustées sur les connexions actives sans réécrire les profils enregistrés. Les interfaces LAN sans route par défaut, les bridges/bonds et les routes personnalisées ne sont pas repris automatiquement.

Le panneau **Hotspot Wi-Fi** n’autorise l’activation que si NetworkManager annonce le support AP/WPA2 sur une interface physique admissible. L’installation des dépendances est explicite. Wi-Fi client et hotspot sont exclusifs ; le bouton de désactivation conserve les profils clients, mais coupe leurs reconnexions automatiques. Voir [Hotspot Wi-Fi](hotspot.md).
