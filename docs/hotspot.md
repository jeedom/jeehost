# Hotspot Wi-Fi

Dans **Réseau → Hotspot Wi-Fi**, Jeego propose un point d’accès uniquement si une interface Wi-Fi physique gérée par NetworkManager annonce les capacités **AP et WPA2**. La détection dépend du système/pilote, jamais du nom Luna. Un pilote peut annoncer une capacité et échouer à l’activation : le retour automatique conserve alors l’accès précédent.

Si nécessaire, **Installer la prise en charge du hotspot** installe seulement `dnsmasq-base` et `nftables` manquants, avec la même préparation APT contrôlée que le réseau et la 4G. Aucun redémarrage n’est nécessaire. NetworkManager lance le DHCP/DNS et configure le NAT ; aucun service dnsmasq autonome ni hostapd n’est ajouté.

Si un Wi-Fi client est actif ou configuré pour se reconnecter, le hotspot est bloqué. **Désactiver les connexions Wi-Fi** coupe les clients et désactive leur reconnexion automatique, en conservant leurs paramètres. Cela concerne toutes les radios : le fonctionnement client + hotspot n’est pas pris en charge. Confirmez depuis Ethernet ou la CLI locale sous deux minutes ; sinon les réglages précédents sont rétablis.

Renseignez ensuite le SSID et une clé WPA2, puis activez le hotspot et confirmez sous deux minutes. L’absence de confirmation ou un redémarrage de Jeego interrompant l’opération déclenche le retour arrière. Le profil confirmé est conservé après reboot. La clé reste dans un fichier privé 0600 et n’est pas renvoyée au navigateur.

Le hotspot partage **la connexion Internet disponible : Ethernet en priorité, sinon 4G**. La 4G se prépare dans son propre panneau et n’est pas obligatoire pour partager Ethernet. Sans aucun accès Internet, le hotspot reste un accès local à Jeego/Jeedom. Le partage utilise IPv4 et un sous-réseau `10.42.x.0/24` choisi sans recouvrir les routes existantes de l’hôte, y compris celles des conteneurs. Ce n’est pas un pont transparent avec le LAN.

Avec Docker/iptables, Jeego ajoute deux autorisations limitées à l’interface et au sous-réseau du hotspot dans `DOCKER-USER`, sans changer la politique globale. Elles sont retirées à l’arrêt et réparées si Docker les recrée. Un pare-feu personnalisé peut demander une adaptation locale ; Jeego ne le remplace pas.

Pour revenir au Wi-Fi client, désactivez et confirmez l’arrêt du hotspot avant de connecter le réseau souhaité depuis **Connexion Wi-Fi**. Le bouton d’arrêt conserve le profil hotspot désactivé.

Les tests logiciels utilisent des commandes simulées et un parcours navigateur manuel. La réception, la charge, les bascules Ethernet/4G, le redémarrage et le trafic d’un client réel doivent être qualifiés sur chaque matériel/pilote. Les sessions Internet en cours peuvent se reconnecter lors d’un changement d’accès ; le trafic partagé en 4G consomme le forfait SIM.
