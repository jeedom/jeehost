# Gérer les services

L’onglet **Services** affiche les services installés, leur état et leur consommation.

Le bouton **ⓘ** affiche les montages, le réseau, les ports, les droits et les limites du conteneur.
Il est aussi disponible sur la carte Jeedom dans **Accueil**. Pour un service avec
plusieurs conteneurs, dépliez **Conteneurs** pour consulter chacun d’eux.
Les informations sont lues au clic ; **Actualiser** recharge la configuration.
Les variables d’environnement et les commandes restent privées.

Si Docker est absent, installez-le depuis le bloc **Moteur Docker**.
Vous pourrez ensuite installer Jeedom depuis **Accueil** ou ajouter des services ici.

Pour en ajouter un, cliquez sur **Ajouter un service**, choisissez-le,
renseignez les informations demandées et lancez l’installation.

| Service | À quoi sert-il ? |
| --- | --- |
| Redis | Fournir un stockage rapide aux applications qui en ont besoin. |
| ZeroTier | Relier la machine à un réseau privé distant. |
| Cloudflared | Relier un service à un tunnel Cloudflare. |
| FRP — Accès distant Jeedom | Accéder à Jeedom avec les identifiants du service DNS Jeedom. |
| VS Code | Modifier des fichiers depuis un navigateur. |

## Services fournis par les plugins

Le plugin transmet à Jeego la description de son service, avec l’image et
les réglages qu’il utilise. Une fois déclaré, le service apparaît dans
**Services** de Jeego où sont accessibles son état et ses journaux.

Pour **Mosquitto**, choisissez **Broker géré par Jeego** dans MQTT Manager et
lancez la préparation de la configuration depuis le plugin.

Pour **LNS**, lancez [le déploiement de ChirpStack](lns.md) depuis le plugin.

Pour **Z-Wave JS UI**, sélectionnez le port du contrôleur ou l’adresse de la
passerelle TCP dans le plugin Z-Wave JS. Le plugin prépare les paramètres MQTT
et les clés du réseau dans son dossier `data/store` avant l’installation du
service. Ce même dossier conserve le cache du réseau et les sauvegardes NVM
lors des mises à jour. Le service utilise le port HTTP 8091.

Pour **Zigbee2MQTT**, ouvrez **JeeZigbee** et choisissez l’installation locale
avec un coordinateur USB ou une passerelle réseau. Lancez les dépendances
depuis le plugin. Jeego déploie l’image officielle, utilise les fichiers Zigbee
dans le dossier de données du plugin et rend accessibles les journaux du
conteneur dans **Services**. Le réseau de l’hôte conserve l’accès au broker
configuré dans MQTT Manager et le port d’interface choisi dans JeeZigbee.
Les réglages du coordinateur et la version souhaitée restent dans JeeZigbee. La
version est mise à jour en relançant les dépendances. Retirer le service dans
Jeego conserve la base Zigbee et la configuration sur le stockage Jeedom.

Pour **Matter Server**, ouvrez le plugin **JeeMatter** dans Core UI et lancez
sa mise en service. Jeego utilise l’image officielle en réseau hôte pour la
découverte IPv6 et multicast. L’API du serveur écoute sur la boucle locale
au port 5580. Docker initialise le volume de données déclaré par l’image et
Jeego réutilise ce volume lors de la recréation du conteneur. Les journaux sont
disponibles dans **Services**.

Pour appairer une prise Wi-Fi neuve en Bluetooth, démarrez BlueZ sur la box
et vérifiez que l’adaptateur est disponible et allumé. Dans **JeeMatter →
Configuration → Service Matter**, renseignez le numéro HCI, par exemple
`0` pour `hci0`. Laissez le champ vide pour désactiver le Bluetooth.

## FRP

Pour **FRP**, renseignez votre utilisateur et votre mot de passe DNS, puis le
ou les serveurs relais. Séparez-les par des virgules, dans l’ordre de préférence :
`jeeprdfrp-01.eu.jeedom.link,jeeprdfrp-02.eu.jeedom.link`.
L’image est publique : aucun compte GitHub n’est nécessaire.
Arrêtez l’ancien accès DNS avant de démarrer ce client.
Le certificat du relais est inclus dans l’image : aucun fichier à copier
ni chemin de certificat à renseigner.
Le client réessaie automatiquement après une panne réseau ou du relais,
en passant au suivant dans la liste. Il conserve le relais actif après un
redémarrage et reste sur un relais de secours tant qu’il fonctionne.
Un refus d’autorisation arrête les tentatives, même après un redémarrage.
Son état décrit le conteneur ; vérifiez aussi votre accès distant.

Pour activer plusieurs relais sur un ancien service FRP, mettez à jour les
serveurs, l’image client et Jeego. Dans **Images et configuration**, renseignez
la liste des relais et cliquez sur **Appliquer la configuration**.

## Exploitation

Les services redémarrent automatiquement après un reboot de la box.
Un service arrêté volontairement reste arrêté.

Chaque carte propose les actions disponibles : démarrer, arrêter, redémarrer
et lire les journaux. L’icône de lien ouvre l’interface du service lorsqu’elle existe.
**Conteneurs** affiche les composants d’un service qui en possède plusieurs.

**Images et configuration** donne accès aux réglages et aux mises à jour.
Retirer un service conserve ses données. Analysez ensuite le stockage Docker
pour nettoyer ses images devenues inutiles et libérer de la place.

Les autres applications Docker déjà présentes apparaissent aussi ici.
Les commandes disponibles dépendent de leur installation.
