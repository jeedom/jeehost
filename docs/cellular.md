# Secours Internet 4G

Dans **Réseau → Secours 4G**, installer la prise en charge, actualiser la liste
des modems, puis renseigner le modem, l’APN et, si
nécessaire, le PIN SIM et les identifiants opérateur. La sélection est automatique : **Ethernet → Wi-Fi client → 4G**. Le secours concerne l’hôte
et ses conteneurs, ainsi que les clients du hotspot lorsqu’il est activé. Il ne transforme pas la machine en passerelle du LAN Ethernet.

## Dépendances à la demande

L’absence de `mmcli` indique **prise en charge non installée**, jamais l’absence
de matériel. Une installation fonctionnelle sans modem reconnu affiche un autre
diagnostic. L’installation n’est déclenchée ni au démarrage ni au branchement USB.

Le bouton installe uniquement les paquets manquants de la liste fixe
`modemmanager`, `usb-modeswitch`, `usb-modeswitch-data`, `ppp`, avec leurs
dépendances Debian, puis active ModemManager. NetworkManager et D-Bus doivent
déjà être opérationnels. Aucun nom de paquet arbitraire n’est accepté par l’API.

La 4G exige **NetworkManager opérationnel et seul gestionnaire réseau**. Le panneau
Réseau propose son installation/activation et la migration des configurations
simples depuis ifupdown/networkd, avec indication du redémarrage nécessaire.
Voir le [guide réseau](network-0.6.md#networkmanager-uniquement).
Les connexions Ethernet/Wi-Fi utilisées doivent être gérées par NM. Aucun choix de connexion principale n’est nécessaire ; les anciennes configurations adoptent automatiquement la nouvelle sélection. La 4G peut aussi fonctionner en l’absence d’Ethernet ou de Wi-Fi client.
Les pilotes du noyau restent un prérequis matériel ; aucun pilote tiers n’est
compilé ou téléchargé par Jeego.

L’opération utilise le verrou commun et les tâches Jeego : progression et erreur
dans Événements, attente bornée des verrous APT, simulation, `--no-remove`,
`--no-install-recommends`, `--no-upgrade`, configurations existantes conservées.
Les origines Debian sont vérifiées contre la version installée. Pas de mise à
niveau générale, purge, autoremove, ajout de dépôt ni redémarrage de la machine.
Il faut disposer d’Internet lors de la préparation des dépendances.

## Surveillance et bascule

Le modem reste connecté en attente. Toutes les vingt secondes, même sans page
ouverte, Jeego teste Internet sur chaque accès Ethernet/Wi-Fi client admissible. DNS et HTTPS sont liés
à l’interface testée ; un succès par la 4G ne valide jamais le retour du lien principal.
Deux destinations HTTPS sont utilisées : Cloudflare puis Google, avec réponse
204 attendue et sans redirection. Les DNS IPv4 de la connexion sont utilisés ;
en leur absence, les sondes utilisent 1.1.1.1/9.9.9.9, uniquement pour ces tests.
Le port de commande du modem est distingué de son interface IP effective
(par exemple ttyUSB2/ppp0 ou cdc-wdm0/wwan0).

Après **trois échecs consécutifs**, Jeego vérifie l’accès Internet du secours
avant de donner la priorité à la 4G, uniquement si aucun accès Ethernet/Wi-Fi n’a Internet. Le retour exige **deux minutes de succès
continus** sur le lien principal. Les délais réels incluent les tests, la
reconnexion éventuelle et l’attente d’une autre opération Jeego.

Le profil GSM appartenant à Jeego est le seul profil mobile modifié : métrique 60000 en attente,
1 en secours, et priorité DNS exclusive en secours. Les routes du réseau local,
les profils Ethernet/Wi-Fi enregistrés et les autres profils mobiles ne sont pas réécrits. Les métriques des connexions Ethernet/Wi-Fi actives sont ajustées temporairement par NetworkManager pour respecter leur priorité et dégrader un accès sans Internet ; elles sont recalculées après reconnexion.
Les interfaces mobiles restent visibles dans les connexions actives, mais le
formulaire IP ordinaire les renvoie vers Secours 4G pour éviter deux gestionnaires
du même profil.
La route IPv6 mobile par défaut est désactivée en attente pour ne pas utiliser
la 4G lorsqu’un accès principal n’a pas d’IPv6. En secours, IPv6 dépend du modem,
de l’APN et de l’opérateur ; l’accès de contrôle initial est IPv4. Une application
exclusivement IPv6 n’est pas garantie avec un forfait IPv4.

Le résolveur de l’hôte doit être géré par NetworkManager pour bénéficier du
changement DNS. Les routes principales de priorité 0/1 ou supérieure ou égale
à 60000 sont refusées. Les routages VPN/policy complexes demandent une validation
spécifique. Le filtrage IPv4 strict effectif (`rp_filter=1`) est refusé sur
l’interface principale : utiliser le mode souple 2 pour `all` ou cette interface.
Jeego ne modifie pas ce réglage système global automatiquement.

Les connexions TCP/VPN/tunnels peuvent devoir se rétablir après bascule. Le
forfait, la réception et l’adressage mobile conditionnent le service ; l’accès
entrant n’est pas garanti. Les reconnexions sont espacées d’au moins une minute.

## SIM, reprise et matériel

Le PIN et le mot de passe sont conservés uniquement dans l’état privé
`/var/lib/jeego/cellular.json` et dans le profil NM privé 0600
`/etc/NetworkManager/system-connections/jeego-cellular-UUID.nmconnection`.
Ils ne figurent ni dans les arguments des processus, ni dans les tâches, ni dans
les réponses web. Laisser un secret vide conserve celui enregistré. Les champs
sont effacés après soumission, changement d’onglet ou déconnexion.

Une tentative de déverrouillage est persistée **avant** l’activation. En cas
d’échec ou d’interruption, aucune boucle ne renvoie le PIN : il faut vérifier
puis enregistrer de nouveau la configuration. Une SIM différente réclame une
validation explicite. Le PUK n’est jamais essayé. Le modem est retrouvé par son
identifiant stable après reboot, sans dépendre du numéro ModemManager courant.
Le déverrouillage automatique nécessite une identité SIM ICCID lisible. Un PIN
explicitement saisi permet une tentative manuelle même si cette identité n’est
pas encore accessible ; elle est relue après déverrouillage. Une identité de
modem ambiguë ou un état de verrouillage inconnu bloque l’activation.

Les changements du profil NM portent les révisions avant/après pour permettre
la reprise après interruption. Un fichier modifié par un tiers est conservé et
signalé. Désactiver coupe la connexion mobile et arrête sa surveillance, tout en
conservant configuration et paquets. Une désactivation interrompue est retentée.

Sur une Luna positivement identifiée, **Allumer le modem Luna** active les
contrôles matériels documentés puis attend son initialisation. Le bouton est
masqué dès qu’un modem est détecté, même sans configuration APN/SIM ou avec le
secours désactivé. Une ancienne requête d’allumage est revérifiée avant toute
commande matérielle et se termine sans toucher l’alimentation si le modem est
déjà reconnu. Aucun contrôle GPIO supposé n’est appliqué aux autres matériels.
Le gestionnaire historique
`jeedomLTE.service` doit être désactivé avant cette prise en charge. Réserver le
modem à la data : la coexistence avec le plugin SMS n’est pas qualifiée et la
documentation Luna la déclare incompatible.

## CLI et validation

```bash
sudo jeego cellular status
sudo jeego cellular install
sudo jeego cellular power  # Luna identifiée seulement
sudo jeego cellular configure --modem /org/freedesktop/ModemManager1/Modem/0 \
  --apn orange --pin-file /root/sim-pin
sudo jeego cellular disable
```

Les fichiers de secrets CLI doivent être réguliers, privés et limités à
256 octets ; les liens symboliques sont refusés. L’option `--password-file`
fournit le mot de passe opérateur sans le placer en argument.

Les tests simulent les commandes : paquets absents/modem absent, installation
contrôlée, secrets, échec PIN sans répétition, verrou commun, trois échecs,
secours sans Internet, retour stable, reprise et changement d’index du modem.
Le parcours Chromium couvre les boutons, erreurs, formulaires et le mobile.
La qualification sur Luna et sur d’autres modems réels reste nécessaire, avec
coupure fibre câble branché, débranchement, reboot, coupure de courant, DNS,
IPv4/IPv6, renouvellement opérateur et reconnexion des conteneurs/tunnels.

## Journaux des bascules

**Logs → Source → Réseau et secours 4G** affiche les bascules effectives, le
retour sur la connexion principale, les reconnexions et les erreurs. Les actions
restent aussi dans **Événements**. Le ZIP de diagnostic inclut `hote/network.log`.
Voir les [limites des journaux](logs.md).

Le [guide du hotspot](hotspot.md) décrit le partage Wi-Fi et son exclusion du mode client.
