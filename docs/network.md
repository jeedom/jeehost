# Configurer le réseau

L’onglet **Réseau** affiche les connexions, leurs adresses et leur état.

Jeego privilégie automatiquement **Ethernet**, puis le **Wi-Fi**, puis la
[4G](cellular.md), selon l’accès Internet disponible.

Sur une box isolée, décochez **Vérifier l’accès Internet** dans **Réglages
réseau**. Jeego arrête ses sondes externes et utilise les routes disponibles.
Ethernet reste prioritaire sur le Wi-Fi client. La 4G configurée prend le relais
quand ces connexions n’ont pas de route par défaut. Un hotspot Wi-Fi reste un
accès local et laisse la 4G fournir Internet.

## Préparer la gestion réseau

Si le bouton **Installer NetworkManager** ou une préparation est proposé,
suivez les indications. C’est le composant utilisé par Jeego pour gérer les connexions.
Redémarrez la machine si Jeego le demande.

## Ethernet et Wi-Fi

Dans les réglages de la connexion choisie :

- gardez l’adresse automatique pour une installation habituelle ;
- utilisez une adresse fixe uniquement si vous connaissez les paramètres du réseau ;
- pour le Wi-Fi, sélectionnez le réseau et saisissez son mot de passe.

Le Wi-Fi de la box ne peut pas servir simultanément de connexion Internet
et de [hotspot](hotspot.md).

## Après un changement

La connexion peut être interrompue quelques instants.
Attendez la fin de l’application, puis rouvrez Jeego à l’adresse indiquée si elle change.

Quand le bandeau de confirmation apparaît en haut de la page, confirmez l’accès
dans les **deux minutes**. Sans confirmation, Jeego rétablit les réglages précédents.

En cas d’erreur, consultez les [journaux réseau](logs.md).
