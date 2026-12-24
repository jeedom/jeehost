# Configurer le réseau

L’onglet **Réseau** affiche les connexions, leurs adresses et leur état.

Jeehost privilégie automatiquement **Ethernet**, puis le **Wi-Fi**, puis la
[4G](cellular.md), selon l’accès Internet disponible.

Sur une box isolée, décochez **Vérifier l’accès Internet** dans **Réglages
réseau**. Jeehost arrête ses sondes externes et utilise les routes disponibles.
Ethernet reste prioritaire sur le Wi-Fi client. La 4G configurée prend le relais
quand ces connexions n’ont pas de route par défaut. Un hotspot Wi-Fi reste un
accès local et laisse la 4G fournir Internet.

## Préparer la gestion réseau

Si le bouton **Installer NetworkManager** ou une préparation est proposé,
suivez les indications. C’est le composant utilisé par Jeehost pour gérer les connexions.
Redémarrez la machine si Jeehost le demande.

## Ethernet et Wi-Fi

Dans les réglages de la connexion choisie :

- gardez l’adresse automatique pour une installation habituelle ;
- utilisez une adresse fixe uniquement si vous connaissez les paramètres du réseau ;
- pour le Wi-Fi, sélectionnez le réseau et saisissez son mot de passe.

Le Wi-Fi de la box ne peut pas servir simultanément de connexion Internet
et de [hotspot](hotspot.md).

## Si le Wi-Fi de la Luna se bloque

Sur **Luna**, Jeehost peut réinitialiser la puce Wi-Fi si son pilote signale
des erreurs répétées. Il laisse les connexions et le hotspot actifs en place.
Les réseaux enregistrés conservent leurs réglages.

Jeehost espace les essais d’au moins une heure et se limite à trois essais
sur 24 heures. Si la box redémarre pendant un essai, Jeehost n’en lance plus
tant qu’elle n’est pas restée allumée 24 heures. Si un message dans **Réseau** vous invite à redémarrer la box,
faites-le depuis **Hôte**.

## Après un changement

La connexion peut être interrompue quelques instants.
Attendez la fin de l’application, puis rouvrez Jeehost à l’adresse indiquée si elle change.

Quand le bandeau de confirmation apparaît en haut de la page, confirmez l’accès
dans les **deux minutes**. Sans confirmation, Jeehost rétablit les réglages précédents.

En cas d’erreur, consultez les [journaux réseau](logs.md).
