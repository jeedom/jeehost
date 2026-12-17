# Utiliser un secours 4G

La 4G permet à la machine et à Jeedom de garder Internet quand Ethernet et
le Wi-Fi ne donnent plus accès à Internet.
Il faut un modem compatible et une carte SIM avec un forfait de données.

1. Ouvrez **Réseau → Secours 4G**.
2. Installez la prise en charge proposée si nécessaire.
3. Sélectionnez le modem. Laissez l’**APN** vide pour utiliser le profil par défaut de l’abonnement ou renseignez celui demandé par votre opérateur.
4. Ajoutez le code PIN et les identifiants opérateur seulement s’ils sont nécessaires.
5. Activez le secours et vérifiez son état.

Jeehost demande automatiquement IPv4 et IPv6. Une seule des deux suffit pour
établir la connexion. Si une ancienne configuration impose un APN inutile,
effacez-le et enregistrez de nouveau le secours.

La bascule se fait après trois contrôles en échec. Avant de donner la priorité
à la 4G, Jeehost vérifie la résolution DNS et l’accès HTTPS via le modem.
Avec une connexion uniquement IPv6, les services disponibles uniquement en IPv4
restent inaccessibles sans traduction d’adresses par le réseau.
Jeehost revient à la connexion prioritaire après **deux minutes d’accès stable**.
Certaines applications peuvent devoir se reconnecter.
Quand le contrôle Internet est désactivé, la 4G prend le relais dès qu’Ethernet
et le Wi-Fi client n’ont plus de route par défaut. Une box équipée uniquement
d’un hotspot Wi-Fi et d’une 4G configurée continue à utiliser la 4G.

Avec le contrôle Internet actif, si le modem reste connecté sans Internet, Jeehost tente jusqu’à trois reconnexions
espacées. Si l’erreur persiste, vérifiez le modem puis enregistrez de nouveau le secours.

Après une erreur de PIN, vérifiez le code avant de réessayer.
Le trafic 4G consomme le forfait de la carte SIM.

Les bascules et erreurs sont visibles dans les [journaux](logs.md).
