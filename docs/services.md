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
| Mosquitto | Échanger les messages MQTT utilisés par des équipements et plugins. |
| Redis | Fournir un stockage rapide aux applications qui en ont besoin. |
| [LNS / ChirpStack](lns.md) | Gérer des équipements LoRaWAN. |
| ZeroTier | Relier la machine à un réseau privé distant. |
| Cloudflared | Relier un service à un tunnel Cloudflare. |
| FRP — Accès distant Jeedom | Accéder à Jeedom avec les identifiants du service DNS Jeedom. |
| VS Code | Modifier des fichiers depuis un navigateur. |

Installez les services dont vous avez besoin.
Pour Mosquitto, préparez d’abord le mode **Broker géré par Jeego**
dans le plugin **MQTT Manager** de Jeedom.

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
