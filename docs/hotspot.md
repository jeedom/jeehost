# Hotspot Wi-Fi

Dans **Réseau → Hotspot Wi-Fi**, Jeego propose un point d’accès uniquement si une interface Wi-Fi physique gérée par NetworkManager annonce les capacités **AP et WPA2**. La détection dépend du système/pilote, jamais du nom Luna. Un pilote peut annoncer une capacité et échouer à l’activation : le retour automatique conserve alors l’accès précédent.

Si nécessaire, **Installer la prise en charge du hotspot** installe seulement `dnsmasq-base`, `nftables` et `iw` manquants, avec la même préparation APT contrôlée que le réseau et la 4G. `iw` permet de lire les clients associés. Aucun redémarrage n’est nécessaire. NetworkManager lance le DHCP/DNS et configure le NAT ; aucun service dnsmasq autonome ni hostapd n’est ajouté.

Si un Wi-Fi client est actif ou configuré pour se reconnecter, le hotspot est bloqué. **Désactiver les connexions Wi-Fi** coupe les clients et désactive leur reconnexion automatique, en conservant leurs paramètres. Cela concerne toutes les radios : le fonctionnement client + hotspot n’est pas pris en charge. Confirmez depuis Ethernet ou la CLI locale sous deux minutes ; sinon les réglages précédents sont rétablis.

Plusieurs interfaces (`wlan0`, `wlan1`…) peuvent partager une seule radio physique.
Même sans connexion client, une interface inutilisée peut continuer ses recherches
Wi-Fi et perturber le hotspot. Jeego détecte les interfaces partageant exactement
la radio du hotspot via `phy80211` et les retire de la gestion NetworkManager
pendant son utilisation. Une politique ciblée conserve cet état après reboot,
sans redémarrer NetworkManager. L’arrêt du hotspot ou un retour arrière restaure
les états de gestion précédents ; une interface déjà non gérée le reste. Les
autres cartes Wi-Fi et les connexions Ethernet/4G ne sont pas modifiées. Un
hotspot existant bénéficie de cette protection lors du prochain contrôle réseau.

Renseignez ensuite le SSID, le niveau WPA2 ou WPA3 personnel et sa clé, puis activez le hotspot. **La première activation ne demande aucune confirmation** : Jeego vérifie que NetworkManager a activé le profil sur la bonne interface avec l’adresse attendue, puis conserve la configuration. Une activation échouée ou interrompue avant cet enregistrement est annulée automatiquement. Le profil et sa clé sont conservés après reboot, dans le keyfile privé 0600 de NetworkManager.

**WPA3 est proposé uniquement avec wpa_supplicant 2.10 ou ultérieur.** Les versions antérieures, notamment la 2.9 de Debian 11, présentent un défaut de transmission de la clé SAE en mode point d’accès : le hotspot peut apparaître actif alors que les téléphones échouent à s’y connecter. Jeego lit la version installée et explique dans le formulaire pourquoi seul WPA2 est disponible. Une version indéterminée bloque également WPA3, sans bloquer WPA2. Cette vérification ne met aucun paquet à jour et ne garantit pas la compatibilité SAE/PMF du pilote ou des téléphones. Un hotspot déjà configuré en WPA3 reste inchangé : utilisez **Modifier le hotspot**, choisissez WPA2 et appliquez la modification pour le corriger.

Le panneau Hotspot résume le nom, la sécurité, l’interface et l’adresse locale, puis donne accès au **Mot de passe enregistré**. **Afficher** lit cette clé uniquement au clic, dans la session root authentifiée ; **Masquer** l’efface du navigateur. Elle est aussi effacée à la sortie de Réseau, au masquage de la page, à la déconnexion ou si le profil change. Elle ne figure jamais dans les relevés, tâches, journaux ou l’API machine. Le champ de saisie dispose également d’un bouton Afficher/Masquer.

**Modifier le hotspot** transforme directement les valeurs du résumé en champs de saisie, au même emplacement et sans fond vert. **Annuler** revient aux valeurs enregistrées sans appliquer le brouillon. Aucun second formulaire n’est ajouté en dessous. Il est possible de changer le nom, la sécurité et la clé. **Laissez le champ du nouveau mot de passe vide pour conserver la clé enregistrée**, sans devoir l’afficher. Le nouveau niveau de sécurité doit accepter cette clé ; par exemple, une PSK WPA2 de 64 chiffres hexadécimaux impose une nouvelle passphrase pour WPA3. Cette modification exige une confirmation sous **deux minutes après activation**, depuis Ethernet, le nouvel accès Wi-Fi ou la CLI locale. Le bandeau de confirmation se trouve en haut de l’interface, avant les onglets, et son décompte reste actif sur tous les onglets. Il ne propose aucun lien vers Réseau pour le hotspot. Sans confirmation, l’ancien profil, sa clé, son adresse et son partage sont rétablis. Les anciens profils restent enregistrés avec leur reconnexion automatique désactivée. Pour changer de radio/interface, arrêtez d’abord le hotspot.

