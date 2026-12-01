# Utiliser un secours 4G

La 4G permet à la machine et à Jeedom de garder Internet quand Ethernet et
le Wi-Fi ne donnent plus accès à Internet.
Il faut un modem compatible et une carte SIM avec un forfait de données.

1. Ouvrez **Réseau → Secours 4G**.
2. Installez la prise en charge proposée si nécessaire.
3. Sélectionnez le modem et renseignez l’**APN** fourni par votre opérateur.
4. Ajoutez le code PIN et les identifiants opérateur seulement s’ils sont nécessaires.
5. Activez le secours et vérifiez son état.

La bascule se fait après plusieurs contrôles en échec.
Jeego revient à la connexion prioritaire après **deux minutes d’accès stable**.
Certaines applications peuvent devoir se reconnecter.
Quand le contrôle Internet est désactivé, la 4G prend le relais dès qu’Ethernet
et le Wi-Fi client n’ont plus de route par défaut. Une box équipée uniquement
d’un hotspot Wi-Fi et d’une 4G configurée continue à utiliser la 4G.

Avec le contrôle Internet actif, si le modem reste connecté sans Internet, Jeego tente jusqu’à trois reconnexions
espacées. Si l’erreur persiste, vérifiez le modem puis enregistrez de nouveau le secours.

Après une erreur de PIN, vérifiez le code avant de réessayer.
Le trafic 4G consomme le forfait de la carte SIM.

Les bascules et erreurs sont visibles dans les [journaux](logs.md).
