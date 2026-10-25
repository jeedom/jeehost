# Hotspot Wi-Fi

Dans **Réseau → Hotspot Wi-Fi**, Jeego propose un point d’accès uniquement si une interface Wi-Fi physique gérée par NetworkManager annonce les capacités **AP et WPA2**. La détection dépend du système/pilote, jamais du nom Luna. Un pilote peut annoncer une capacité et échouer à l’activation : le retour automatique conserve alors l’accès précédent.

Si nécessaire, **Installer la prise en charge du hotspot** installe seulement `dnsmasq-base` et `nftables` manquants, avec la même préparation APT contrôlée que le réseau et la 4G. Aucun redémarrage n’est nécessaire. NetworkManager lance le DHCP/DNS et configure le NAT ; aucun service dnsmasq autonome ni hostapd n’est ajouté.

Si un Wi-Fi client est actif ou configuré pour se reconnecter, le hotspot est bloqué. **Désactiver les connexions Wi-Fi** coupe les clients et désactive leur reconnexion automatique, en conservant leurs paramètres. Cela concerne toutes les radios : le fonctionnement client + hotspot n’est pas pris en charge. Confirmez depuis Ethernet ou la CLI locale sous deux minutes ; sinon les réglages précédents sont rétablis.

Renseignez ensuite le SSID, le niveau WPA2 ou WPA3 personnel et sa clé, puis activez le hotspot. **La première activation ne demande aucune confirmation** : Jeego vérifie que NetworkManager a activé le profil sur la bonne interface avec l’adresse attendue, puis conserve la configuration. Une activation échouée ou interrompue avant cet enregistrement est annulée automatiquement. Le profil est conservé après reboot. La clé reste dans un fichier privé 0600 et n’est pas renvoyée au navigateur.

**Modifier le hotspot** permet de changer son nom et sa clé ; renseignez la clé à utiliser avec le nouveau nom. Cette modification exige une confirmation sous **deux minutes après activation**, depuis Ethernet, le nouvel accès Wi-Fi ou la CLI locale. Sans confirmation, l’ancien profil, sa clé, son adresse et son partage sont rétablis. Les anciens profils restent enregistrés avec leur reconnexion automatique désactivée.

L’activation NetworkManager dispose de 90 secondes, sans consommer le délai de confirmation. Le profil utilise la bande 2,4 GHz, le canal 6 et RSN/CCMP, sans économie d’énergie Wi-Fi. WPA2 désactive PMF pour la compatibilité ; WPA3 utilise SAE et exige PMF, un système/pilote et des clients compatibles. Jeego ne rétrograde jamais une demande WPA3 vers WPA2. Les propriétés actives peuvent mettre quelques instants à se stabiliser : Jeego les attend au plus cinq secondes. L’état « Actif » exige une observation de la connexion active, et le lien d’accès affiche l’adresse du hotspot. Ces réglages doivent encore être validés avec les appareils clients réels.

Le hotspot partage **la connexion Internet disponible : Ethernet en priorité, sinon 4G**. La 4G se prépare dans son propre panneau et n’est pas obligatoire pour partager Ethernet. Sans aucun accès Internet, le hotspot reste un accès local à Jeego/Jeedom. Le partage utilise IPv4 et un sous-réseau `10.42.x.0/24` choisi sans recouvrir les routes existantes de l’hôte, y compris celles des conteneurs. Ce n’est pas un pont transparent avec le LAN.

Avec Docker/iptables, Jeego ajoute deux sauts limités à l’interface et au sous-réseau du hotspot dans `DOCKER-USER`, vers sa propre chaîne d’autorisation, sans changer la politique globale ni dépendre des extensions noyau `comment`/`conntrack` pour créer les règles. Le match `state` suit le partage NetworkManager des noyaux anciens. Elles sont retirées à l’arrêt et réparées si Docker les recrée. Un pare-feu personnalisé peut demander une adaptation locale ; Jeego ne le remplace pas.

Pour revenir au Wi-Fi client, désactivez et confirmez l’arrêt du hotspot avant de connecter le réseau souhaité depuis **Connexion Wi-Fi**. Le bouton d’arrêt conserve le profil hotspot désactivé.

Les tests logiciels utilisent des commandes simulées et un parcours navigateur manuel. La réception, la charge, les bascules Ethernet/4G, le redémarrage et le trafic d’un client réel doivent être qualifiés sur chaque matériel/pilote. Les sessions Internet en cours peuvent se reconnecter lors d’un changement d’accès ; le trafic partagé en 4G consomme le forfait SIM.