Dans **Réglages réseau**, le sélecteur **Connexion à configurer** regroupe les interfaces de connexion. Le Wi-Fi sélectionné affiche ses réglages de connexion dans cette même section, avant les réglages IP/DNS. Lorsque le hotspot est activé, son interface et les interfaces de sa radio partagée sont retirées de ce sélecteur. Les modems sont réglés dans Secours 4G.

L’activation NetworkManager dispose de 90 secondes, sans consommer le délai de confirmation. Le profil utilise la bande 2,4 GHz, le canal 6 et RSN/CCMP, sans économie d’énergie Wi-Fi. WPA2 désactive PMF pour la compatibilité ; WPA3 utilise SAE et exige PMF, un système/pilote et des clients compatibles. Jeego ne rétrograde jamais une demande WPA3 vers WPA2. Les propriétés actives peuvent mettre quelques instants à se stabiliser : Jeego les attend au plus cinq secondes. L’état « Actif » exige une observation de la connexion active. Ces réglages doivent encore être validés avec les appareils clients réels.

La carte **Hotspot · SSID** conserve l’adresse IP locale et les débits, sans DNS ni signal Wi-Fi client. Le hotspot est exclu du compteur des connexions actives, y compris lorsqu’il constitue le seul accès local. Le bouton **Ouvrir** du panneau Hotspot est supprimé.

Le nombre **Clients connectés**, accessible uniquement dans la carte Connexions en haut de Réseau, ouvre un tableau **Nom du client / Adresse MAC / Adresse IP**. Il suit les relevés réseau existants, sans collecte supplémentaire au clic ni historique des clients. Seules les stations associées observées par `iw dev INTERFACE station dump` sont comptées ; les stations explicitement non authentifiées/associées/autorisées sont exclues. Les anciens baux DHCP ne créent jamais de client connecté.

Le nom et l’IPv4 proviennent des baux DHCP non expirés de NetworkManager (`/var/lib/NetworkManager/dnsmasq-INTERFACE.leases`). Sans bail, l’IPv4 peut être retrouvée dans la table des voisins de cette seule interface, sans scan ni requête DNS. Un nom non transmis reste **Nom indisponible** ; une adresse absente reste **Indisponible**. Une erreur du pilote ou l’absence d’`iw` affiche **Clients indisponibles**, jamais un faux zéro ; utilisez alors le bouton d’installation si `iw` est manquant. La lecture des clients ne change pas l’état actif du hotspot.

Le hotspot partage **la connexion Internet disponible : Ethernet en priorité, sinon 4G**. La 4G se prépare dans son propre panneau et n’est pas obligatoire pour partager Ethernet. Sans aucun accès Internet, le hotspot reste un accès local à Jeego/Jeedom. Le partage utilise IPv4 et un sous-réseau `10.42.x.0/24` choisi sans recouvrir les routes existantes de l’hôte, y compris celles des conteneurs. Ce n’est pas un pont transparent avec le LAN.

Avec Docker/iptables, Jeego ajoute deux sauts limités à l’interface et au sous-réseau du hotspot dans `DOCKER-USER`, vers sa propre chaîne d’autorisation, sans changer la politique globale ni dépendre des extensions noyau `comment`/`conntrack` pour créer les règles. Le match `state` suit le partage NetworkManager des noyaux anciens. Elles sont retirées à l’arrêt et réparées si Docker les recrée. Un pare-feu personnalisé peut demander une adaptation locale ; Jeego ne le remplace pas.

Pour revenir au Wi-Fi client, désactivez et confirmez l’arrêt du hotspot avant de connecter le réseau souhaité depuis **Connexion Wi-Fi**. Le bouton d’arrêt conserve le profil hotspot désactivé.

Les tests logiciels utilisent des commandes simulées et un parcours navigateur manuel. La réception, la charge, les bascules Ethernet/4G, le redémarrage et le trafic d’un client réel doivent être qualifiés sur chaque matériel/pilote. Les sessions Internet en cours peuvent se reconnecter lors d’un changement d’accès ; le trafic partagé en 4G consomme le forfait SIM.

## Diagnostic des journaux sur un noyau embarqué

- `AP-STA-CONNECTED`, suivi de `DHCPACK`, confirme une association Wi-Fi et une
  adresse attribuée à ce client. Une simple offre `DHCPOFFER` ne confirme pas
  l’acceptation du bail. `AP-STA-DISCONNECTED` seul ne donne pas la cause du départ.
- `ap_scan=2` est un avertissement de wpa_supplicant ; vérifier la suite du
  journal (`AP-ENABLED`, client connecté) avant de conclure à un échec.
- `chown of PID file ... Operation not permitted` peut provenir de la restriction
  `CAP_CHOWN` de l’unité NetworkManager Debian. Ce message n’arrête pas dnsmasq.
- Des échecs `modprobe` peuvent coexister avec des fonctions intégrées au noyau.
  Contrôler les tables/règles réelles plutôt que déduire leur absence de ce seul
  message. Les helpers FTP/IRC/SIP ne sont pas nécessaires à un accès web ordinaire.
- Une commande iptables `REJECT` en échec reste une limite réelle du pare-feu
  fourni par le noyau. Jeego ne masque pas cette erreur et ne change pas les
  politiques globales pour la contourner. Vérifier séparément le trafic Internet
  depuis le client et les règles de partage NetworkManager/Docker.
