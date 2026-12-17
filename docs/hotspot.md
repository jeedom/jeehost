# Partager Internet en Wi-Fi

Le **hotspot** crée un réseau Wi-Fi auquel connecter un téléphone ou un ordinateur.
Il partage l’accès Internet disponible sur la machine, notamment Ethernet ou la 4G.

Dans **Réseau → Hotspot Wi-Fi** :

1. Vérifiez que Jeehost indique une prise en charge du hotspot.
2. Installez les éléments proposés si nécessaire.
3. Désactivez la connexion Wi-Fi de la box si Jeehost le demande.
   Faites cette étape depuis Ethernet pour garder l’accès.
4. Choisissez un nom de réseau, une sécurité et un mot de passe, puis activez le hotspot.

Choisissez **WPA2** pour la compatibilité. WPA3 apparaît seulement si le système
le permet et demande des appareils compatibles.

La première activation est enregistrée automatiquement après vérification.
Une modification ou un arrêt demande une confirmation sous **deux minutes**.

**Modifier le hotspot** permet de changer ses réglages.
Laissez le nouveau mot de passe vide pour conserver celui enregistré.
Vous pouvez aussi afficher le mot de passe actuel.

Le nombre de clients connectés apparaît dans la carte des connexions.
Cliquez sur ce nombre, puis sur **Réserver** à côté d’un appareil pour reprendre
son adresse MAC et son IPv4 actuelle. Dans **Modifier le hotspot**, vous pouvez
aussi ajouter un appareil à la main, modifier une adresse ou retirer une réservation.
Choisissez une IPv4 libre dans le sous-réseau du hotspot.

L’application des modifications reconnecte le hotspot. Confirmez le nouvel
accès sous deux minutes. L’appareil reçoit son adresse réservée lorsqu’il
renouvelle son bail DHCP ou se reconnecte avec la même adresse MAC.
Les réservations sont conservées au redémarrage et réutilisées si le hotspot
est réactivé sur la même interface et le même sous-réseau.

Le partage par la 4G consomme le forfait de la carte SIM.
